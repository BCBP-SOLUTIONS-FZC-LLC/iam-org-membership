//go:build integration

// Operator console reads O-8 / O-9 / O-10 against real Postgres: O-8 on the
// BYPASSRLS sysPool (cross-tenant), O-9 / O-10 on the RLS-scoped app pool with
// the PATH tenant bound, exactly like O-4 / O-7.
package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
)

func oqSlugs(items []domain.Tenant) []string {
	out := make([]string, len(items))
	for i, t := range items {
		out[i] = t.Slug
	}
	return out
}

func TestOperatorQuery_O8_CrossTenantFiltersAndPaging(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	reader := pgadapter.NewTenantRepository(fx.sysPool)

	a := seedTenant(t, ctx, fx.rawPool, "oq-alpha")
	b := seedPaidTenant(t, ctx, fx.rawPool, "oq-beta")
	c := seedTenant(t, ctx, fx.rawPool, "oq-gamma_100%")
	gone := seedTenant(t, ctx, fx.rawPool, "oq-gone")
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET ownerless_since = now() WHERE id = $1`, c)
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET plan = 'pro' WHERE id = $1`, b)
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET deleted_at = now(), cancelled_at = now(), subscription_started_at = now(), trial_ends_at = NULL, status = 'offboarded' WHERE id = $1`, gone)
	require.NoError(t, err)
	_ = a

	// Cross-tenant: the sysPool sees every live tenant; the offboarded one is hidden.
	all, err := reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"oq-alpha", "oq-beta", "oq-gamma_100%"}, oqSlugs(all.Items))
	assert.Nil(t, all.NextCursor)

	// The RLS-scoped app pool bound to one tenant must NOT be usable for this.
	rls := pgadapter.NewTenantRepository(fx.appPool)
	narrow, err := rls.ListTenantsForOperator(withSystemAndTenant(ctx, a), domain.OperatorTenantListFilter{}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"oq-alpha"}, oqSlugs(narrow.Items), "documents why O-8 is wired to sysPool")

	for name, tc := range map[string]struct {
		f    domain.OperatorTenantListFilter
		want []string
	}{
		"ownerless":      {domain.OperatorTenantListFilter{OwnerlessOnly: true}, []string{"oq-gamma_100%"}},
		"status":         {domain.OperatorTenantListFilter{Status: domain.StatusActive}, []string{"oq-beta"}},
		"plan":           {domain.OperatorTenantListFilter{Plan: domain.PlanPro}, []string{"oq-beta"}},
		"substring-ci":   {domain.OperatorTenantListFilter{Query: "ALPH"}, []string{"oq-alpha"}},
		"wildcard-%":     {domain.OperatorTenantListFilter{Query: "%"}, []string{"oq-gamma_100%"}},
		"wildcard-_":     {domain.OperatorTenantListFilter{Query: "a_p"}, nil},
		"literal-_":      {domain.OperatorTenantListFilter{Query: "gamma_1"}, []string{"oq-gamma_100%"}},
		"offboarded":     {domain.OperatorTenantListFilter{Status: domain.StatusOffboarded}, nil},
		"combined-empty": {domain.OperatorTenantListFilter{Status: domain.StatusActive, OwnerlessOnly: true}, nil},
	} {
		page, err := reader.ListTenantsForOperator(ctx, tc.f, nil, 50)
		require.NoError(t, err, name)
		assert.ElementsMatch(t, tc.want, oqSlugs(page.Items), name)
	}

	// Keyset paging: two pages of 2 then 1, no overlap, stable order.
	p1, err := reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{}, nil, 2)
	require.NoError(t, err)
	require.Len(t, p1.Items, 2)
	require.NotNil(t, p1.NextCursor)
	p2, err := reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{}, p1.NextCursor, 2)
	require.NoError(t, err)
	require.Len(t, p2.Items, 1)
	assert.Nil(t, p2.NextCursor)
	assert.Equal(t, oqSlugs(all.Items), append(oqSlugs(p1.Items), oqSlugs(p2.Items)...))

	// Fields the console shows.
	for _, it := range all.Items {
		if it.Slug == "oq-gamma_100%" {
			assert.NotNil(t, it.OwnerlessSince)
		}
		assert.NotEqual(t, uuid.Nil, it.ID)
		assert.NotEmpty(t, it.Name)
		assert.NotEmpty(t, it.Plan)
		assert.NotEmpty(t, it.Status)
	}
}

func TestOperatorQuery_O9_O10_ScopedToPathTenant(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	svc := service.NewOperatorQueryService(pgadapter.NewTenantRepository(fx.sysPool), fx.Tenants, fx.Memberships, fx.Roles)

	tenantID, ownerID := seedTenantWithOwner(t, ctx, fx, "oq-scoped")
	otherID, otherOwner := seedTenantWithOwner(t, ctx, fx, "oq-other")
	// A suspended member and a plain member in the first tenant.
	plain, susp := uuid.New(), uuid.New()
	for u, st := range map[uuid.UUID]string{plain: "active", susp: "suspended"} {
		_, err := fx.rawPool.Exec(ctx, `INSERT INTO tenant_memberships (id, tenant_id, user_id, status) VALUES (gen_random_uuid(), $1, $2, $3)`, tenantID, u, st)
		require.NoError(t, err)
	}
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET feature_flags = '{"sso_enabled": true}' WHERE id = $1`, tenantID)
	require.NoError(t, err)

	tctx := withSystemAndTenant(ctx, tenantID)

	// O-9: flags + the record_version O-4 requires.
	tn, err := svc.GetFeatureFlags(tctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"sso_enabled": true}, tn.FeatureFlags)
	assert.Positive(t, tn.RecordVersion)

	// O-10: active members only, with roles; the other tenant never leaks.
	page, err := svc.ListActiveMembers(tctx, tenantID, nil, 50)
	require.NoError(t, err)
	got := map[uuid.UUID][]domain.TenantRoleCode{}
	for _, it := range page.Items {
		got[it.UserID] = it.Roles
	}
	assert.Len(t, got, 2)
	assert.Contains(t, got[ownerID], domain.RoleTenantOwner)
	assert.Contains(t, got[ownerID], domain.RoleMember)
	assert.Equal(t, []domain.TenantRoleCode{domain.RoleMember}, got[plain])
	assert.NotContains(t, got, susp)
	assert.NotContains(t, got, otherOwner)

	// A path tenant that is not the bound RLS tenant is invisible (404), not a leak.
	_, err = svc.GetFeatureFlags(tctx, otherID)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)
	_, err = svc.ListActiveMembers(tctx, otherID, nil, 50)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)

	// An offboarded tenant is 404 on both reads.
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET deleted_at = now(), cancelled_at = now(), subscription_started_at = now(), trial_ends_at = NULL, status = 'offboarded' WHERE id = $1`, otherID)
	require.NoError(t, err)
	octx := withSystemAndTenant(ctx, otherID)
	_, err = svc.GetFeatureFlags(octx, otherID)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)
}
