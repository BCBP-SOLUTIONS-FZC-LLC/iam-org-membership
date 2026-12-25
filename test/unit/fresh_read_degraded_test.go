// Fresh reads while Catalog is down or slow (LLD rev 2.79, §6.4): the database
// values are still answered, the catalog-derived fields are left empty, and a
// slow Catalog is cut off at the 500 ms budget.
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

// stubCatalog answers every catalog call the same way.
type stubCatalog struct {
	port.CatalogAdminClient
	call func(ctx context.Context) error
}

func (s stubCatalog) Departments(ctx context.Context) ([]port.CatalogDepartment, error) {
	return []port.CatalogDepartment{{Code: "LIVE"}}, s.call(ctx)
}

func (s stubCatalog) Plans(ctx context.Context) ([]port.CatalogPlan, error) {
	return []port.CatalogPlan{{Code: domain.PlanStarter, CustomBranding: "logo"}}, s.call(ctx)
}

func (s stubCatalog) Roles(ctx context.Context, _ uuid.UUID) ([]port.CatalogRole, error) {
	return []port.CatalogRole{{ID: uuid.New(), Name: "member"}}, s.call(ctx)
}

func catalogDown(context.Context) error { return errors.New("catalog down") }

func catalogHangs(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestFreshRead_CatalogDownOrSlow(t *testing.T) {
	roleID, deptID := uuid.New(), uuid.New()
	repo := &fakeAuthZRepo{findFn: func(context.Context, uuid.UUID, uuid.UUID) (*port.MembershipProjectionRow, error) {
		row := authzRow()
		row.RoleIDs = []uuid.UUID{roleID}
		row.Departments = []domain.DeptMembershipView{{DepartmentID: deptID, RoleLevel: "reviewer"}}
		row.TenantFeatureFlags = map[string]any{"own_flag": true}
		return row, nil
	}}
	tenant := &domain.Tenant{ID: uuid.New(), Plan: domain.PlanStarter}

	for name, call := range map[string]func(context.Context) error{"down": catalogDown, "slow": catalogHangs} {
		t.Run(name, func(t *testing.T) {
			live := service.NewCatalogService(stubCatalog{call: call}, forbiddenCache(t)).Uncached()
			authz := service.NewAuthZService(repo, nil, nil, forbiddenCache(t)).WithFreshCatalog(live, live, live)

			start := time.Now()
			got, err := authz.GetMembershipFresh(context.Background(), uuid.New(), uuid.New())
			require.NoError(t, err)
			assert.Less(t, time.Since(start), 2*time.Second, "bounded by the catalog budget")
			require.Len(t, got.Roles, 2, "member plus the held role")
			assert.Equal(t, roleID, got.Roles[1].RoleID, "role ids come from the database")
			assert.Empty(t, got.Roles[1].RoleName)
			require.Len(t, got.Departments, 1)
			assert.Empty(t, got.Departments[0].Code)
			assert.Equal(t, []string{"own_flag"}, got.FeatureFlags, "only the tenant's own override")

			tenants := service.NewTenantService(&fakeTenantRepo{}, nil, nil).WithFreshPlanCatalog(live)
			level, _ := tenants.EffectiveBrandingFresh(context.Background(), tenant)
			assert.Equal(t, domain.BrandingNone, level, "the logo is hidden when the plan is unknown")
		})
	}
}

func TestCatalogUncached_DepartmentsAndRolesHaveNoStaleFallback(t *testing.T) {
	var fail bool
	cache := newCatalogTestCache()
	cached := service.NewCatalogService(stubCatalog{call: func(context.Context) error {
		if fail {
			return errors.New("catalog down")
		}
		return nil
	}}, cache)
	uncached, tenantID, ctx := cached.Uncached(), uuid.New(), context.Background()

	_, err := uncached.Departments(ctx)
	require.NoError(t, err)
	_, err = uncached.Roles(ctx, tenantID)
	require.NoError(t, err)
	assert.Empty(t, cache.data, "an uncached read writes nothing back")

	_, err = cached.Departments(ctx)
	require.NoError(t, err)
	_, err = cached.Roles(ctx, tenantID)
	require.NoError(t, err)
	fail = true

	_, err = uncached.Departments(ctx)
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
	_, err = uncached.Roles(ctx, tenantID)
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
}
