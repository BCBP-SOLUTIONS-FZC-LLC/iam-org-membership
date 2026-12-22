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
	got := map[uuid.UUID][]string{}
	for _, it := range page.Items {
		got[it.UserID] = it.Roles
	}
	assert.Len(t, got, 2)
	assert.Contains(t, got[ownerID], domain.RoleMember, "member always present (TR-7)")
	assert.Equal(t, []string{domain.RoleMember}, got[plain], "plain member has only the derived member role")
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

func TestOperatorQuery_O8_KeysetStableWithEqualCreatedAt(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	reader := pgadapter.NewTenantRepository(fx.sysPool)
	const n = 7
	for i := 0; i < n; i++ {
		seedTenant(t, ctx, fx.rawPool, uniqSlug("eq"))
	}
	// Force one identical created_at on every row: only the id tiebreak orders them.
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET created_at = '2026-01-01T00:00:00Z'`)
	require.NoError(t, err)

	var seen []uuid.UUID
	var cur *domain.OperatorTenantListCursor
	for pages := 0; pages < 10; pages++ {
		p, err := reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{}, cur, 3)
		require.NoError(t, err)
		for _, it := range p.Items {
			seen = append(seen, it.ID)
		}
		if p.NextCursor == nil {
			break
		}
		cur = p.NextCursor
	}
	require.Len(t, seen, n, "no row skipped or repeated across pages")
	uniq := map[uuid.UUID]bool{}
	for _, id := range seen {
		uniq[id] = true
	}
	assert.Len(t, uniq, n)
	for i := 1; i < len(seen); i++ {
		assert.Less(t, seen[i-1].String(), seen[i].String(), "id is the tiebreak")
	}
}

func TestOperatorQuery_O8_CombinedFiltersAndSoftDelete(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	reader := pgadapter.NewTenantRepository(fx.sysPool)
	a := seedPaidTenant(t, ctx, fx.rawPool, "cmb-acme-one")
	b := seedPaidTenant(t, ctx, fx.rawPool, "cmb-acme-two")
	c := seedTenant(t, ctx, fx.rawPool, "cmb-acme-three")
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET plan='pro' WHERE id = ANY($1)`, []uuid.UUID{a, b})
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET ownerless_since = now() WHERE id = ANY($1)`, []uuid.UUID{b, c})
	require.NoError(t, err)
	// Soft-deleted row that would otherwise match every filter.
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET deleted_at = now() WHERE id = $1`, a)
	require.NoError(t, err)

	page, err := reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{
		Status: domain.StatusActive, Plan: domain.PlanPro, OwnerlessOnly: true, Query: "ACME",
	}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"cmb-acme-two"}, oqSlugs(page.Items))

	page, err = reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{Query: "acme"}, nil, 50)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"cmb-acme-two", "cmb-acme-three"}, oqSlugs(page.Items), "soft-deleted excluded")

	// q matches the name too, not only the slug.
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET name = 'Zeta Holdings' WHERE id = $1`, c)
	require.NoError(t, err)
	page, err = reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{Query: "zeta hold"}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"cmb-acme-three"}, oqSlugs(page.Items))

	// Backslash is literal.
	page, err = reader.ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{Query: `\`}, nil, 50)
	require.NoError(t, err)
	assert.Empty(t, page.Items)
}

// Dev fallback: with SYSTEM_DATABASE_URL unset main.go reuses the app DSN for
// the "sysPool", so the reader is RLS-filtered. O-8 then lists only the
// tenant bound in the GUC (and nothing when none is bound), never an error.
func TestOperatorQuery_O8_DevFallbackAppPoolIsRLSFiltered(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	a := seedTenant(t, ctx, fx.rawPool, "dev-a")
	seedTenant(t, ctx, fx.rawPool, "dev-b")
	fallback := pgadapter.NewTenantRepository(fx.appPool)

	p, err := fallback.ListTenantsForOperator(withSystemAndTenant(ctx, a), domain.OperatorTenantListFilter{}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"dev-a"}, oqSlugs(p.Items))

	p, err = fallback.ListTenantsForOperator(withSystemAndTenant(ctx, uuid.Nil), domain.OperatorTenantListFilter{}, nil, 50)
	require.NoError(t, err)
	assert.Empty(t, p.Items, "nil tenant sentinel binds no row under RLS")

	// The real BYPASSRLS pool, with the same nil-tenant context, sees both.
	full, err := pgadapter.NewTenantRepository(fx.sysPool).ListTenantsForOperator(withSystemAndTenant(ctx, uuid.Nil), domain.OperatorTenantListFilter{}, nil, 50)
	require.NoError(t, err)
	assert.Len(t, full.Items, 2)
}

func TestOperatorQuery_O10_RealRepoFillBudgetAndCursor(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	svc := service.NewOperatorQueryService(pgadapter.NewTenantRepository(fx.sysPool), fx.Tenants, fx.Memberships, fx.Roles)
	tenantID := seedTenant(t, ctx, fx.rawPool, "o10-budget")
	// 1 active, then 12 suspended, then 1 active; limit 1 reads one row per repo page.
	insert := func(status string, i int) uuid.UUID {
		u := uuid.New()
		_, err := fx.rawPool.Exec(ctx, `INSERT INTO tenant_memberships (id, tenant_id, user_id, status, created_at)
			VALUES (gen_random_uuid(), $1, $2, $3::membership_status, '2026-01-01T00:00:00Z'::timestamptz + $4 * interval '1 minute')`, tenantID, u, status, i)
		require.NoError(t, err)
		return u
	}
	first := insert("active", 0)
	for i := 1; i <= 12; i++ {
		insert("suspended", i)
	}
	last := insert("active", 13)

	tctx := withSystemAndTenant(ctx, tenantID)
	p1, err := svc.ListActiveMembers(tctx, tenantID, nil, 1)
	require.NoError(t, err)
	require.Len(t, p1.Items, 1)
	assert.Equal(t, first, p1.Items[0].UserID)
	assert.Contains(t, p1.Items[0].Roles, domain.RoleMember, "TR-7: derived member role must appear")
	require.NotNil(t, p1.NextCursor)

	// Walk on: pages may be empty (budget of 10 repo pages) but each carries a
	// cursor until the last active member is returned.
	var got []uuid.UUID
	cur := p1.NextCursor
	for i := 0; i < 20 && cur != nil; i++ {
		p, err := svc.ListActiveMembers(tctx, tenantID, cur, 1)
		require.NoError(t, err)
		for _, it := range p.Items {
			got = append(got, it.UserID)
		}
		cur = p.NextCursor
	}
	assert.Equal(t, []uuid.UUID{last}, got, "the later active member is reachable across the empty stretch")
}

func TestOperatorQuery_O9_O10_CannotReadAnotherTenantUnderRLS(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	svc := service.NewOperatorQueryService(pgadapter.NewTenantRepository(fx.sysPool), fx.Tenants, fx.Memberships, fx.Roles)
	a, _ := seedTenantWithOwner(t, ctx, fx, "rls-a")
	b, bOwner := seedTenantWithOwner(t, ctx, fx, "rls-b")
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET feature_flags = '{"sso_enabled": true}' WHERE id = $1`, b)
	require.NoError(t, err)

	// GUC bound to A; the path names B.
	actx := withSystemAndTenant(ctx, a)
	_, err = svc.GetFeatureFlags(actx, b)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)
	_, err = svc.ListActiveMembers(actx, b, nil, 50)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)

	// Bound to B (what the handler does with the path tenant): B's data, not A's.
	bctx := withSystemAndTenant(ctx, b)
	tn, err := svc.GetFeatureFlags(bctx, b)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"sso_enabled": true}, tn.FeatureFlags)
	page, err := svc.ListActiveMembers(bctx, b, nil, 50)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, bOwner, page.Items[0].UserID)
}

func TestOperatorQuery_ReadOnly_NoOutboxAuditOrRowChanges(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	svc := service.NewOperatorQueryService(pgadapter.NewTenantRepository(fx.sysPool), fx.Tenants, fx.Memberships, fx.Roles)
	tenantID, _ := seedTenantWithOwner(t, ctx, fx, "ro")

	snap := func() (outbox, audit int, ver int64) {
		require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT count(*) FROM outbox_events`).Scan(&outbox))
		require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT count(*) FROM pending_audit_entries`).Scan(&audit))
		require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT record_version FROM tenants WHERE id=$1`, tenantID).Scan(&ver))
		return
	}
	o1, a1, v1 := snap()
	tctx := withSystemAndTenant(ctx, tenantID)
	_, err := svc.ListTenants(ctx, domain.OperatorTenantListFilter{}, nil, 10)
	require.NoError(t, err)
	_, err = svc.GetFeatureFlags(tctx, tenantID)
	require.NoError(t, err)
	_, err = svc.ListActiveMembers(tctx, tenantID, nil, 10)
	require.NoError(t, err)
	o2, a2, v2 := snap()
	assert.Equal(t, o1, o2, "no outbox event")
	assert.Equal(t, a1, a2, "no audit entry")
	assert.Equal(t, v1, v2, "tenant row untouched")
}
