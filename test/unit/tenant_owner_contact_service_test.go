// Unit tests for TenantOwnerContactService (I-22).
// Covers NewTenantOwnerContactService, WithCatalog, WithLogger, and
// OwnerUserIDs (all four paths: tenant not found, catalog nil → ErrCatalog,
// happy path with ListByRoleID).
package unit_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tocTenantRepo is a minimal TenantRepository for owner-contact tests:
// embeds TenantRepositoryNoop so all unused methods are covered.
type tocTenantRepo struct {
	port.TenantRepositoryNoop
	findByIDFn func(context.Context, uuid.UUID) (*domain.Tenant, error)
}

func (r *tocTenantRepo) FindByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error) {
	if r.findByIDFn != nil {
		return r.findByIDFn(ctx, id)
	}
	return &domain.Tenant{ID: id}, nil
}

// tocRoleRepo wraps lmbRoleRepo from membership_role_members_test.go which
// already has ListByRoleID wired via listByRoleIDFn.
// We alias here for readability.
type tocRoleRepo = lmbRoleRepo

// ── Tests ──────────────────────────────────────────────────────────────────

// TestOwnerContact_TenantNotFound covers the first guard: FindByID error.
func TestOwnerContact_TenantNotFound(t *testing.T) {
	tenantRepo := &tocTenantRepo{
		findByIDFn: func(_ context.Context, _ uuid.UUID) (*domain.Tenant, error) {
			return nil, domain.NewError(domain.ErrTenantNotFound, "not found")
		},
	}
	svc := service.NewTenantOwnerContactService(&tocRoleRepo{}, tenantRepo)

	_, err := svc.OwnerUserIDs(context.Background(), uuid.New())
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrTenantNotFound.Error(), de.Code)
}

// TestOwnerContact_NilCatalog_ReturnsErrCatalogUnavailable covers the path
// where no catalog is wired — ownerRoleID stays uuid.Nil.
func TestOwnerContact_NilCatalog_ReturnsErrCatalogUnavailable(t *testing.T) {
	svc := service.NewTenantOwnerContactService(&tocRoleRepo{}, &tocTenantRepo{})

	_, err := svc.OwnerUserIDs(context.Background(), uuid.New())
	require.Error(t, err)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.ErrCatalogUnavailable.Error(), de.Code)
}

// TestOwnerContact_HappyPath covers WithCatalog, catalog FindRoleByName,
// and ListByRoleID returning user IDs.
func TestOwnerContact_HappyPath(t *testing.T) {
	tenantID := uuid.New()
	ownerID := uuid.New()

	roleRepo := &tocRoleRepo{
		listByRoleIDFn: func(_ context.Context, _, _ uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{{UserID: ownerID}}, nil
		},
	}
	svc := service.NewTenantOwnerContactService(roleRepo, &tocTenantRepo{}).
		WithCatalog(&unitOwnerCatalog{})

	ids, err := svc.OwnerUserIDs(context.Background(), tenantID)
	require.NoError(t, err)
	require.Len(t, ids, 1)
	assert.Equal(t, ownerID, ids[0])
}

// TestOwnerContact_WithLogger covers the WithLogger builder path.
func TestOwnerContact_WithLogger(t *testing.T) {
	svc := service.NewTenantOwnerContactService(nil, nil).WithLogger(nil)
	assert.NotNil(t, svc)
}
