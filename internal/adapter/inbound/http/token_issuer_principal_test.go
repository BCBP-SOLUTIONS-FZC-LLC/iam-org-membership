// The token-issuer-system principal (platform-token-issuer, LLD rev 2.79):
// I-17 and I-8 only, 403 everywhere else; and the Cache-Control parsing that
// selects a fresh read on those two routes.
package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var tokenIssuerRoutes = []string{
	"GET /api/v1/internal/tenants/:id/plan-context",
	"GET /api/v1/internal/users/:id/memberships",
}

func TestParseBridgedIdentity_TokenIssuerSystem(t *testing.T) {
	rc, er := parseBridgedIdentity(bridgedIdentity{
		UserIDStr:   "token-issuer-system",
		TenantIDStr: uuid.NewString(),
		Roles:       []string{"token-issuer-system"},
	})
	require.Nil(t, er)
	assert.Equal(t, "00000000-0000-0000-0000-0000000000b2", rc.UserID.String())
	assert.True(t, rc.IsTokenIssuerSystem())
	assert.False(t, rc.IsSystem())
	assert.True(t, domain.IsReservedSystemPrincipal(rc.UserID), "it must never be enrolled as a member")
}

func TestTokenIssuerSystemAllowedRoutes_StableKeys(t *testing.T) {
	for _, k := range tokenIssuerRoutes {
		assert.True(t, tokenIssuerSystemAllowedRoutes[k], "allow-list must contain key %q", k)
	}
	assert.Len(t, tokenIssuerSystemAllowedRoutes, len(tokenIssuerRoutes))
}

func TestRequireInternalCaller_TokenIssuerSystem_OtherMethodsForbidden(t *testing.T) {
	rc := &requestctx.RequestContext{Roles: []string{"token-issuer-system"}}
	for _, path := range []string{"/api/v1/internal/tenants/:id/plan-context", "/api/v1/internal/users/:id/memberships"} {
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			w := simulateRoute(t, method, path, rc)
			assert.Equal(t, http.StatusForbidden, w.Code, "%s %s", method, path)
		}
	}
}

// Every route the service registers, not a hand-picked list: a new route is
// refused to the issuer unless it is added to its allow-list on purpose.
func TestTokenIssuerSystem_EveryRegisteredRoute(t *testing.T) {
	r := NewRouter(RouterConfig{
		GinConfig:             gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		TenantHandler:         NewTenantHandler(nil),
		DepartmentHandler:     NewDepartmentHandler(nil),
		MembershipHandler:     NewMembershipHandler(nil),
		DeptMembershipHandler: NewDeptMembershipHandler(nil),
		RoleLabelHandler:      NewRoleLabelHandler(nil),
		InvitationHandler:     NewInvitationHandler(nil),
		OperatorHandler:       NewOperatorHandler(nil),
		OperatorQueryHandler:  NewOperatorQueryHandler(nil),
		TenantRosterHandler:   NewTenantRosterHandler(nil),
		BrandingHandler:       NewBrandingHandler(nil, nil),
		MeHandler:             NewMeHandler(nil),
		InternalHandler:       NewInternalHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
	})

	var checked, allowed int
	for _, ri := range r.engine.Routes() {
		// PUB-1 is anonymous, and the rest is health, metrics and docs.
		if !strings.HasPrefix(ri.Path, "/api/v1/") || strings.HasPrefix(ri.Path, "/api/v1/public/") {
			continue
		}
		tenant := uuid.New()
		req := httptest.NewRequestWithContext(context.Background(), ri.Method, concretePath(ri.Path, tenant), strings.NewReader("{}"))
		req.Header.Set("x-user-id", requestctx.TokenIssuerSystemSentinelUUID)
		req.Header.Set("x-tenant-id", tenant.String())
		req.Header.Set("x-tenant-roles", "token-issuer-system")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.Handler().ServeHTTP(w, req)

		if tokenIssuerSystemAllowedRoutes[ri.Method+" "+ri.Path] {
			allowed++
			assert.NotEqual(t, http.StatusForbidden, w.Code, "%s %s", ri.Method, ri.Path)
			continue
		}
		checked++
		assert.Equal(t, http.StatusForbidden, w.Code, "%s %s: %s", ri.Method, ri.Path, w.Body.String())
	}
	assert.Equal(t, len(tokenIssuerRoutes), allowed)
	assert.Greater(t, checked, 40, "expected the whole route table")
}

func TestWantsFreshRead(t *testing.T) {
	for _, tc := range []struct {
		values []string
		want   bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"no-cache"}, true},
		{[]string{"No-Cache"}, true},
		{[]string{"max-age=0, no-cache"}, true},
		{[]string{"max-age=0", "no-cache"}, true},
		{[]string{"no-store"}, false},
		{[]string{"max-age=0"}, false},
		{[]string{`no-cache="set-cookie"`}, false},
		{[]string{"x-no-cache"}, false},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
		for _, v := range tc.values {
			c.Request.Header.Add("Cache-Control", v)
		}
		assert.Equal(t, tc.want, wantsFreshRead(c), "%q", tc.values)
	}
}

// The issuer is refused on tenant-facing and operator routes by its role and,
// should a caller present its user id with an ordinary role, by the id too.
func TestRejectSystemPrincipal_TokenIssuer(t *testing.T) {
	for name, rc := range map[string]*requestctx.RequestContext{
		"role":    {UserID: uuid.New(), TenantID: uuid.New(), Roles: []string{requestctx.TokenIssuerSystemPrincipal}},
		"user id": {UserID: requestctx.TokenIssuerSystemUUID, TenantID: uuid.New(), Roles: []string{"tenant_owner"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, reached := runPrincipalGate(t, RejectSystemPrincipal(), rc)
			assert.False(t, reached)
			assertErrorCode(t, w, http.StatusForbidden, "INSUFFICIENT_ROLE")
		})
	}
}
