// Unit tests for fresh reads (I-8 and I-17 with `Cache-Control: no-cache`,
// LLD rev 2.79): no cache is read or written, and the Catalog lookups go to
// the uncached readers, never the cached ones.
package unit_test

import (
	"context"
	"encoding/json"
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

// forbiddenCache fails the test on any access.
func forbiddenCache(t *testing.T) *cfgCache {
	t.Helper()
	return &cfgCache{
		getFn: func(_ context.Context, key string) ([]byte, error) {
			t.Errorf("a fresh read must not read the cache (key %s)", key)
			return nil, nil
		},
		setFn: func(_ context.Context, key string, _ []byte, _ time.Duration) error {
			t.Errorf("a fresh read must not write the cache (key %s)", key)
			return nil
		},
	}
}

func starterPlan(flag string) *domain.Plan {
	return &domain.Plan{Code: domain.PlanStarter, FeatureSet: map[string]any{flag: true}}
}

func TestFreshRead_I8_BypassesMembershipAndCatalogCaches(t *testing.T) {
	tenantID, userID, deptID := uuid.New(), uuid.New(), uuid.New()
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		row := authzRow()
		row.MembershipStatus = domain.MembershipSuspended
		row.Departments = []domain.DeptMembershipView{{DepartmentID: deptID, RoleLevel: "reviewer"}}
		return row, nil
	}}
	svc := service.NewAuthZService(repo,
		&fakePlanReader{plan: starterPlan("cached_flag")},
		&fakeDeptReader{depts: []domain.Department{{ID: deptID, Code: "CACHED"}}},
		forbiddenCache(t)).
		WithFreshCatalog(
			&fakePlanReader{plan: starterPlan("live_flag")},
			&fakeDeptReader{depts: []domain.Department{{ID: deptID, Code: "LIVE"}}},
			nil)

	got, err := svc.GetMembershipFresh(context.Background(), tenantID, userID)
	require.NoError(t, err)
	assert.Equal(t, domain.MembershipSuspended, got.Status)
	assert.Equal(t, []string{"live_flag"}, got.FeatureFlags)
	require.Len(t, got.Departments, 1)
	assert.Equal(t, "LIVE", got.Departments[0].Code)
}

func TestFreshRead_I8_WithoutFreshCatalog_OmitsRatherThanUsesCachedReaders(t *testing.T) {
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		return authzRow(), nil
	}}
	svc := service.NewAuthZService(repo, &fakePlanReader{plan: starterPlan("cached_flag")}, &fakeDeptReader{}, forbiddenCache(t))

	got, err := svc.GetMembershipFresh(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	assert.Empty(t, got.FeatureFlags)
}

func TestFreshRead_I8_NoRow(t *testing.T) {
	for name, auto := range map[string]bool{"not a member": false, "automation principal": true} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeAuthZRepo{
				findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
					return nil, nil
				},
				isAutoFn: func(context.Context, uuid.UUID, uuid.UUID) (bool, error) { return auto, nil },
			}
			svc := service.NewAuthZService(repo, &fakePlanReader{}, &fakeDeptReader{}, forbiddenCache(t))

			got, err := svc.GetMembershipFresh(context.Background(), uuid.New(), uuid.New())
			if auto {
				require.NoError(t, err)
				assert.True(t, got.IsAutomationPrincipal)
				return
			}
			assert.ErrorIs(t, err, domain.ErrMemberNotFound)
		})
	}
}

func TestFreshRead_I8_DatabaseErrorIsReturned(t *testing.T) {
	boom := errors.New("db down")
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		return nil, boom
	}}
	svc := service.NewAuthZService(repo, &fakePlanReader{}, &fakeDeptReader{}, forbiddenCache(t))

	_, err := svc.GetMembershipFresh(context.Background(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, boom, "no stale fallback when the database fails")
}

func TestCatalogUncached_NoCacheNoStaleFallback(t *testing.T) {
	var fail bool
	client := &fakeCatalogAdminClient{plansFn: func(context.Context) ([]port.CatalogPlan, error) {
		if fail {
			return nil, errors.New("catalog down")
		}
		return []port.CatalogPlan{{Code: domain.PlanStarter}}, nil
	}}
	cache := newCatalogTestCache()
	cached := service.NewCatalogService(client, cache)
	uncached := cached.Uncached()

	_, err := uncached.Plans(context.Background())
	require.NoError(t, err)
	assert.Empty(t, cache.data, "an uncached read writes nothing back")

	_, err = cached.Plans(context.Background())
	require.NoError(t, err)
	fail = true
	_, err = cached.Plans(context.Background())
	require.NoError(t, err, "precondition: the cached reader still answers")
	_, err = uncached.Plans(context.Background())
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
}

func TestFreshRead_I17_TenantAndBrandingBypassCaches(t *testing.T) {
	tenantID := uuid.New()
	stale, err := json.Marshal(&domain.Tenant{ID: tenantID, Status: domain.StatusActive})
	require.NoError(t, err)
	repo := &fakeTenantRepo{findByIDFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) {
		return &domain.Tenant{ID: tenantID, Plan: domain.PlanStarter, Status: domain.StatusSuspended}, nil
	}}
	cache := &cfgCache{getFn: func(context.Context, string) ([]byte, error) { return stale, nil }}
	logo := &domain.Plan{Code: domain.PlanStarter, CustomBranding: domain.BrandingLogo}
	svc := service.NewTenantService(repo, cache, nil).
		WithPlanCatalog(&fakePlanReader{plan: logo})

	cachedRead, err := svc.Get(context.Background(), tenantID)
	require.NoError(t, err)
	require.Equal(t, domain.StatusActive, cachedRead.Status, "precondition: om:tenant is stale")

	got, err := svc.GetFresh(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusSuspended, got.Status)
	assert.Empty(t, cache.setCalls, "a fresh read writes no cache")

	level, err := svc.EffectiveBrandingFresh(context.Background(), got)
	require.NoError(t, err)
	assert.Equal(t, domain.BrandingNone, level, "without an uncached reader the cached one is not used")

	level, err = svc.WithFreshPlanCatalog(&fakePlanReader{plan: logo}).EffectiveBrandingFresh(context.Background(), got)
	require.NoError(t, err)
	assert.Equal(t, domain.BrandingLogo, level)
}

// A failed automation-principal lookup is an error, never "not a member": a
// fresh 404 is final for the caller.
func TestI8_AutomationLookupError_IsNotNotFound(t *testing.T) {
	boom := errors.New("db down")
	repo := &fakeAuthZRepo{
		findFn:   func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) { return nil, nil },
		isAutoFn: func(context.Context, uuid.UUID, uuid.UUID) (bool, error) { return false, boom },
	}
	svc := service.NewAuthZService(repo, &fakePlanReader{}, &fakeDeptReader{}, nil)

	for name, read := range map[string]func(context.Context, uuid.UUID, uuid.UUID) (*service.MembershipProjection, error){
		"cached": svc.GetMembership,
		"fresh":  svc.GetMembershipFresh,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read(context.Background(), uuid.New(), uuid.New())
			assert.ErrorIs(t, err, boom)
			assert.NotErrorIs(t, err, domain.ErrMemberNotFound)
		})
	}
}

// deadlinePlanReader records how much of the catalog budget is left when the
// plan lookup starts.
type deadlinePlanReader struct {
	fakePlanReader
	left time.Duration
}

func (r *deadlinePlanReader) PlanByCode(ctx context.Context, code domain.TenantPlan) (*domain.Plan, error) {
	if deadline, ok := ctx.Deadline(); ok {
		r.left = time.Until(deadline)
	}
	return r.fakePlanReader.PlanByCode(ctx, code)
}

// A database read slower than the 500 ms catalog budget does not spend it.
func TestFreshRead_I8_CatalogBudgetStartsAfterTheDatabaseRead(t *testing.T) {
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		time.Sleep(600 * time.Millisecond)
		return authzRow(), nil
	}}
	plans := &deadlinePlanReader{fakePlanReader: fakePlanReader{plan: starterPlan("live_flag")}}
	svc := service.NewAuthZService(repo, &fakePlanReader{}, &fakeDeptReader{}, forbiddenCache(t)).
		WithFreshCatalog(plans, &fakeDeptReader{}, nil)

	_, err := svc.GetMembershipFresh(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	assert.Greater(t, plans.left, 400*time.Millisecond)
}
