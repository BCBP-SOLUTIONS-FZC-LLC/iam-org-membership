//go:build integration

// Catalog CAT-2 retirement (department is_active=false in the Catalog /
// Admin Config Service, read here through the catalog reader fake) must not
// cascade into Core: LLD TD-1 / TD-2 / TD-6 and "Lifecycle independence".
//   - a department already active for a tenant keeps its tenant_departments row
//     and every dept_memberships row, still readable;
//   - NEW activations are refused 422 department_retired (TD-1), including a
//     re-activation (P-25 is_active=true);
//   - NEW dept_memberships are refused 422 department_retired (TD-6), checked
//     before the tenant-side flag.
//
// Run against real Postgres (RLS, fk_dm_tenant_dept) with the repo's catalog
// fake; the real Catalog service is never called.
package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
)

// retire is what CAT-2 does in the catalog: flip is_active=false there only.
func (f *fakeCatalogDepartments) retire(id uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.rows[id]
	d.IsActive = false
	d.RecordVersion++
	f.rows[id] = d
}

func TestCatalogRetire_DoesNotCascade_ButBlocksNewUse(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantID, ownerID := seedTenantWithOwner(t, ctx, fx, "retire-1")
	tctx := withSystemAndTenant(ctx, tenantID)

	// Tenant already uses the department, with one member at reviewer.
	deptID := seedSystemDept(t, ctx, fx.CatalogDepts, "RETIRE_ME", "Retire Me")
	activateDept(t, ctx, fx.rawPool, tenantID, deptID)
	_, err := fx.DeptMembership.Assign(tctx, tenantID, ownerID, deptID, domain.DeptReviewer, ownerID)
	require.NoError(t, err)

	// A second department that is retired BEFORE the tenant ever activates it.
	neverActive := seedSystemDept(t, ctx, fx.CatalogDepts, "RETIRED_EARLY", "Retired Early")

	// Another active member waiting to be assigned.
	late := fx.seedMemberForRetire(t, ctx, tenantID)

	// CAT-2: retire both in the catalog.
	fx.CatalogDepts.retire(deptID)
	fx.CatalogDepts.retire(neverActive)

	// 1. No cascade: the tenant row is still active, untouched.
	var active bool
	var ver int64
	require.NoError(t, fx.rawPool.QueryRow(ctx,
		`SELECT is_active, record_version FROM tenant_departments WHERE tenant_id=$1 AND department_id=$2`, tenantID, deptID).Scan(&active, &ver))
	assert.True(t, active, "retirement must not deactivate the tenant's activation")

	// 2. Existing membership intact and readable (TD-2, lifecycle independence).
	dms, err := fx.DeptMembership.ListByDepartment(tctx, tenantID, deptID)
	require.NoError(t, err)
	require.Len(t, dms, 1)
	assert.Equal(t, ownerID, dms[0].UserID)
	assert.Equal(t, domain.DeptReviewer, dms[0].RoleLevel)
	var n int
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT count(*) FROM dept_memberships WHERE tenant_id=$1 AND department_id=$2 AND deleted_at IS NULL`, tenantID, deptID).Scan(&n))
	assert.Equal(t, 1, n)

	// TD-4: not listed as an active department for S2S readers (I-20), though
	// its tenant_departments row stays active.
	act, err := fx.Department.ListActiveForTenant(tctx, tenantID)
	require.NoError(t, err)
	for _, v := range act {
		assert.NotEqual(t, deptID, v.DepartmentID, "retired catalog entry is hidden from active listing (TD-4)")
	}

	// 3. New activation refused with the documented code (TD-1), no row created.
	_, _, err = fx.Department.Activate(tctx, tenantID, neverActive)
	assert.ErrorIs(t, err, domain.ErrDepartmentRetired)
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT count(*) FROM tenant_departments WHERE tenant_id=$1 AND department_id=$2`, tenantID, neverActive).Scan(&n))
	assert.Zero(t, n)

	// Re-activation of the existing row is refused too (TD-1 "or re-activation").
	_, err = fx.Department.SetActive(tctx, tenantID, deptID, true, ver)
	assert.ErrorIs(t, err, domain.ErrDepartmentRetired)

	// 4. New dept_memberships on the retired department are refused (TD-6),
	// even though the tenant row is active.
	_, err = fx.DeptMembership.Assign(tctx, tenantID, late, deptID, domain.DeptPreparator, ownerID)
	assert.ErrorIs(t, err, domain.ErrDepartmentRetired)
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT count(*) FROM dept_memberships WHERE tenant_id=$1 AND department_id=$2 AND deleted_at IS NULL`, tenantID, deptID).Scan(&n))
	assert.Equal(t, 1, n, "refused assignment wrote nothing")

	// The refused calls left the activation row exactly as it was.
	var ver2 int64
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT is_active, record_version FROM tenant_departments WHERE tenant_id=$1 AND department_id=$2`, tenantID, deptID).Scan(&active, &ver2))
	assert.True(t, active)
	assert.Equal(t, ver, ver2)
}

// seedMemberForRetire adds a plain active member to the tenant.
func (fx *testFixtures) seedMemberForRetire(t *testing.T, ctx context.Context, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	u := uuid.New()
	_, err := fx.rawPool.Exec(ctx, `INSERT INTO tenant_memberships (id, tenant_id, user_id, status) VALUES (gen_random_uuid(), $1, $2, 'active')`, tenantID, u)
	require.NoError(t, err)
	return u
}
