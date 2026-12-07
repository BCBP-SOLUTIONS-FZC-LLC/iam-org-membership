package service

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// TenantOwnerContactService is I-22: returns the user IDs of active
// tenant_owner role holders for a given tenant. Callers (Tender Service)
// resolve the email separately via User Profile — O&M stores no email for
// active members (§16 OQ-5).
type TenantOwnerContactService struct {
	roles   port.TenantRoleRepository
	tenants port.TenantRepository
}

func NewTenantOwnerContactService(roles port.TenantRoleRepository, tenants port.TenantRepository) *TenantOwnerContactService {
	return &TenantOwnerContactService{roles: roles, tenants: tenants}
}

// OwnerUserIDs returns the user IDs of all active tenant_owner grants for
// tenantID. Returns ErrTenantNotFound if the tenant row does not exist.
func (s *TenantOwnerContactService) OwnerUserIDs(ctx context.Context, tenantID uuid.UUID) ([]uuid.UUID, error) {
	if _, err := s.tenants.FindByID(ctx, tenantID); err != nil {
		return nil, err
	}
	rows, err := s.roles.ListByRole(ctx, tenantID, domain.RoleTenantOwner)
	if err != nil {
		return nil, err
	}
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.UserID
	}
	return out, nil
}
