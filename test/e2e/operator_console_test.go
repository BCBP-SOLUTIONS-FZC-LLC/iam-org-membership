//go:build e2e

// Operator console reads (O-8 list/search tenants, O-9 read flag overrides,
// O-10 list active members) over the full HTTP stack and real Postgres, with
// the header shape AuthZ Enrichment sends operators: x-tenant-roles
// platform_operator, x-tenant-id = the path tenant (O-9/O-10) or the nil UUID
// (O-8, which has no path tenant).
//
// The flow below is the console's O3/O4 path: find a tenant (O-8), read its
// flag overrides with the record_version (O-9), replace them (O-4, echoing
// that version), list members (O-10), promote one (O-7), and see the tenant
// leave the ownerless list.
package e2e_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func operatorHeaders(tenantID uuid.UUID) map[string]string {
	return gatewayHeaders(uuid.New(), tenantID, "platform_operator")
}

func TestOperatorConsole_ListReadFlagsMembersAndRecover(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "opc-orphan")
	other := e.seedTenant(t, "opc-other")
	_ = other
	member := e.seedActiveMember(t, tenantID)
	_, err := e.rawPool.Exec(e.ctx, `UPDATE tenants SET ownerless_since = now() WHERE id = $1`, tenantID)
	require.NoError(t, err)

	// O-8: cross-tenant list, nil-UUID tenant header; ownerless filter.
	code, _, body := e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants?ownerless=true", headers: operatorHeaders(uuid.Nil)})
	require.Equal(t, http.StatusOK, code, string(body))
	var list struct {
		Items []map[string]any `json:"items"`
	}
	unmarshalBody(t, body, &list)
	require.Len(t, list.Items, 1)
	assert.Equal(t, tenantID.String(), list.Items[0]["id"])
	assert.Equal(t, "opc-orphan", list.Items[0]["slug"])
	assert.NotNil(t, list.Items[0]["ownerless_since"])

	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants?q=OPC&limit=1", headers: operatorHeaders(uuid.Nil)})
	require.Equal(t, http.StatusOK, code, string(body))
	var page struct {
		Items []map[string]any `json:"items"`
		Next  string           `json:"next_cursor"`
	}
	unmarshalBody(t, body, &page)
	require.Len(t, page.Items, 1)
	require.NotEmpty(t, page.Next, "two tenants match; the first page of one carries a cursor")

	// O-9: flags + record_version, then O-4 echoing it.
	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags", headers: operatorHeaders(tenantID)})
	require.Equal(t, http.StatusOK, code, string(body))
	var flags struct {
		FeatureFlags  map[string]any `json:"feature_flags"`
		RecordVersion float64        `json:"record_version"`
	}
	unmarshalBody(t, body, &flags)
	assert.Empty(t, flags.FeatureFlags)
	require.Positive(t, flags.RecordVersion)

	code, _, body = e.do(t, reqOpts{method: http.MethodPatch, path: "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags",
		headers: operatorHeaders(tenantID),
		body:    map[string]any{"record_version": int64(flags.RecordVersion), "feature_flags": map[string]any{"sso_enabled": true}}})
	require.Equal(t, http.StatusOK, code, string(body))
	// The old version is now stale: 409, which is what the console's conflict dialog handles.
	code, _, _ = e.do(t, reqOpts{method: http.MethodPatch, path: "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags",
		headers: operatorHeaders(tenantID),
		body:    map[string]any{"record_version": int64(flags.RecordVersion), "feature_flags": map[string]any{}}})
	assert.Equal(t, http.StatusConflict, code)

	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags", headers: operatorHeaders(tenantID)})
	require.Equal(t, http.StatusOK, code)
	unmarshalBody(t, body, &flags)
	assert.Equal(t, map[string]any{"sso_enabled": true}, flags.FeatureFlags)

	// O-10: the active member, with roles and no personal data.
	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/" + tenantID.String() + "/members", headers: operatorHeaders(tenantID)})
	require.Equal(t, http.StatusOK, code, string(body))
	var members struct {
		Items []struct {
			UserID string   `json:"user_id"`
			Roles  []string `json:"roles"`
		} `json:"items"`
	}
	unmarshalBody(t, body, &members)
	require.Len(t, members.Items, 1)
	assert.Equal(t, member.String(), members.Items[0].UserID)
	assert.Equal(t, []string{"member"}, members.Items[0].Roles)

	// O-7 promotes that member; the tenant leaves the ownerless list.
	code, _, body = e.do(t, reqOpts{method: http.MethodPost, path: "/api/v1/operator/tenants/" + tenantID.String() + "/reassign-owner",
		headers: operatorHeaders(tenantID), body: map[string]any{"user_id": member.String()}})
	require.Equal(t, http.StatusOK, code, string(body))
	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants?ownerless=true", headers: operatorHeaders(uuid.Nil)})
	require.Equal(t, http.StatusOK, code)
	unmarshalBody(t, body, &list)
	assert.Empty(t, list.Items)
}

func TestOperatorConsole_ReadsRefuseTenantCallersAndUnknownTenants(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "opc-gate")
	owner := e.seedOwner(t, tenantID)

	for _, p := range []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags", "/api/v1/operator/tenants/" + tenantID.String() + "/members"} {
		code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: p, headers: ownerHeaders(owner, tenantID)})
		assert.Equal(t, http.StatusForbidden, code, "tenant_owner on "+p)
		code, _, _ = e.do(t, reqOpts{method: http.MethodGet, path: p, headers: systemHeaders(tenantID)})
		assert.Equal(t, http.StatusForbidden, code, "iam-system on "+p)
	}

	ghost := uuid.New()
	for _, suffix := range []string{"/feature-flags", "/members"} {
		code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/" + ghost.String() + suffix, headers: operatorHeaders(ghost)})
		assert.Equal(t, http.StatusNotFound, code, suffix)
	}
}

func TestOperatorConsole_NegativeCases(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "opc-neg")
	user := uuid.New()
	paths := []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags", "/api/v1/operator/tenants/" + tenantID.String() + "/members"}
	hdr := func(u, roles, tenant string) map[string]string {
		h := map[string]string{}
		if u != "" {
			h["x-user-id"] = u
		}
		if roles != "" {
			h["x-tenant-roles"] = roles
		}
		if tenant != "" {
			h["x-tenant-id"] = tenant
		}
		return h
	}
	cases := []struct {
		name string
		h    map[string]string
		want int
	}{
		{"iam-system", hdr("iam-system", "iam-system", uuid.Nil.String()), 403},
		{"commercial-system", hdr("commercial-system", "commercial-system", uuid.Nil.String()), 403},
		{"notification-system", hdr("notification-system", "notification-system", uuid.Nil.String()), 403},
		{"tenant_admin", hdr(user.String(), "tenant_admin", tenantID.String()), 403},
		{"no role", hdr(user.String(), "", tenantID.String()), 403},
		{"no tenant header", hdr(user.String(), "platform_operator", ""), 401},
		{"invalid tenant header", hdr(user.String(), "platform_operator", "zzz"), 401},
		{"no identity", hdr("", "", ""), 401},
	}
	for _, p := range paths {
		for _, tc := range cases {
			code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: p, headers: tc.h})
			assert.Equal(t, tc.want, code, tc.name+" "+p)
		}
		// O-8 works with the nil tenant id; the others with the path tenant.
	}
	code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: paths[0], headers: hdr(user.String(), "platform_operator", uuid.Nil.String())})
	assert.Equal(t, http.StatusOK, code)

	// Every 400 code on the list route.
	for q, want := range map[string]string{
		"limit=0": "invalid_limit", "limit=101": "invalid_limit", "cursor=%21%21": "invalid_cursor",
		"status=gone": "invalid_status_filter", "plan=Bad%20Plan": "invalid_plan_filter", "ownerless=maybe": "invalid_ownerless_filter",
	} {
		code, _, body := e.do(t, reqOpts{method: http.MethodGet, path: paths[0] + "?" + q, headers: operatorHeaders(uuid.Nil)})
		assert.Equal(t, http.StatusBadRequest, code, q)
		var b map[string]any
		unmarshalBody(t, body, &b)
		assert.Equal(t, want, b["code"], q)
	}
	for _, s := range []string{"/members?limit=0", "/members?cursor=%21%21"} {
		code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/" + tenantID.String() + s, headers: operatorHeaders(tenantID)})
		assert.Equal(t, http.StatusBadRequest, code, s)
	}
	code, _, _ = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/operator/tenants/not-a-uuid/members", headers: operatorHeaders(tenantID)})
	assert.Equal(t, http.StatusBadRequest, code)

	// Empty result sets are 200 with an empty items array.
	code, _, body := e.do(t, reqOpts{method: http.MethodGet, path: paths[0] + "?q=nomatchatall", headers: operatorHeaders(uuid.Nil)})
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), `"items":[]`)
}

func TestOperatorConsole_ReadsWriteNothing(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "opc-ro")
	e.seedOwner(t, tenantID)
	count := func() (o, a int, v int64) {
		require.NoError(t, e.rawPool.QueryRow(e.ctx, `SELECT count(*) FROM outbox_events`).Scan(&o))
		require.NoError(t, e.rawPool.QueryRow(e.ctx, `SELECT count(*) FROM pending_audit_entries`).Scan(&a))
		require.NoError(t, e.rawPool.QueryRow(e.ctx, `SELECT record_version FROM tenants WHERE id=$1`, tenantID).Scan(&v))
		return
	}
	o1, a1, v1 := count()
	for _, p := range []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tenantID.String() + "/feature-flags", "/api/v1/operator/tenants/" + tenantID.String() + "/members"} {
		code, _, _ := e.do(t, reqOpts{method: http.MethodGet, path: p, headers: operatorHeaders(tenantID)})
		require.Equal(t, http.StatusOK, code, p)
	}
	o2, a2, v2 := count()
	assert.Equal(t, []any{o1, a1, v1}, []any{o2, a2, v2})
}
