package realmprovisioner

import (
	"context"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// covLogger records Warn messages.
type covLogger struct {
	mu    sync.Mutex
	warns []string
}

func (l *covLogger) Debug(string, map[string]any) {}
func (l *covLogger) Info(string, map[string]any)  {}
func (l *covLogger) Error(string, map[string]any) {}
func (l *covLogger) Warn(msg string, _ map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, msg)
}

func TestCovWarn_ForwardsToLogger(t *testing.T) {
	log := &covLogger{}
	NewHTTPClient("", time.Second, log).warn("hello", "k", "v")
	assert.Equal(t, []string{"hello"}, log.warns)
}

func TestCovPatchRealmConfig_EmptyPatchSendsNothing(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	require.NoError(t, NewHTTPClient(srv.URL, time.Second, nil).PatchRealmConfig(context.Background(), uuid.New(), port.RealmConfigPatch{}))
	assert.Zero(t, calls)
}

func TestCovGetIDPCount_BadURL(t *testing.T) {
	_, err := NewHTTPClient("://bad", time.Second, nil).GetIDPCount(context.Background(), uuid.New())
	require.ErrorContains(t, err, "build request")
}
