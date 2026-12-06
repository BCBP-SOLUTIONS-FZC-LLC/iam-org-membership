package service

import (
	"context"
	"regexp"
	"strings"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// OperatorQueryService owns the operator console's read routes: O-8 (tenant
// list/search), O-9 (read one tenant's feature-flag overrides) and O-10
// (list a tenant's active members). Reads only: it never writes, emits or
// audits (a read is not an audited change). Every method assumes the
// handler-layer AUTH-6 gate (platform_operator).
//
// O-8 is cross-tenant and reads through a BYPASSRLS reader (sysPool). O-9
// and O-10 are scoped to one tenant and run on the RLS-scoped app pool with
// the PATH tenant bound as app.tenant_id by the handler, exactly like O-4
// and O-7 — so a bug here can never read a second tenant's rows.
type OperatorQueryService struct {
	// tenantReader MUST be bound to the BYPASSRLS sysPool (see
	// port.OperatorTenantReader).
	tenantReader port.OperatorTenantReader
	tenants      port.TenantRepository
	memberships  port.MembershipRepository
	roles        port.TenantRoleRepository
}

func NewOperatorQueryService(
	tenantReader port.OperatorTenantReader, tenants port.TenantRepository,
	memberships port.MembershipRepository, roles port.TenantRoleRepository,
) *OperatorQueryService {
	return &OperatorQueryService{tenantReader: tenantReader, tenants: tenants, memberships: memberships, roles: roles}
}

const (
	// operatorQueryMaxLen bounds the O-8 search text.
	operatorQueryMaxLen = 100
	// operatorMemberFillPages bounds how many repository pages O-10 reads to
	// fill one page of active members (suspended members are skipped).
	operatorMemberFillPages = 10
)

var operatorPlanPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func operatorValidation(code, msg string) error {
	return domain.NewError(domain.ErrValidation, msg).WithDetails(map[string]any{"code": code})
}

// ListTenants is O-8. The filter is validated here (400 invalid_status_filter |
// invalid_plan_filter | invalid_query); an unknown plan or status that is well
// formed simply matches nothing.
func (s *OperatorQueryService) ListTenants(ctx context.Context, f domain.OperatorTenantListFilter, cursor *domain.OperatorTenantListCursor, limit int) (*domain.OperatorTenantListPage, error) {
	switch f.Status {
	case "", domain.StatusTrial, domain.StatusActive, domain.StatusPastDue, domain.StatusCancelled,
		domain.StatusSuspended, domain.StatusTrialExpired, domain.StatusOffboarded:
	default:
		return nil, operatorValidation("invalid_status_filter", "invalid status")
	}
	if f.Plan != "" && !operatorPlanPattern.MatchString(string(f.Plan)) {
		return nil, operatorValidation("invalid_plan_filter", "invalid plan")
	}
	f.Query = strings.TrimSpace(f.Query)
	if len(f.Query) > operatorQueryMaxLen {
		return nil, operatorValidation("invalid_query", "q is too long")
	}
	return s.tenantReader.ListTenantsForOperator(ctx, f, cursor, limit)
}

// GetFeatureFlags is O-9: the tenant row (feature_flags, record_version for
// O-4's optimistic lock, updated_at). 404 tenant_not_found for an unknown or
// offboarded tenant.
func (s *OperatorQueryService) GetFeatureFlags(ctx context.Context, tenantID uuid.UUID) (*domain.Tenant, error) {
	return s.tenants.FindByID(ctx, tenantID)
}

// ListActiveMembers is O-10: one keyset page of the tenant's ACTIVE members
// with their tenant roles (TR-7: "member" is derived and always present).
// Suspended members are skipped; the page is filled across repository pages
// (bounded) so a short page never hides a later one. NextCursor is the last
// returned member, so the next call resumes right after it.
func (s *OperatorQueryService) ListActiveMembers(ctx context.Context, tenantID uuid.UUID, cursor *domain.MembershipListCursor, limit int) (*domain.OperatorMemberListPage, error) {
	if _, err := s.tenants.FindByID(ctx, tenantID); err != nil {
		return nil, err
	}
	var active []domain.TenantMembership
	cur := cursor
	for pages := 0; pages < operatorMemberFillPages && len(active) <= limit; pages++ {
		page, err := s.memberships.List(ctx, tenantID, cur, limit)
		if err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			if it.Membership.Status == domain.MembershipActive {
				active = append(active, it.Membership)
			}
		}
		cur = page.NextCursor
		if cur == nil {
			break
		}
	}
	out := &domain.OperatorMemberListPage{}
	if len(active) > limit {
		active = active[:limit]
		last := active[limit-1]
		out.NextCursor = &domain.MembershipListCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	} else if cur != nil {
		// Page budget spent before the end: resume after the last row read.
		if n := len(active); n > 0 {
			last := active[n-1]
			out.NextCursor = &domain.MembershipListCursor{CreatedAt: last.CreatedAt, ID: last.ID}
		} else {
			out.NextCursor = cur
		}
	}
	out.Items = make([]domain.OperatorMemberListItem, len(active))
	if len(active) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(active))
	for i, m := range active {
		ids[i] = m.UserID
	}
	granted, err := s.roles.ListByUsers(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	byUser := make(map[uuid.UUID][]domain.TenantRoleCode, len(ids))
	for _, tr := range granted {
		byUser[tr.UserID] = append(byUser[tr.UserID], tr.RoleCode)
	}
	for i, m := range active {
		out.Items[i] = domain.OperatorMemberListItem{
			UserID: m.UserID,
			Roles:  append([]domain.TenantRoleCode{domain.RoleMember}, byUser[m.UserID]...),
		}
	}
	return out, nil
}
