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

func ccTrial(pub port.EventPublisher) *service.ProvisioningService {
	return buildFullTrialSvc(&tsTenantRepo{}, &tsTenantDeptRepo{}, &tsLabelRepo{}, &tsMembershipRepo{}, &tsRoleRepo{},
		&fakeDeptReader{}, &fakePlanReader{plan: &domain.Plan{Code: domain.PlanPro, TrialDurationDays: 14}},
		&injectingTxRunner{pub: pub})
}

func ccTrialInput() service.TrialSignupInput {
	return service.TrialSignupInput{TenantID: uuid.New(), Slug: "acme-co", Name: "Acme", Plan: domain.PlanPro, OwnerUserID: uuid.New()}
}

func TestCovCore_TrialSignup_EachEventEnqueueFailureAbortsSignup(t *testing.T) {
	for _, typ := range []string{
		domain.EventTenantCreated, domain.EventTrialStarted, domain.EventTenantRoleGranted,
	} {
		tn, _, err := ccTrial(&ccRec{failType: typ, err: errCC}).TrialSignup(context.Background(), ccTrialInput())
		assert.ErrorIs(t, err, errCC, typ)
		assert.Nil(t, tn, typ)
	}
}

func TestCovCore_TrialSignup_NoOwnerRoleFailsClosed(t *testing.T) {
	for name, c := range map[string]*ccCatalog{"lookup error": {err: errCC}, "role missing": {}} {
		_, _, err := ccTrial(&ccRec{}).WithCatalog(c).TrialSignup(context.Background(), ccTrialInput())
		assert.ErrorIs(t, err, domain.ErrCatalogUnavailable, name)
	}
}

func ccProv(tn port.TenantRepository, m port.MembershipRepository, r port.TenantRoleRepository,
	d port.DeptMembershipRepository, pub port.EventPublisher, cache port.Cache,
) *service.ProvisioningService {
	return service.NewProvisioningService(tn, m, r, d, nil, nil, nil, nil, &injectingTxRunner{pub: pub}, cache, nil).
		WithCatalog(ccStdCatalog())
}

func TestCovCore_SetMembershipStatus_SuspendStepErrorsPropagate(t *testing.T) {
	owner := ccRolesList(domain.TenantRole{RoleID: ccOwnerID})
	cases := map[string]struct {
		tenants *ccTenants
		mem     *ccMem
		roles   *ccRoles
	}{
		"lock":           {&ccTenants{lockErr: errCC}, &ccMem{find: ccActive}, &ccRoles{}},
		"find":           {&ccTenants{}, &ccMem{find: func(int) (*domain.TenantMembership, error) { return nil, errCC }}, &ccRoles{}},
		"list roles":     {&ccTenants{}, &ccMem{find: ccActive}, &ccRoles{list: func(int) ([]domain.TenantRole, error) { return nil, errCC }}},
		"owner count":    {&ccTenants{}, &ccMem{find: ccActive}, &ccRoles{list: owner, activeErr: errCC}},
		"mark ownerless": {&ccTenants{markErr: errCC}, &ccMem{find: ccActive}, &ccRoles{list: owner}},
	}
	for name, tc := range cases {
		got, err := ccProv(tc.tenants, tc.mem, tc.roles, nil, nil, nil).
			SetMembershipStatus(context.Background(), uuid.New(), uuid.New(), domain.MembershipSuspended, 1)
		assert.ErrorIs(t, err, errCC, name)
		assert.Nil(t, got, name)
	}
}

type ccDelFailCache struct{ port.Cache }

func (ccDelFailCache) Delete(context.Context, ...string) error { return errCC }

func TestCovCore_SetMembershipStatus_CacheEvictionFailureOnlyWarns(t *testing.T) {
	log := &stubLogger{}
	svc := ccProv(&ccTenants{}, &ccMem{find: ccActive}, &ccRoles{}, nil, nil, ccDelFailCache{}).WithLogger(log)
	got, err := svc.SetMembershipStatus(context.Background(), uuid.New(), uuid.New(), domain.MembershipActive, 1)
	require.NoError(t, err)
	assert.Equal(t, domain.MembershipActive, got.Status)
	assert.Equal(t, 1, log.warnCalls)
}

func TestCovCore_DeleteMember_TenantGoneIsNoop(t *testing.T) {
	mem := &ccMem{find: ccActive}
	err := ccProv(&ccTenants{lockErr: domain.ErrTenantNotFound}, mem, &ccRoles{}, nil, nil, nil).
		DeleteMember(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	assert.Zero(t, mem.finds)
}

func TestCovCore_DeleteMember_EachEventEnqueueFailureAborts(t *testing.T) {
	for _, typ := range []string{
		domain.EventTenantRoleRevoked, domain.EventDepartmentMembershipRevoked, domain.EventMembershipRevoked,
	} {
		svc := ccProv(&ccTenants{}, &ccMem{find: ccActive},
			&ccRoles{softAll: []domain.TenantRole{{RoleID: ccAdminID}}},
			&ccDeptMems{softAll: []domain.DeptMembership{{DepartmentID: uuid.New()}}},
			&ccRec{failType: typ, err: errCC}, nil)
		err := svc.DeleteMember(context.Background(), uuid.New(), uuid.New())
		assert.ErrorIs(t, err, errCC, typ)
	}
}

func TestCovCore_DeleteMember_LockErrorPropagates(t *testing.T) {
	mem := &ccMem{find: ccActive}
	err := ccProv(&ccTenants{lockErr: errCC}, mem, &ccRoles{}, nil, nil, nil).
		DeleteMember(context.Background(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, errCC)
	assert.Zero(t, mem.finds)
}
