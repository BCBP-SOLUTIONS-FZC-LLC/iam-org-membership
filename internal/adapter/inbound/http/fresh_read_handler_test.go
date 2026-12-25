// The X-Read-Consistency: fresh marker (I-8 and I-17, LLD rev 2.79) says the
// answer came from the database. platform-token-issuer treats a marked answer
// as final, so it must never be on an answer that was not read.
package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

type stubAuthZRepo struct {
	row     *port.MembershipProjectionRow
	err     error
	autoErr error
}

func (s stubAuthZRepo) FindMembershipProjection(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
	return s.row, s.err
}

func (s stubAuthZRepo) IsAutomationPrincipal(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, s.autoErr
}

type freshTenantRepo struct {
	port.TenantRepositoryNoop
	tenant *domain.Tenant
	err    error
}

func (s *freshTenantRepo) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	return s.tenant, s.err
}

func freshReadRequest(t *testing.T, authz stubAuthZRepo, tenants *freshTenantRepo, path, principal string, noCache bool) *httptest.ResponseRecorder {
	t.Helper()
	r := NewRouter(RouterConfig{
		GinConfig: gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		InternalHandler: NewInternalHandler(nil,
			service.NewAuthZService(authz, nil, nil, nil), nil, nil, nil,
			service.NewTenantService(tenants, nil, nil), nil, nil, nil, nil),
	})
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
	req.Header.Set("x-user-id", principal)
	req.Header.Set("x-tenant-id", uuid.NewString())
	req.Header.Set("x-tenant-roles", principal)
	if noCache {
		req.Header.Set("Cache-Control", "no-cache")
	}
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)
	return w
}

func TestFreshReadMarker(t *testing.T) {
	tenantID, userID := uuid.New(), uuid.New()
	memberships := "/api/v1/internal/users/" + userID.String() + "/memberships?tenant_id=" + tenantID.String()
	planContext := "/api/v1/internal/tenants/" + tenantID.String() + "/plan-context"
	down := errors.New("db down")
	found := stubAuthZRepo{row: &port.MembershipProjectionRow{}}
	tenant := &freshTenantRepo{tenant: &domain.Tenant{ID: tenantID}}

	for _, tc := range []struct {
		name    string
		authz   stubAuthZRepo
		tenants *freshTenantRepo
		path    string
		noCache bool
		code    int
		marked  bool
	}{
		{name: "I-8 found", authz: found, path: memberships, noCache: true, code: 200, marked: true},
		{name: "I-8 not a member", path: memberships, noCache: true, code: 404, marked: true},
		{name: "I-8 database down", authz: stubAuthZRepo{err: down}, path: memberships, noCache: true, code: 500},
		{name: "I-8 automation lookup fails", authz: stubAuthZRepo{autoErr: down}, path: memberships, noCache: true, code: 500},
		{name: "I-8 bad tenant_id", path: "/api/v1/internal/users/" + userID.String() + "/memberships?tenant_id=x", noCache: true, code: 400},
		{name: "I-8 without no-cache", authz: found, path: memberships, code: 200},
		{name: "I-17 found", tenants: tenant, path: planContext, noCache: true, code: 200, marked: true},
		{name: "I-17 no tenant", tenants: &freshTenantRepo{err: domain.NewError(domain.ErrTenantNotFound, "gone")}, path: planContext, noCache: true, code: 404, marked: true},
		{name: "I-17 database down", tenants: &freshTenantRepo{err: down}, path: planContext, noCache: true, code: 500},
		{name: "I-17 without no-cache", tenants: tenant, path: planContext, code: 200},
	} {
		// iam-system may ask for a fresh read too (IAPI-7).
		for _, principal := range []string{"token-issuer-system", "iam-system"} {
			t.Run(tc.name+" as "+principal, func(t *testing.T) {
				w := freshReadRequest(t, tc.authz, tc.tenants, tc.path, principal, tc.noCache)
				assert.Equal(t, tc.code, w.Code, w.Body.String())
				want := ""
				if tc.marked {
					want = "fresh"
				}
				assert.Equal(t, want, w.Header().Get("X-Read-Consistency"))
			})
		}
	}
}
