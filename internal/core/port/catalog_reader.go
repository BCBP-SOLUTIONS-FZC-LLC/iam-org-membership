package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/google/uuid"
)

// DepartmentCatalogReader is the domain-typed, cache-aware read surface
// over the global department catalog now owned by catalog-admin-config
// (ADR-0007 Wave 1, migration-runbook Phase 2). Implemented by
// service.CatalogService, which wraps CatalogAdminClient + Cache with a
// primary/stale-if-error two-tier cache (LLD §8, CAT-D4). Consumers that
// only need department lookups (DepartmentService, DeptMembershipService)
// depend on this narrower interface rather than the combined
// CatalogAdminClient, so their test fakes only need two methods.
type DepartmentCatalogReader interface {
	Departments(ctx context.Context) ([]domain.Department, error)
	DepartmentByID(ctx context.Context, id uuid.UUID) (*domain.Department, error)
}

// PlanCatalogReader is the domain-typed, cache-aware read surface over the
// global plan catalog, same rationale as DepartmentCatalogReader.
type PlanCatalogReader interface {
	Plans(ctx context.Context) ([]domain.Plan, error)
	PlanByCode(ctx context.Context, code domain.TenantPlan) (*domain.Plan, error)
}

// RoleCatalogReader is the domain-typed, cache-aware read surface over the
// Catalog roles table (ADR-0009 Option C). Implemented by service.CatalogService.
// Cache key: om:roles:{tenant_id} (600 s primary, 24 h stale-if-error).
// Source: CAT-I3 GET /api/v1/internal/roles?tenant_id=<uuid>.
// Returns platform defaults (tenant_id IS NULL) plus any tenant custom roles.
type RoleCatalogReader interface {
	// Roles returns all roles visible to tenantID (platform defaults + tenant
	// custom). Used for ReconcileRoles validation, I-10 JIT secondary check,
	// and I-8 role-name resolution.
	Roles(ctx context.Context, tenantID uuid.UUID) ([]domain.CatalogRole, error)

	// RoleByID scans the om:roles cache for the given UUID.
	// Returns (nil, nil) when not found.
	RoleByID(ctx context.Context, tenantID, roleID uuid.UUID) (*domain.CatalogRole, error)

	// FindRoleByName scans the om:roles cache for the given name (case-sensitive).
	// Used by TM-8 owner guards to locate the tenant_owner role UUID without
	// hardcoding it. Returns (nil, nil) when not found.
	FindRoleByName(ctx context.Context, tenantID uuid.UUID, name string) (*domain.CatalogRole, error)
}
