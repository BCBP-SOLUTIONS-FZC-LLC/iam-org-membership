//go:build integration

// C-IAM-5 roster read against real Postgres: active members only, elevated
// roles and department ids per member, soft-deleted role/department rows
// ignored, and the other tenant never leaks (RLS).
package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
)

func TestTenantRoster_ListRoster_ActiveMembersRolesAndDepartments(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()

	tenantID, ownerID := seedTenantWithOwner(t, ctx, fx, "roster-main")
	_, otherOwner := seedTenantWithOwner(t, ctx, fx, "roster-other")

	// Second elevated role on the owner, a revoked role, a department for the
	// owner, a plain member, a suspended member and a left member.
	_, err := fx.rawPool.Exec(ctx, `
		INSERT INTO tenant_roles (id, tenant_id, user_id, tenant_membership_id, role_id, granted_by)
		SELECT gen_random_uuid(), $1, $2, tm.id, $3, $2 FROM tenant_memberships tm WHERE tm.tenant_id=$1 AND tm.user_id=$2`, tenantID, ownerID, pgTenderRoleID)
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `
		INSERT INTO tenant_roles (id, tenant_id, user_id, tenant_membership_id, role_id, granted_by, deleted_at)
		SELECT gen_random_uuid(), $1, $2, tm.id, $3, $2, now() FROM tenant_memberships tm WHERE tm.tenant_id=$1 AND tm.user_id=$2`, tenantID, ownerID, pgAdminRoleID)
	require.NoError(t, err)
	deptID := seedDeptMember(t, ctx, fx, tenantID, ownerID, "approver")

	plain, susp, left := uuid.New(), uuid.New(), uuid.New()
	for u, st := range map[uuid.UUID]string{plain: "active", susp: "suspended", left: "left"} {
		_, err := fx.rawPool.Exec(ctx, `INSERT INTO tenant_memberships (id, tenant_id, user_id, status) VALUES (gen_random_uuid(), $1, $2, $3)`, tenantID, u, st)
		require.NoError(t, err)
	}
	deptPlain := seedDeptMember(t, ctx, fx, tenantID, plain, "preparator")
	// A soft-deleted department membership must not count.
	_, err = fx.rawPool.Exec(ctx, `UPDATE dept_memberships SET deleted_at = now() WHERE tenant_id=$1 AND user_id=$2`, tenantID, plain)
	require.NoError(t, err)

	tctx := withSystemAndTenant(ctx, tenantID)
	roster, err := fx.Memberships.(interface {
		ListRoster(context.Context, uuid.UUID) ([]domain.RosterMember, error)
	}).ListRoster(tctx, tenantID)
	require.NoError(t, err)

	byUser := map[uuid.UUID]domain.RosterMember{}
	for _, m := range roster {
		byUser[m.UserID] = m
	}
	require.Len(t, byUser, 2, "owner and plain member only")
	// ADR-0009: RosterMember.Roles is []uuid.UUID (Catalog role UUIDs); compare UUIDs, not names.
	assert.ElementsMatch(t, []uuid.UUID{pgOwnerRoleID, pgTenderRoleID}, byUser[ownerID].Roles)
	assert.Equal(t, []uuid.UUID{deptID}, byUser[ownerID].DepartmentIDs)
	assert.Empty(t, byUser[plain].Roles)
	assert.Empty(t, byUser[plain].DepartmentIDs)
	assert.NotContains(t, byUser, susp)
	assert.NotContains(t, byUser, left)
	assert.NotContains(t, byUser, otherOwner)
	_ = deptPlain

	// Ordered by user_id.
	for i := 1; i < len(roster); i++ {
		assert.Less(t, roster[i-1].UserID.String(), roster[i].UserID.String())
	}

	// End to end through the service (no cache): filters and 404.
	svc := service.NewTenantRosterService(fx.Memberships.(interface {
		ListRoster(context.Context, uuid.UUID) ([]domain.RosterMember, error)
	}), fx.Tenants, nil)
	// ADR-0009: filter by pgOwnerRoleID (uuid.Nil is not a valid role UUID;
	// ownership is now a Catalog role ID, not a string code).
	page, err := svc.ListMembers(tctx, tenantID, domain.TenantMemberFilter{RoleID: &pgOwnerRoleID}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ownerID}, page.UserIDs)
	page, err = svc.ListMembers(tctx, tenantID, domain.TenantMemberFilter{DepartmentID: &deptID}, nil, 50)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ownerID}, page.UserIDs)

	// RLS: the bound tenant is not the path tenant, so the tenant row is
	// invisible and the answer is 404, not a leak.
	_, err = svc.ListMembers(withSystemAndTenant(ctx, tenantID), uuid.New(), domain.TenantMemberFilter{}, nil, 50)
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)
}
