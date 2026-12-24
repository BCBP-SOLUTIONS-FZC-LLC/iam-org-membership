// Tests for MembershipService.ListRoleMembers (ADR-0009 hand-off §5 — service layer).
//
// Coverage:
//   - Returns all users holding a given role UUID
//   - role_name resolved from catalog (happy path)
//   - role_name falls back to tr.RoleName when catalog unavailable
//   - Empty result returns empty slice (not nil)
//   - Repository error propagates
//   - Nil catalog: uses RoleName from DB row
package unit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	lmbDirectorRoleID = uuid.MustParse("eeee0001-0000-0000-0000-000000000001")
	lmbUser1          = uuid.MustParse("eeee0001-0000-0000-0000-000000000002")
	lmbUser2          = uuid.MustParse("eeee0001-0000-0000-0000-000000000003")
)

type lmbCatalog struct{ err error }

func (c *lmbCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	if c.err != nil {
		return nil, c.err
	}
	return []domain.CatalogRole{
		{ID: lmbDirectorRoleID, Name: "director", DisplayName: "Director", RequiresMFA: true, IsActive: true, IsAssignable: true},
	}, nil
}
func (c *lmbCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	if roleID == lmbDirectorRoleID {
		r := domain.CatalogRole{ID: lmbDirectorRoleID, Name: "director", IsActive: true, IsAssignable: true}
		return &r, nil
	}
	return nil, nil
}
func (c *lmbCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, _ string) (*domain.CatalogRole, error) {
	return nil, nil
}

var _ port.RoleCatalogReader = (*lmbCatalog)(nil)

type lmbRoleRepo struct {
	extRoleRepo
	listByRoleIDFn func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error)
}

func (r *lmbRoleRepo) ListByRoleID(ctx context.Context, tenantID, roleID uuid.UUID) ([]domain.TenantRole, error) {
	if r.listByRoleIDFn != nil {
		return r.listByRoleIDFn(ctx, tenantID, roleID)
	}
	return nil, nil
}

func lmbSvc(roles port.TenantRoleRepository, catalog port.RoleCatalogReader) *service.MembershipService {
	return service.NewMembershipService(
		nil, roles, nil, nil, nil, nil, nil, nil, nil, nil,
	).WithCatalog(catalog)
}

func TestListRoleMembers_HappyPath_ReturnsMembersWithResolvedName(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	roles := &lmbRoleRepo{
		listByRoleIDFn: func(_ context.Context, tid, rid uuid.UUID) ([]domain.TenantRole, error) {
			assert.Equal(t, tenantID, tid)
			assert.Equal(t, lmbDirectorRoleID, rid)
			return []domain.TenantRole{
				{UserID: lmbUser1, RoleID: rid, CreatedAt: now},
				{UserID: lmbUser2, RoleID: rid, CreatedAt: now},
			}, nil
		},
	}
	entries, err := lmbSvc(roles, &lmbCatalog{}).ListRoleMembers(context.Background(), tenantID, lmbDirectorRoleID)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for _, e := range entries {
		assert.Equal(t, lmbDirectorRoleID, e.RoleID)
		assert.Equal(t, "director", e.RoleName, "name must be resolved from catalog")
		assert.Equal(t, now, e.GrantedAt)
	}
	userIDs := []uuid.UUID{entries[0].UserID, entries[1].UserID}
	assert.Contains(t, userIDs, lmbUser1)
	assert.Contains(t, userIDs, lmbUser2)
}

func TestListRoleMembers_CatalogUnavailable_FallsBackToRoleName(t *testing.T) {
	roles := &lmbRoleRepo{
		listByRoleIDFn: func(_ context.Context, _, rid uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{{UserID: lmbUser1, RoleID: rid, RoleName: "director"}}, nil
		},
	}
	entries, err := lmbSvc(roles, &lmbCatalog{err: errors.New("catalog down")}).
		ListRoleMembers(context.Background(), uuid.New(), lmbDirectorRoleID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "director", entries[0].RoleName)
}

func TestListRoleMembers_EmptyResult_ReturnsEmptyNotNil(t *testing.T) {
	roles := &lmbRoleRepo{
		listByRoleIDFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return nil, nil
		},
	}
	entries, err := lmbSvc(roles, &lmbCatalog{}).ListRoleMembers(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestListRoleMembers_RepoError_Propagates(t *testing.T) {
	repoErr := errors.New("db unavailable")
	roles := &lmbRoleRepo{
		listByRoleIDFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return nil, repoErr
		},
	}
	_, err := lmbSvc(roles, &lmbCatalog{}).ListRoleMembers(context.Background(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, repoErr)
}

func TestListRoleMembers_NilCatalog_UsesRoleNameFromDB(t *testing.T) {
	roles := &lmbRoleRepo{
		listByRoleIDFn: func(_ context.Context, _, rid uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{{UserID: lmbUser1, RoleID: rid, RoleName: "director"}}, nil
		},
	}
	svc := service.NewMembershipService(nil, roles, nil, nil, nil, nil, nil, nil, nil, nil)
	entries, err := svc.ListRoleMembers(context.Background(), uuid.New(), lmbDirectorRoleID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "director", entries[0].RoleName)
}
