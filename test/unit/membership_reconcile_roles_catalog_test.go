// Tests for ReconcileRoles with Catalog role validation (ADR-0009 Option C).
//
// Coverage:
//   - Valid role UUID accepted and granted
//   - Unknown UUID rejected with invalid_role
//   - Member role UUID rejected (TR-7: derived, never stored)
//   - Inactive role UUID rejected
//   - Catalog down (Roles returns error): fail-open — grant proceeds
//   - Event payload carries role_id + role_name
//   - Revoke event payload carries role_id
package unit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── catalog + role fixtures ───────────────────────────────────────────────

var (
	rrTenderAdminID  = uuid.MustParse("dddd0001-0000-0000-0000-000000000001")
	rrTenantOwnerID  = uuid.MustParse("dddd0001-0000-0000-0000-000000000002")
	rrTenantAdminID  = uuid.MustParse("dddd0001-0000-0000-0000-000000000003")
	rrMemberID       = uuid.MustParse("dddd0001-0000-0000-0000-000000000004")
	rrInactiveRoleID = uuid.MustParse("dddd0001-0000-0000-0000-000000000005")
)

type rrCatalog struct {
	err error
}

func (c *rrCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	if c.err != nil {
		return nil, c.err
	}
	return []domain.CatalogRole{
		{ID: rrTenderAdminID, Name: "tender_admin", RequiresMFA: false, IsActive: true, IsAssignable: true},
		{ID: rrTenantOwnerID, Name: "tenant_owner", RequiresMFA: true, IsActive: true, IsAssignable: true},
		{ID: rrTenantAdminID, Name: "tenant_admin", RequiresMFA: true, IsActive: true, IsAssignable: true},
		{ID: rrMemberID, Name: "member", RequiresMFA: false, IsActive: true, IsAssignable: false},
		{ID: rrInactiveRoleID, Name: "retired_role", RequiresMFA: false, IsActive: false, IsAssignable: false},
	}, nil
}
func (c *rrCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	for _, r := range []domain.CatalogRole{
		{ID: rrTenderAdminID, Name: "tender_admin", IsActive: true, IsAssignable: true},
		{ID: rrTenantOwnerID, Name: "tenant_owner", IsActive: true, IsAssignable: true},
		{ID: rrTenantAdminID, Name: "tenant_admin", IsActive: true, IsAssignable: true},
		{ID: rrMemberID, Name: "member", IsActive: true, IsAssignable: false},
	} {
		if r.ID == roleID {
			return &r, nil
		}
	}
	return nil, nil
}
func (c *rrCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, name string) (*domain.CatalogRole, error) {
	for _, r := range []domain.CatalogRole{
		{ID: rrTenantOwnerID, Name: "tenant_owner", IsActive: true, IsAssignable: true},
	} {
		if r.Name == name {
			return &r, nil
		}
	}
	return nil, nil
}

var _ port.RoleCatalogReader = (*rrCatalog)(nil)

// rrSvc builds a MembershipService with catalog wired + a passthrough tx runner.
func rrCatalogSvc(mem port.MembershipRepository, roles port.TenantRoleRepository) *service.MembershipService {
	return service.NewMembershipService(
		mem, roles, nil, &port.TenantRepositoryNoop{}, nil,
		nil, nil, nil, &passthroughTxRunner{}, nil,
	).WithCatalog(&rrCatalog{})
}

// ── Validation: valid UUID accepted ──────────────────────────────────────

func TestReconcileRoles_ValidRoleUUID_Accepted(t *testing.T) {
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u, Status: domain.MembershipActive}, nil
	}}
	grantCalled := false
	roles := &extRoleRepo{
		listByUserFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return nil, nil
		},
		grantFn: func(_ context.Context, r *domain.TenantRole) (*domain.TenantRole, error) {
			grantCalled = true
			return r, nil
		},
	}
	svc := rrCatalogSvc(mem, roles)
	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(),
		[]uuid.UUID{rrTenderAdminID}, uuid.New())
	require.NoError(t, err)
	assert.True(t, grantCalled, "valid role UUID must trigger a Grant")
}

// ── Validation: unknown UUID rejected ────────────────────────────────────

func TestReconcileRoles_UnknownRoleUUID_Rejected(t *testing.T) {
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	svc := rrCatalogSvc(mem, &extRoleRepo{})

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(),
		[]uuid.UUID{uuid.New()}, uuid.New())

	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, "invalid_role", de.Details["code"])
}

// ── Validation: member role UUID rejected (TR-7) ──────────────────────────

func TestReconcileRoles_MemberRoleUUID_Rejected(t *testing.T) {
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	svc := rrCatalogSvc(mem, &extRoleRepo{})

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(),
		[]uuid.UUID{rrMemberID}, uuid.New())

	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, "invalid_role", de.Details["code"])
}

// ── Validation: inactive role UUID rejected ───────────────────────────────

func TestReconcileRoles_InactiveRoleUUID_Rejected(t *testing.T) {
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	svc := rrCatalogSvc(mem, &extRoleRepo{})

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(),
		[]uuid.UUID{rrInactiveRoleID}, uuid.New())

	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, "invalid_role", de.Details["code"])
}

// ── Catalog down: fail-open — grant proceeds ──────────────────────────────

func TestReconcileRoles_CatalogDown_FailOpen_GrantProceeds(t *testing.T) {
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	grantCalled := false
	roles := &extRoleRepo{
		listByUserFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return nil, nil
		},
		grantFn: func(_ context.Context, r *domain.TenantRole) (*domain.TenantRole, error) {
			grantCalled = true
			return r, nil
		},
	}
	// Catalog that always errors
	catalogDown := service.NewMembershipService(
		mem, roles, nil, &port.TenantRepositoryNoop{}, nil,
		nil, nil, nil, &passthroughTxRunner{}, nil,
	).WithCatalog(&rrCatalog{err: errors.New("catalog unavailable")})

	_, _, err := catalogDown.ReconcileRoles(context.Background(), uuid.New(), uuid.New(),
		[]uuid.UUID{uuid.New()}, uuid.New())
	require.NoError(t, err, "catalog outage must be fail-open")
	assert.True(t, grantCalled)
}

// ── Event payload: role_id + role_name ───────────────────────────────────

func TestReconcileRoles_GrantEvent_ContainsRoleIDAndName(t *testing.T) {
	tenantID, userID := uuid.New(), uuid.New()
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	roles := &extRoleRepo{
		listByUserFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return nil, nil
		},
		grantFn: func(_ context.Context, r *domain.TenantRole) (*domain.TenantRole, error) {
			return r, nil
		},
	}
	pub := &rrPub{}
	svc := service.NewMembershipService(
		mem, roles, nil, &port.TenantRepositoryNoop{}, nil,
		nil, nil, nil, &rrTxRunner{pub: pub}, nil,
	).WithCatalog(&rrCatalog{})

	_, _, err := svc.ReconcileRoles(
		ownerCtx(), tenantID, userID,
		[]uuid.UUID{rrTenderAdminID}, uuid.New(),
	)
	require.NoError(t, err)

	require.Len(t, pub.events, 1)
	payload, ok := pub.events[0].Data.(domain.TenantRoleGrantedPayload)
	require.True(t, ok)
	assert.Equal(t, rrTenderAdminID, payload.RoleID, "event must carry role_id UUID")
	assert.Equal(t, "tender_admin", payload.RoleName, "event must carry role_name")
}

// ── Revoke: event payload uses role_id ───────────────────────────────────

func TestReconcileRoles_RevokeEvent_ContainsRoleID(t *testing.T) {
	tenantID, userID := uuid.New(), uuid.New()
	mem := &fakeMembershipRepo{findByUserIDFn: func(_ context.Context, t2, u uuid.UUID) (*domain.TenantMembership, error) {
		return &domain.TenantMembership{ID: uuid.New(), TenantID: t2, UserID: u}, nil
	}}
	var revokedID uuid.UUID
	roles := &extRoleRepo{
		listByUserFn: func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
			return []domain.TenantRole{{RoleID: rrTenderAdminID, RoleName: "tender_admin"}}, nil
		},
		revokeFn: func(_ context.Context, _, _, roleID uuid.UUID) (*domain.TenantRole, error) {
			revokedID = roleID
			return &domain.TenantRole{RoleID: roleID, RoleName: "tender_admin"}, nil
		},
		countActiveOwnersFn: func(_ context.Context, _, _ uuid.UUID) (int, error) { return 2, nil },
	}
	pub := &rrPub{}
	svc := service.NewMembershipService(
		mem, roles, nil, &port.TenantRepositoryNoop{}, nil,
		nil, nil, nil, &rrTxRunner{pub: pub}, nil,
	).WithCatalog(&rrCatalog{})

	_, _, err := svc.ReconcileRoles(
		ownerCtx(), tenantID, userID,
		[]uuid.UUID{}, // desired empty → revoke everything
		uuid.New(),
	)
	require.NoError(t, err)
	assert.Equal(t, rrTenderAdminID, revokedID, "Revoke must receive the UUID from currentSet")

	require.Len(t, pub.events, 1)
	payload, ok := pub.events[0].Data.(domain.TenantRoleRevokedPayload)
	require.True(t, ok)
	assert.Equal(t, rrTenderAdminID, payload.RoleID)
	assert.Equal(t, "tender_admin", payload.RoleName)
}

// ownerCtx returns a context carrying the tenant_owner role,
// bypassing the admin-role guard in ReconcileRoles.
func ownerCtx() context.Context {
	return callerCtx("tenant_owner")
}
