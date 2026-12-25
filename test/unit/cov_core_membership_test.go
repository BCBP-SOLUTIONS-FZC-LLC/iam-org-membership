package unit_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errCC = errors.New("cov-core boom")

func ccMembershipSvc(m port.MembershipRepository, r port.TenantRoleRepository, d port.DeptMembershipRepository,
	tn port.TenantRepository, pub port.EventPublisher, log port.Logger,
) *service.MembershipService {
	wf := &fakeWorkflowClient{getDelegateImpactFn: func(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID) (*port.DelegateImpact, error) {
		return &port.DelegateImpact{}, nil
	}}
	return service.NewMembershipService(m, r, d, tn, nil, nil, nil, wf, &injectingTxRunner{pub: pub}, log)
}

func ccRolesList(rs ...domain.TenantRole) func(int) ([]domain.TenantRole, error) {
	return func(int) ([]domain.TenantRole, error) { return rs, nil }
}

func TestCovCore_ListRoleMembers_CatalogErrorKeepsRowName(t *testing.T) {
	log := &stubLogger{}
	roles := &ccRoles{byRole: []domain.TenantRole{{UserID: uuid.New(), RoleName: "from-row"}}}
	svc := ccMembershipSvc(nil, roles, nil, nil, nil, log).WithCatalog(&ccCatalog{byIDErr: errCC})

	got, err := svc.ListRoleMembers(context.Background(), uuid.New(), ccDirectorID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.EqualValues(t, "from-row", got[0].RoleName)
	assert.Equal(t, 1, log.warnCalls)
}

func TestCovCore_SetStatus_GuardedReactivateErrorsBlockWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		lockErr, listErr error
	}{"lock": {lockErr: errCC}, "list roles": {listErr: errCC}} {
		mem := &ccMem{find: ccActive}
		roles := &ccRoles{list: func(int) ([]domain.TenantRole, error) { return nil, tc.listErr }}
		svc := ccMembershipSvc(mem, roles, nil, &ccTenants{lockErr: tc.lockErr}, nil, nil)
		_, err := svc.SetStatus(ccAdminCtx(), uuid.New(), uuid.New(), domain.MembershipActive, 1)
		assert.ErrorIs(t, err, errCC, name)
		assert.Zero(t, mem.setStatus, name)
	}
}

func TestCovCore_SetStatus_SuspendOwnerLookupErrorUnderLock(t *testing.T) {
	mem := &ccMem{find: func(int) (*domain.TenantMembership, error) { return nil, errCC }}
	roles := &ccRoles{list: ccRolesList(domain.TenantRole{RoleName: domain.RoleTenantOwner}), activeOwners: 5}
	svc := ccMembershipSvc(mem, roles, nil, &ccTenants{}, nil, nil)

	_, err := svc.SetStatus(context.Background(), uuid.New(), uuid.New(), domain.MembershipSuspended, 1)
	assert.ErrorIs(t, err, errCC)
	assert.Zero(t, mem.setStatus)
}

func TestCovCore_ReconcileRoles_NonAssignableRoleRefused(t *testing.T) {
	id := uuid.New()
	svc := ccMembershipSvc(nil, nil, nil, nil, nil, nil).
		WithCatalog(&ccCatalog{roles: []domain.CatalogRole{{ID: id, Name: "locked", IsActive: true}}})

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), []uuid.UUID{id}, uuid.New())
	require.ErrorIs(t, err, domain.ErrInvalidRole)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, id, de.Details["role_id"])
}

func TestCovCore_ReconcileRoles_StrippingOwnerRereadFails(t *testing.T) {
	mem := &ccMem{find: func(n int) (*domain.TenantMembership, error) {
		if n > 1 {
			return nil, errCC
		}
		return ccActive(n)
	}}
	roles := &ccRoles{list: ccRolesList(domain.TenantRole{RoleID: ccOwnerID}), owners: 3, activeOwners: 3}
	svc := ccMembershipSvc(mem, roles, nil, &ccTenants{}, nil, nil).WithCatalog(ccStdCatalog())

	granted, revoked, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), nil, uuid.New())
	assert.ErrorIs(t, err, errCC)
	assert.Empty(t, granted)
	assert.Empty(t, revoked)
}

func TestCovCore_ReconcileRoles_EventEnqueueErrorsAbort(t *testing.T) {
	for name, tc := range map[string]struct {
		current []domain.TenantRole
		desired []uuid.UUID
	}{
		"grant":  {desired: []uuid.UUID{ccDirectorID}},
		"revoke": {current: []domain.TenantRole{{RoleID: ccDirectorID}}},
	} {
		svc := ccMembershipSvc(&ccMem{find: ccActive}, &ccRoles{list: ccRolesList(tc.current...)}, nil,
			&ccTenants{}, &ccRec{err: errCC}, nil).WithCatalog(ccStdCatalog())
		_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), tc.desired, uuid.New())
		assert.ErrorIs(t, err, errCC, name)
	}
}

func TestCovCore_ReconcileRoles_OwnerStripWithoutCatalogIsRetriable(t *testing.T) {
	roles := &ccRoles{list: ccRolesList(domain.TenantRole{RoleID: ccOwnerID, RoleName: domain.RoleTenantOwner})}
	svc := ccMembershipSvc(&ccMem{find: ccActive}, roles, nil, &ccTenants{}, nil, nil)

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), nil, uuid.New())
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
}

func TestCovCore_ReconcileRoles_ActiveOwnerCountErrorPropagates(t *testing.T) {
	roles := &ccRoles{list: ccRolesList(domain.TenantRole{RoleID: ccOwnerID}), owners: 3, activeErr: errCC}
	svc := ccMembershipSvc(&ccMem{find: ccActive}, roles, nil, &ccTenants{}, nil, nil).WithCatalog(ccStdCatalog())

	_, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), nil, uuid.New())
	assert.ErrorIs(t, err, errCC)
}

// The target gains tenant_admin after the pre-check: the re-check under the
// tenant lock must still refuse a non-owner caller.
func TestCovCore_RemoveUser_PrivilegeRecheckedUnderLock(t *testing.T) {
	roles := &ccRoles{list: func(n int) ([]domain.TenantRole, error) {
		if n == 1 {
			return nil, nil
		}
		return []domain.TenantRole{{RoleName: domain.RoleTenantAdmin}}, nil
	}}
	mem := &ccMem{find: ccActive}
	pub := &ccRec{}
	svc := ccMembershipSvc(mem, roles, &ccDeptMems{}, &ccTenants{}, pub, nil)

	err := svc.RemoveUser(ccAdminCtx(), uuid.New(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, domain.ErrInsufficientRole)
	assert.Equal(t, 2, roles.lists)
	assert.Empty(t, pub.events)
}

func TestCovCore_AssigneeOverride_DeptLookupErrorIsWrapped(t *testing.T) {
	roles := &ccRoles{list: ccRolesList(domain.TenantRole{RoleName: domain.RoleTenderAdmin})}
	pub := &ccRec{}
	svc := ccMembershipSvc(&ccMem{find: ccActive}, roles, &ccDeptMems{listErr: errCC}, nil, pub, nil)

	err := svc.ValidateAndEmitAssigneeOverride(context.Background(), uuid.New(), uuid.New(), uuid.New(),
		uuid.New(), domain.DeptReviewer, uuid.New())
	require.ErrorIs(t, err, errCC)
	assert.Contains(t, err.Error(), "assignee department membership lookup")
	assert.Empty(t, pub.events)
}

func TestCovCore_RoleLabelUpdate_NameTooLong(t *testing.T) {
	_, err := service.NewRoleLabelService(nil, nil).Update(context.Background(), uuid.New(),
		string(domain.DeptApprover), strings.Repeat("é", 256), 1)
	require.ErrorIs(t, err, domain.ErrValidation)
	assert.Contains(t, err.Error(), "255")
}

func TestCovCore_OwnerContact_ListError(t *testing.T) {
	svc := service.NewTenantOwnerContactService(&ccRoles{byRoleErr: errCC}, &ccTenants{tenant: ccTenant()}).
		WithCatalog(ccStdCatalog())
	ids, err := svc.OwnerUserIDs(context.Background(), uuid.New())
	assert.ErrorIs(t, err, errCC)
	assert.Nil(t, ids)
}

type ccRoster struct{ err error }

func (r ccRoster) ListRoster(context.Context, uuid.UUID) ([]domain.RosterMember, error) {
	return nil, r.err
}

func TestCovCore_Roster_ReadErrorIsNotCached(t *testing.T) {
	cache := newTSCache()
	svc := service.NewTenantRosterService(ccRoster{err: errCC}, &ccTenants{tenant: ccTenant()}, cache)
	_, err := svc.ListMembers(context.Background(), uuid.New(), domain.TenantMemberFilter{}, nil, 10)
	assert.ErrorIs(t, err, errCC)
	assert.Empty(t, cache.set)
}

func TestCovCore_ResetUserMFA_TargetRoleLookupErrorRefuses(t *testing.T) {
	roles := &ccRoles{list: func(int) ([]domain.TenantRole, error) { return nil, errCC }}
	err := ccMembershipSvc(&ccMem{find: ccActive}, roles, nil, nil, nil, nil).
		ResetUserMFA(ccAdminCtx(), uuid.New(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, errCC)
}
