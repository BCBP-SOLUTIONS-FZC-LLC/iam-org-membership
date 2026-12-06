package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/google/uuid"
)

// TenantRosterReader reads the full active-member roster of one tenant for
// C-IAM-5 (notification recipients). RLS-scoped: the path tenant is the
// app.tenant_id the caller binds.
type TenantRosterReader interface {
	// ListRoster returns every active, non-deleted member of the tenant
	// ordered by user_id, each with the elevated tenant roles and department
	// ids it holds. Suspended and left members are excluded.
	ListRoster(ctx context.Context, tenantID uuid.UUID) ([]domain.RosterMember, error)
}
