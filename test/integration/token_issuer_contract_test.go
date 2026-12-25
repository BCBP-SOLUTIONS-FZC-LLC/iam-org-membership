//go:build integration

// The contract platform-token-issuer relies on (LLD rev 2.79): the request it
// sends to I-17 and I-8, the fields it decodes and the X-Read-Consistency
// header it requires, over the router as cmd/server wires it.
package integration_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenIssuerContract(t *testing.T) {
	e := newAPITestEnv(t)
	tenantID, ownerID := uuid.NewString(), uuid.NewString()
	e.provisionTenant(t, tenantID, ownerID, "issuer-contract", "Issuer Contract")

	get := func(path string, fresh bool, out any) http.Header {
		headers := map[string]string{
			"x-user-id":      "00000000-0000-0000-0000-0000000000b2",
			"x-tenant-id":    tenantID,
			"x-tenant-roles": "token-issuer-system",
		}
		if fresh {
			headers["Cache-Control"] = "no-cache"
		}
		resp := e.do(t, http.MethodGet, path, "", headers)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
		return resp.Header
	}

	for _, fresh := range []bool{false, true} {
		want := ""
		if fresh {
			want = "fresh"
		}
		var plan struct {
			TenantID string `json:"tenant_id"`
			Status   string `json:"status"`
		}
		header := get("/api/v1/internal/tenants/"+tenantID+"/plan-context", fresh, &plan)
		assert.Equal(t, want, header.Get("X-Read-Consistency"))
		assert.Equal(t, tenantID, plan.TenantID)
		assert.Equal(t, "trial", plan.Status)

		var membership struct {
			UserID             string `json:"user_id"`
			TenantID           string `json:"tenant_id"`
			Status             string `json:"status"`
			SubscriptionStatus string `json:"subscription_status"`
			Roles              []struct {
				RoleID string `json:"role_id"`
			} `json:"roles"`
		}
		header = get("/api/v1/internal/users/"+ownerID+"/memberships?tenant_id="+tenantID, fresh, &membership)
		assert.Equal(t, want, header.Get("X-Read-Consistency"))
		assert.Equal(t, ownerID, membership.UserID)
		assert.Equal(t, tenantID, membership.TenantID)
		assert.Equal(t, "active", membership.Status)
		assert.Equal(t, "trial", membership.SubscriptionStatus)
		require.Len(t, membership.Roles, 2)
		for _, role := range membership.Roles {
			assert.NotEqual(t, uuid.Nil.String(), role.RoleID)
		}
	}
}
