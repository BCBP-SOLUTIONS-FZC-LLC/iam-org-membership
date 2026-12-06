package http

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pgCtx(q string) (limit int, err error) {
	c, _ := buildCtx(http.MethodGet, "/?"+q, "", nil)
	return parseLimitParam(c)
}

func TestParseLimitParam_Bounds(t *testing.T) {
	l, err := pgCtx("")
	require.NoError(t, err)
	assert.Equal(t, 50, l, "default")
	for q, want := range map[string]int{"limit=1": 1, "limit=100": 100, "limit=37": 37} {
		l, err = pgCtx(q)
		require.NoError(t, err, q)
		assert.Equal(t, want, l, q)
	}
	for _, q := range []string{"limit=0", "limit=-1", "limit=101", "limit=abc", "limit=", "limit=1.5"} {
		_, err = pgCtx(q)
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, q)
		assert.ErrorIs(t, err, domain.ErrValidation, q)
		assert.Equal(t, "invalid_limit", de.Details["code"], q)
	}
}

func TestDecodeCursorParam(t *testing.T) {
	run := func(raw string) (bool, domain.MembershipListCursor, error) {
		c, _ := buildCtx(http.MethodGet, "/?cursor="+url.QueryEscape(raw), "", nil)
		var cur domain.MembershipListCursor
		ok, err := decodeCursorParam(c, &cur)
		return ok, cur, err
	}
	// Absent cursor: not supplied, no error.
	c, _ := buildCtx(http.MethodGet, "/", "", nil)
	var none domain.MembershipListCursor
	ok, err := decodeCursorParam(c, &none)
	require.NoError(t, err)
	assert.False(t, ok)

	// Round trip, and the wire format is the P-4 one (Go field names).
	in := domain.MembershipListCursor{CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), ID: uuid.New()}
	enc := encodeCursor(in)
	raw, _ := base64.URLEncoding.DecodeString(enc)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	assert.Contains(t, m, "CreatedAt")
	assert.Contains(t, m, "ID")
	ok, out, err := run(enc)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, in, out)

	// Bad cursors: not base64, base64 of non-JSON, too long.
	for name, raw := range map[string]string{
		"not-base64": "!!!", "not-json": base64.URLEncoding.EncodeToString([]byte("nope")),
		"too-long": string(make([]byte, 513)),
	} {
		if name == "too-long" {
			raw = base64.URLEncoding.EncodeToString(make([]byte, 600))
		}
		_, _, err := run(raw)
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, name)
		assert.Equal(t, "invalid_cursor", de.Details["code"], name)
	}
}

func TestEncodeCursor_OperatorTenantCursorRoundTrip(t *testing.T) {
	in := domain.OperatorTenantListCursor{CreatedAt: time.Now().UTC().Truncate(time.Microsecond), ID: uuid.New()}
	c, _ := buildCtx(http.MethodGet, "/?cursor="+url.QueryEscape(encodeCursor(in)), "", nil)
	var out domain.OperatorTenantListCursor
	ok, err := decodeCursorParam(c, &out)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, in.CreatedAt.Equal(out.CreatedAt))
	assert.Equal(t, in.ID, out.ID)
}
