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
	catalog port.RoleCatalogReader // ADR-0009: needed to look up tenant_owner UUID
	log     port.SlogStyleLogger
}

func NewTenantOwnerContactService(roles port.TenantRoleRepository, tenants port.TenantRepository) *TenantOwnerContactService {
	return &TenantOwnerContactService{roles: roles, tenants: tenants}
}

func (s *TenantOwnerContactService) WithCatalog(c port.RoleCatalogReader) *TenantOwnerContactService {
	s.catalog = c
	return s
}

// WithLogger injects the shared gincommon Zap logger (optional, no-op when nil).
func (s *TenantOwnerContactService) WithLogger(log port.Logger) *TenantOwnerContactService {
	s.log = port.NewSlogStyleLogger(log)
	return s
}

// OwnerUserIDs returns the user IDs of all active tenant_owner grants for
// tenantID. Returns ErrTenantNotFound if the tenant row does not exist.
func (s *TenantOwnerContactService) OwnerUserIDs(ctx context.Context, tenantID uuid.UUID) ([]uuid.UUID, error) {
	if _, err := s.tenants.FindByID(ctx, tenantID); err != nil {
		return nil, err
	}
	ownerRoleID := uuid.Nil
	if s.catalog != nil {
		if cr, err := s.catalog.FindRoleByName(ctx, tenantID, domain.RoleTenantOwner); err == nil && cr != nil {
			ownerRoleID = cr.ID
		}
	}
	if ownerRoleID == uuid.Nil {
		s.log.WarnContext(ctx, "tenant_owner_contact: tenant_owner role UUID unavailable — returning ErrCatalogUnavailable",
			"tenant_id", tenantID)
		return nil, domain.NewError(domain.ErrCatalogUnavailable,
			"cannot list owner contact: tenant_owner role UUID unavailable from Catalog (CAT-I3 unreachable)")
	}
	rows, err := s.roles.ListByRoleID(ctx, tenantID, ownerRoleID)
	if err != nil {
		return nil, err
	}
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.UserID
	}
	return out, nil
}
