//go:build e2e

// Fresh reads and the token-issuer-system principal over HTTP (LLD rev 2.79),
// with the requests platform-token-issuer sends.
package e2e_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
)

// memCache is an in-memory port.Cache that never expires, so a cached answer
// stays stale for as long as a test needs.
type memCache struct {
	mu   sync.Mutex
	data map[string][]byte
}

var _ port.Cache = (*memCache)(nil)

func (c *memCache) Get(_ context.Context, k string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data[k], nil
}

func (c *memCache) MGet(ctx context.Context, keys []string) ([][]byte, error) {
	out := make([][]byte, len(keys))
	for i, k := range keys {
		out[i], _ = c.Get(ctx, k)
	}
	return out, nil
}

func (c *memCache) Set(_ context.Context, k string, v []byte, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[k] = v
	return nil
}

func (c *memCache) SetNX(ctx context.Context, k string, v []byte, ttl time.Duration) (bool, error) {
	return true, c.Set(ctx, k, v, ttl)
}

func (c *memCache) Delete(_ context.Context, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		delete(c.data, k)
	}
	return nil
}

func (c *memCache) Health(context.Context) error { return nil }
func (c *memCache) Close() error                 { return nil }

func issuerHeaders(tenantID uuid.UUID) map[string]string {
	return map[string]string{
		"x-user-id":      "00000000-0000-0000-0000-0000000000b2",
		"x-tenant-id":    tenantID.String(),
		"x-tenant-roles": "token-issuer-system",
	}
}

func TestTokenIssuer_FreshReads(t *testing.T) {
	e := newE2EEnvWithCache(t, &memCache{data: map[string][]byte{}})
	tenantID := e.seedTenant(t, "token-issuer-fresh")
	userID := e.seedOwner(t, tenantID)
	planContext := "/api/v1/internal/tenants/" + tenantID.String() + "/plan-context"
	memberships := "/api/v1/internal/users/" + userID.String() + "/memberships?tenant_id=" + tenantID.String()

	// get returns the status field, the status code and X-Read-Consistency.
	get := func(path, field string, fresh bool) (string, int, string) {
		h := issuerHeaders(tenantID)
		if fresh {
			h["Cache-Control"] = "no-cache"
		}
		code, header, raw := e.do(t, reqOpts{method: http.MethodGet, path: path, headers: h})
		var body map[string]any
		unmarshalBody(t, raw, &body)
		value, _ := body[field].(string)
		return value, code, header.Get("X-Read-Consistency")
	}

	// Without the request header nothing changes, and no answer is marked —
	// neither the one that filled the cache nor the one served from it.
	for range 2 {
		status, code, mark := get(planContext, "status", false)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "trial", status)
		assert.Empty(t, mark)
		status, code, mark = get(memberships, "status", false)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "active", status)
		assert.Empty(t, mark)
	}

	_, err := e.rawPool.Exec(e.ctx, `UPDATE tenants SET status = 'suspended', suspension_source = 'operator' WHERE id = $1`, tenantID)
	require.NoError(t, err)
	_, err = e.rawPool.Exec(e.ctx, `UPDATE tenant_memberships SET status = 'suspended' WHERE tenant_id = $1`, tenantID)
	require.NoError(t, err)

	status, _, mark := get(planContext, "status", false)
	assert.Equal(t, "trial", status, "the cached read is stale")
	assert.Empty(t, mark)
	status, _, mark = get(memberships, "status", false)
	assert.Equal(t, "active", status, "the cached read is stale")
	assert.Empty(t, mark)

	status, code, mark := get(planContext, "status", true)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "suspended", status)
	assert.Equal(t, "fresh", mark)
	status, code, mark = get(memberships, "status", true)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "suspended", status)
	assert.Equal(t, "fresh", mark)
	status, _, mark = get(memberships, "subscription_status", true)
	assert.Equal(t, "suspended", status)
	assert.Equal(t, "fresh", mark)

	// A not-found answer read from the database is marked too.
	_, err = e.rawPool.Exec(e.ctx, `UPDATE tenants SET deleted_at = now() WHERE id = $1`, tenantID)
	require.NoError(t, err)
	_, code, mark = get(planContext, "status", false)
	assert.Equal(t, http.StatusOK, code, "the cached read still has the offboarded tenant")
	assert.Empty(t, mark)
	_, code, mark = get(planContext, "status", true)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "fresh", mark)
}

func TestTokenIssuer_RefusedElsewhere(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "token-issuer-403")
	userID := e.seedOwner(t, tenantID)
	base := "/api/v1/internal/tenants/" + tenantID.String()
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, base + "/locale"},
		{http.MethodGet, base + "/seat-usage"},
		{http.MethodGet, base + "/members/" + userID.String() + "/exists"},
		{http.MethodPatch, base},
		{http.MethodDelete, base + "/members/" + userID.String()},
		{http.MethodPost, "/api/v1/internal/tenants"},
		{http.MethodGet, "/api/v1/tenants/" + tenantID.String()},
		{http.MethodGet, "/api/v1/me/session-context"},
		{http.MethodGet, "/api/v1/operator/tenants"},
	} {
		code, header, body := e.do(t, reqOpts{method: r.method, path: r.path, headers: issuerHeaders(tenantID)})
		assert.Equal(t, http.StatusForbidden, code, "%s %s: %s", r.method, r.path, body)
		assert.Empty(t, header.Get("X-Read-Consistency"))
	}
}
