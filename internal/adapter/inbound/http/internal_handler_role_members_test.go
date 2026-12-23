// Tests for InternalHandler.ListMembersByRoleID (ADR-0009 hand-off §5 — HTTP layer).
//
// Coverage:
//   - 200 with populated members array
//   - 200 with empty members array (not null)
//   - 400 on malformed role_id path param
//   - 400 on malformed tenant id
//   - JSON response shape: members[], role_id, role_name, granted_at, user_id
package http

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── fakes ─────────────────────────────────────────────────────────────────

var (
	lmbrDirectorRoleID = uuid.MustParse("ffff0001-0000-0000-0000-000000000001")
	lmbrUser1          = uuid.MustParse("ffff0001-0000-0000-0000-000000000002")
)

type lmbrRoleRepo struct {
	listFn func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error)
}

func (r *lmbrRoleRepo) ListByUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}
func (r *lmbrRoleRepo) ListByUsers(context.Context, uuid.UUID, []uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}
func (r *lmbrRoleRepo) ListByRoleID(ctx context.Context, tenantID, roleID uuid.UUID) ([]domain.TenantRole, error) {
	if r.listFn != nil {
		return r.listFn(ctx, tenantID, roleID)
	}
	return nil, nil
}
func (r *lmbrRoleRepo) CountActiveOwners(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return 0, nil
}
func (r *lmbrRoleRepo) CountActiveOwnersActive(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return 0, nil
}
func (r *lmbrRoleRepo) Grant(_ context.Context, r2 *domain.TenantRole) (*domain.TenantRole, error) {
	return r2, nil
}
func (r *lmbrRoleRepo) Revoke(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*domain.TenantRole, error) {
	return nil, nil
}
func (r *lmbrRoleRepo) SoftDeleteAllForUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}

var _ port.TenantRoleRepository = (*lmbrRoleRepo)(nil)

type lmbrCatalog struct{}

func (*lmbrCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	return []domain.CatalogRole{
		{ID: lmbrDirectorRoleID, Name: "director", IsActive: true},
	}, nil
}
func (*lmbrCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	if roleID == lmbrDirectorRoleID {
		r := domain.CatalogRole{ID: lmbrDirectorRoleID, Name: "director", IsActive: true}
		return &r, nil
	}
	return nil, nil
}
func (*lmbrCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, _ string) (*domain.CatalogRole, error) {
	return nil, nil
}

func lmbrSvc(roles port.TenantRoleRepository) *service.MembershipService {
	return service.NewMembershipService(
		&happyMembershipRepo{}, roles,
		nil, nil, nil, nil, &happyRPClient{}, nil, happyTxRunner{}, nil,
	).WithCatalog(&lmbrCatalog{})
}

// ── 200 with members ──────────────────────────────────────────────────────

func TestListMembersByRoleID_200_WithMembers(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	roleRepo := &lmbrRoleRepo{
		listFn: func(_ context.Context, tid, rid uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{
				{UserID: lmbrUser1, RoleID: rid, RoleName: "director", CreatedAt: now},
			}, nil
		},
	}
	h := &InternalHandler{membership: lmbrSvc(roleRepo)}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", tenantID.String(), "role_id", lmbrDirectorRoleID.String())
	h.ListMembersByRoleID(c)

	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"members"`)
	assert.Contains(t, body, lmbrUser1.String())
	assert.Contains(t, body, lmbrDirectorRoleID.String())
	assert.Contains(t, body, `"role_name"`)
	assert.Contains(t, body, `"granted_at"`)
}

// ── 200 with empty result ─────────────────────────────────────────────────

func TestListMembersByRoleID_200_EmptyMembersArray(t *testing.T) {
	roleRepo := &lmbrRoleRepo{}
	h := &InternalHandler{membership: lmbrSvc(roleRepo)}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", uuid.New().String(), "role_id", lmbrDirectorRoleID.String())
	h.ListMembersByRoleID(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"members":[]`, "empty result must serialize as [] not null")
}

// ── 400 on bad params ─────────────────────────────────────────────────────

func TestListMembersByRoleID_400_MalformedRoleID(t *testing.T) {
	h := &InternalHandler{membership: lmbrSvc(&lmbrRoleRepo{})}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", uuid.New().String(), "role_id", "not-a-uuid")
	h.ListMembersByRoleID(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/problem+json")
}

func TestListMembersByRoleID_400_MalformedTenantID(t *testing.T) {
	h := &InternalHandler{membership: lmbrSvc(&lmbrRoleRepo{})}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", "bad-tenant", "role_id", lmbrDirectorRoleID.String())
	h.ListMembersByRoleID(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// ── JSON response shape ───────────────────────────────────────────────────

func TestListMembersByRoleID_ResponseShape_AllFields(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	roleRepo := &lmbrRoleRepo{
		listFn: func(_ context.Context, _, rid uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{
				{UserID: lmbrUser1, RoleID: rid, RoleName: "director", CreatedAt: now},
			}, nil
		},
	}
	h := &InternalHandler{membership: lmbrSvc(roleRepo)}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", tenantID.String(), "role_id", lmbrDirectorRoleID.String())
	h.ListMembersByRoleID(c)

	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	// All expected fields present in the response
	assert.Contains(t, body, `"user_id"`)
	assert.Contains(t, body, `"role_id"`)
	assert.Contains(t, body, `"role_name"`)
	assert.Contains(t, body, `"granted_at"`)
}

// TestListMembersByRoleID_ServiceError_Returns500 covers the error path
// (lines 1099-1103): when ListRoleMembers returns an error, the handler
// returns 500 and increments the error metric.
func TestListMembersByRoleID_ServiceError_Returns500(t *testing.T) {
	roleRepo := &lmbrRoleRepo{
		listFn: func(_ context.Context, _, _ uuid.UUID) ([]domain.TenantRole, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	h := &InternalHandler{membership: lmbrSvc(roleRepo)}
	c, w := buildCtx(http.MethodGet, "/", "", systemCtx())
	setParams(c, "id", uuid.New().String(), "role_id", lmbrDirectorRoleID.String())
	h.ListMembersByRoleID(c)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}
