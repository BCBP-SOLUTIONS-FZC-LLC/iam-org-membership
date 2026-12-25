//go:build integration

// Fresh reads against a real database (I-8 and I-17 with `Cache-Control:
// no-cache`, LLD rev 2.79): a change committed without any eviction is
// visible to the next fresh read while the cached read still answers the old
// value.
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

func TestFreshRead_SeesChangesTheCacheStillHides(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantID, ownerID := seedTenantWithOwner(t, ctx, fx, "fresh-read")
	tctx := withTenant(ctx, tenantID)

	cache := newMapCache()
	authz := service.NewAuthZService(pgadapter.NewAuthZRepository(fx.appPool), newFakeCatalogPlans(), newFakeCatalogDepartments(), cache)
	tenants := service.NewTenantService(pgadapter.NewTenantRepository(fx.appPool), cache, nil)

	// Fill both caches.
	before, err := authz.GetMembership(tctx, tenantID, ownerID)
	require.NoError(t, err)
	require.Len(t, before.Roles, 2, "member plus tenant_owner")
	tenantBefore, err := tenants.Get(tctx, tenantID)
	require.NoError(t, err)

	// Change status and roles behind the caches' back: no eviction runs.
	for _, stmt := range []string{
		`UPDATE tenants SET status = 'suspended', suspension_source = 'operator' WHERE id = $1`,
		`UPDATE tenant_memberships SET status = 'suspended' WHERE tenant_id = $1`,
		`UPDATE tenant_roles SET deleted_at = now() WHERE tenant_id = $1`,
	} {
		_, err = fx.rawPool.Exec(ctx, stmt, tenantID)
		require.NoError(t, err, stmt)
	}

	cached, err := authz.GetMembership(tctx, tenantID, ownerID)
	require.NoError(t, err)
	assert.Equal(t, before.Status, cached.Status, "the cached read is stale")
	cachedTenant, err := tenants.Get(tctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, tenantBefore.Status, cachedTenant.Status, "the cached read is stale")

	fresh, err := authz.GetMembershipFresh(tctx, tenantID, ownerID)
	require.NoError(t, err)
	assert.Equal(t, domain.MembershipSuspended, fresh.Status)
	assert.Equal(t, domain.StatusSuspended, fresh.SubscriptionStatus)
	assert.Len(t, fresh.Roles, 1, "the revoked role is gone")
	freshTenant, err := tenants.GetFresh(tctx, tenantID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusSuspended, freshTenant.Status)

	// A fresh read back-fills nothing, so cached readers behave as before.
	again, err := authz.GetMembership(tctx, tenantID, ownerID)
	require.NoError(t, err)
	assert.Equal(t, before.Status, again.Status)

	_, err = authz.GetMembershipFresh(tctx, tenantID, uuid.New())
	assert.ErrorIs(t, err, domain.ErrMemberNotFound)
}

// A fresh read is still bound by RLS and soft deletes: it never answers for
// another tenant's member, or for a membership that has been removed.
func TestFreshRead_OtherTenantAndRemovedMember(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantA, ownerA := seedTenantWithOwner(t, ctx, fx, "fresh-rls-a")
	tenantB, ownerB := seedTenantWithOwner(t, ctx, fx, "fresh-rls-b")
	authz := service.NewAuthZService(pgadapter.NewAuthZRepository(fx.appPool), newFakeCatalogPlans(), newFakeCatalogDepartments(), nil)

	_, err := authz.GetMembershipFresh(withTenant(ctx, tenantA), tenantA, ownerB)
	assert.ErrorIs(t, err, domain.ErrMemberNotFound, "B's owner is not a member of A")
	_, err = authz.GetMembershipFresh(withTenant(ctx, tenantA), tenantB, ownerB)
	assert.ErrorIs(t, err, domain.ErrMemberNotFound, "bound to A, B's rows are invisible")

	_, err = authz.GetMembershipFresh(withTenant(ctx, tenantA), tenantA, ownerA)
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenant_memberships SET deleted_at = now() WHERE tenant_id = $1`, tenantA)
	require.NoError(t, err)
	_, err = authz.GetMembershipFresh(withTenant(ctx, tenantA), tenantA, ownerA)
	assert.ErrorIs(t, err, domain.ErrMemberNotFound)
}
