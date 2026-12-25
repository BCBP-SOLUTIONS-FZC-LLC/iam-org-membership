package unit_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ccGM struct{ res *port.GroupResolution }

func (c ccGM) ResolveGroups(context.Context, uuid.UUID, []string) (*port.GroupResolution, error) {
	return c.res, nil
}

type ccTD struct {
	port.TenantDepartmentRepository
	err error
}

func (c ccTD) Find(context.Context, uuid.UUID, uuid.UUID) (*domain.TenantDepartment, error) {
	return nil, c.err
}

func ccResolution() *port.GroupResolution {
	dept := uuid.New()
	return &port.GroupResolution{
		DeptMappings:       []port.ResolvedDeptMapping{{KeycloakGroupName: "g", DepartmentID: dept}},
		DeptRoleMappings:   []port.ResolvedDeptRoleMapping{{KeycloakGroupName: "g", RoleCode: domain.DeptReviewer}},
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{{KeycloakGroupName: "g", RoleID: ccDirectorID, RoleName: "director"}},
	}
}

func ccJIT(deps *ccDeptMems, pub port.EventPublisher) *service.GroupMappingService {
	return service.NewGroupMappingService(&ccMem{find: ccActive}, &ccRoles{}, deps,
		&injectingTxRunner{pub: pub}, nil, ccGM{res: ccResolution()})
}

func TestCovCore_AssignFromGroups_EventEnqueueFailures(t *testing.T) {
	cases := map[string]*domain.DeptMembership{
		domain.EventDepartmentMembershipGranted:      nil,
		domain.EventDepartmentMembershipLevelChanged: {RoleLevel: domain.DeptPreparator},
		domain.EventTenantRoleGranted:                nil,
	}
	for typ, prev := range cases {
		res, err := ccJIT(&ccDeptMems{prev: prev}, &ccRec{failType: typ, err: errCC}).
			AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"g"})
		assert.ErrorIs(t, err, errCC, typ)
		assert.Nil(t, res, typ)
	}
}

func TestCovCore_AssignFromGroups_TenantDepartmentLookup(t *testing.T) {
	// A real lookup failure aborts.
	_, err := ccJIT(&ccDeptMems{}, &ccRec{}).WithTenantDepartments(ccTD{err: errCC}).
		AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"g"})
	assert.ErrorIs(t, err, errCC)

	// A department never activated for the tenant is skipped, not an error.
	res, err := ccJIT(&ccDeptMems{}, &ccRec{}).WithTenantDepartments(ccTD{err: domain.ErrDepartmentNotFound}).
		AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"g"})
	require.NoError(t, err)
	assert.Len(t, res.SkippedDepts, 1)
	assert.Empty(t, res.AssignedDepts)
	assert.Equal(t, []uuid.UUID{ccDirectorID}, res.GrantedTenantRoles)
}

func TestCovCore_TenantPatch_NameTooLong(t *testing.T) {
	name := strings.Repeat("a", 256)
	_, _, err := service.NewTenantService(&ccTenants{}, nil, nil).
		Patch(context.Background(), uuid.New(), &domain.TenantPatch{Name: &name})
	require.ErrorIs(t, err, domain.ErrValidation)
}

func TestCovCore_TenantPatch_ResidencyEventCarriesCaller(t *testing.T) {
	tenant := ccTenant()
	mode := domain.ResidencyModeStrict
	pub := &ccRec{}
	// No audit recorder on the tx: the patch still succeeds.
	svc := service.NewTenantService(&ccTenants{tenant: tenant}, nil, nil).WithTxRunner(&injectingTxRunner{pub: pub})
	_, _, err := svc.Patch(ccAdminCtx(), tenant.ID, &domain.TenantPatch{ResidencyMode: &mode, RecordVersion: 1})
	require.NoError(t, err)
	require.Len(t, pub.events, 1)
	assert.Equal(t, "10.1.2.3", pub.events[0].IPAddress)
	assert.Equal(t, "cov-agent", pub.events[0].UserAgent)
	assert.NotEqual(t, domain.SystemActorID.String(), pub.events[0].Actor)

	failing := service.NewTenantService(&ccTenants{tenant: tenant}, nil, nil).
		WithTxRunner(&injectingTxRunner{pub: &ccRec{err: errCC}})
	_, _, err = failing.Patch(context.Background(), tenant.ID, &domain.TenantPatch{ResidencyMode: &mode, RecordVersion: 1})
	assert.ErrorIs(t, err, errCC)
}

func TestCovCore_TenantPatch_ZeroUpdatedAtFailsAudit(t *testing.T) {
	tenant := ccTenant()
	tenant.UpdatedAt = time.Time{}
	rec := &captureRecorder{}
	loc := "fr"
	svc := service.NewTenantService(&ccTenants{tenant: tenant}, nil, nil).WithTxRunner(&auditTxRunner{rec: rec})
	_, _, err := svc.Patch(context.Background(), tenant.ID, &domain.TenantPatch{DefaultLocale: &loc, RecordVersion: 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "zero OccurredAt")
	assert.Empty(t, rec.entries)
}

// A tenant that cannot be JSON-encoded is served but not cached.
func TestCovCore_TenantGet_UnencodableRowNotCached(t *testing.T) {
	tenant := ccTenant()
	tenant.FeatureFlags = map[string]any{"x": math.NaN()}
	cache := newTSCache()
	got, err := service.NewTenantService(&ccTenants{tenant: tenant}, cache, nil).Get(context.Background(), tenant.ID)
	require.NoError(t, err)
	assert.Same(t, tenant, got)
	assert.Empty(t, cache.set)
}

type ccAutoRepo struct {
	port.TenantRepositoryNoop
	sub uuid.UUID
}

func (r *ccAutoRepo) SetAutomationPrincipalID(_ context.Context, _, sub uuid.UUID) error {
	r.sub = sub
	return errCC
}

func TestCovCore_TenantSetAutomationPrincipalID_Delegates(t *testing.T) {
	repo, sub := &ccAutoRepo{}, uuid.New()
	err := service.NewTenantService(repo, nil, nil).SetAutomationPrincipalID(context.Background(), uuid.New(), sub)
	assert.ErrorIs(t, err, errCC)
	assert.Equal(t, sub, repo.sub)
}

func TestCovCore_Branding_StepErrorsPropagate(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]struct {
		repo *ccTenants
		pub  *ccRec
	}{
		"plan check read": {&ccTenants{find: func(int) (*domain.Tenant, error) { return nil, boom }}, &ccRec{}},
		"lock":            {&ccTenants{lockErr: boom}, &ccRec{}},
		"read in tx": {&ccTenants{find: func(n int) (*domain.Tenant, error) {
			if n > 1 {
				return nil, boom
			}
			return ccTenant(), nil
		}}, &ccRec{}},
		"set key": {&ccTenants{tenant: ccTenant(), setLogo: boom}, &ccRec{}},
		"enqueue": {&ccTenants{tenant: ccTenant()}, &ccRec{err: boom}},
	}
	for name, tc := range cases {
		if tc.repo.tenant == nil {
			tc.repo.tenant = ccTenant()
		}
		store := &fakeLogoStore{info: &port.LogoObjectInfo{Size: 10, ContentType: "image/png"}}
		tenants := service.NewTenantService(tc.repo, nil, nil).WithPlanCatalog(&fakePlanReader{plan: logoPlan})
		svc := service.NewBrandingService(tenants, tc.repo, store, &injectingTxRunner{pub: tc.pub})
		id := uuid.New()
		got, err := svc.ConfirmLogo(context.Background(), id, domain.NewLogoKey(id))
		assert.ErrorIs(t, err, boom, name)
		assert.Nil(t, got, name)
		assert.Empty(t, store.deleted, name)
	}
}

func TestCovCore_AuthZ_RoleNameOutageWarnsViaLogger(t *testing.T) {
	log := &stubLogger{}
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		return &port.MembershipProjectionRow{
			MembershipStatus: domain.MembershipActive, TenantPlan: domain.PlanPro,
			RoleIDs: []uuid.UUID{ccDirectorID}, TenantFeatureFlags: map[string]any{},
		}, nil
	}}
	svc := service.NewAuthZService(repo, &fakePlanReader{plan: &domain.Plan{Code: domain.PlanPro}}, &fakeDeptReader{}, nil).
		WithRoles(&ccCatalog{err: errCC}).WithLogger(log)
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	require.Len(t, proj.Roles, 2) // derived member + the unresolved grant
	assert.Equal(t, ccDirectorID, proj.Roles[1].RoleID)
	assert.Empty(t, proj.Roles[1].RoleName)
	assert.Positive(t, log.warnCalls)
}

type ccRolesClient struct {
	port.CatalogAdminClient
	roles []port.CatalogRole
	err   error
}

func (c ccRolesClient) Roles(context.Context, uuid.UUID) ([]port.CatalogRole, error) {
	return c.roles, c.err
}

type ccJunkCache struct{ port.Cache }

func (ccJunkCache) Get(context.Context, string) ([]byte, error)              { return []byte("{junk"), nil }
func (ccJunkCache) Set(context.Context, string, []byte, time.Duration) error { return nil }

func TestCovCore_Catalog_FindRoleByName(t *testing.T) {
	_, err := service.NewCatalogService(ccRolesClient{err: errCC}, nil).
		FindRoleByName(context.Background(), uuid.New(), "x")
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)

	// A corrupt cache entry is ignored and the live catalog answers.
	got, err := service.NewCatalogService(ccRolesClient{roles: []port.CatalogRole{{ID: ccDirectorID, Name: "director"}}}, ccJunkCache{}).
		FindRoleByName(context.Background(), uuid.New(), "director")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, ccDirectorID, got.ID)
}
