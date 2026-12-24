// unit_catalog_test_helpers_test.go — package-level RoleCatalogReader fake
// used by any unit test that builds a MembershipService or OperatorService
// and exercises a code path that calls ownerRoleID / lastOwnerGuard.
// Without a catalog, ownerRoleID returns uuid.Nil and lastOwnerGuard now
// returns ErrCatalogUnavailable instead of proceeding to CountActiveOwners.
package unit_test

import (
	"context"
	"errors"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// testOwnerRoleID is the stable UUID returned by unitOwnerCatalog for the
// "tenant_owner" role. Tests that build a currentSet for ReconcileRoles must
// use this UUID as the RoleID of any tenant_owner TenantRole so the
// UUID-keyed currentSet map matches what the catalog returns.
var testOwnerRoleID = uuid.MustParse("aabb0001-0000-0000-0000-000000000001")

// unitOwnerCatalog is a minimal port.RoleCatalogReader that:
//   - Returns an error from Roles() so the ReconcileRoles catalog-validation
//     step is skipped (fail-open) — this prevents random test UUIDs in the
//     desired set from being rejected as "invalid_role".
//   - Implements FindRoleByName to return testOwnerRoleID for "tenant_owner"
//     so ownerRoleID() resolves correctly and lastOwnerGuard proceeds to
//     CountActiveOwners instead of returning ErrCatalogUnavailable.
type unitOwnerCatalog struct{}

// Roles returns an error so ReconcileRoles skips catalog-based role
// validation (roleCatalogOK=false). The guard path only needs FindRoleByName.
func (*unitOwnerCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	return nil, errors.New("unit test: catalog roles not available")
}

func (*unitOwnerCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	if roleID == testOwnerRoleID {
		r := domain.CatalogRole{ID: testOwnerRoleID, Name: domain.RoleTenantOwner, IsActive: true, IsAssignable: true}
		return &r, nil
	}
	return nil, nil
}

func (*unitOwnerCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, name string) (*domain.CatalogRole, error) {
	if name == domain.RoleTenantOwner {
		r := domain.CatalogRole{ID: testOwnerRoleID, Name: domain.RoleTenantOwner, IsActive: true, IsAssignable: true}
		return &r, nil
	}
	return nil, nil
}

var _ port.RoleCatalogReader = (*unitOwnerCatalog)(nil)
