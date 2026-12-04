package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
)

// OperatorTenantReader is the cross-tenant read behind O-8 (operator tenant
// list/search). It is a separate port from TenantRepository because it is
// meaningless against the RLS-scoped app pool (RLS would narrow it to at most
// the caller's own row): implementations MUST be bound to the BYPASSRLS
// sysPool, like ListSubscriptionLapses (I-16) and ResolveByIdentifier (PUB-1).
type OperatorTenantReader interface {
	// ListTenantsForOperator returns one keyset page of live tenants
	// (deleted_at IS NULL) matching the filter, ordered by (created_at, id).
	// limit is 1..100; the implementation fetches limit+1 to set NextCursor.
	ListTenantsForOperator(ctx context.Context, f domain.OperatorTenantListFilter, cursor *domain.OperatorTenantListCursor, limit int) (*domain.OperatorTenantListPage, error)
}
