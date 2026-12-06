package service

import (
	"bytes"
	"context"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// TenantRosterTTL is the C-IAM-5 roster cache lifetime (hand-off §3: 60 s).
// Every membership, tenant-role and dept-membership write also evicts it
// (cacheKeyRoster), so the TTL is only the self-healing backstop (CACHE-3).
const TenantRosterTTL = 60 * time.Second

// TenantRosterService is C-IAM-5: the internal member list the Notification
// router uses to find role holders and department members. It returns user
// ids only (contact data lives in User Profile).
//
// The cached unit is the tenant's whole active roster (om:roster:{tenant}),
// not a page: filters and the keyset cursor are applied to it in memory, so
// one DEL invalidates every filter/page combination and no SCAN is needed.
// The roster is bounded by the tenant's seats. Cache is advisory (CACHE-2).
type TenantRosterService struct {
	roster  port.TenantRosterReader
	tenants port.TenantRepository
	cache   port.Cache
}

func NewTenantRosterService(roster port.TenantRosterReader, tenants port.TenantRepository, cache port.Cache) *TenantRosterService {
	return &TenantRosterService{roster: roster, tenants: tenants, cache: cache}
}

// ListMembers returns one page of active member user ids. The filter is
// validated first: tenant_role and department_id are mutually exclusive
// (400 conflicting_member_filters) and tenant_role must be elevated
// (400 invalid_tenant_role). 404 tenant_not_found for an unknown or
// offboarded tenant; that answer is never cached.
func (s *TenantRosterService) ListMembers(ctx context.Context, tenantID uuid.UUID, f domain.TenantMemberFilter, cursor *domain.TenantMemberCursor, limit int) (*domain.TenantMemberPage, error) {
	if f.TenantRole != "" && f.DepartmentID != nil {
		return nil, operatorValidation("conflicting_member_filters", "tenant_role and department_id are mutually exclusive")
	}
	if f.TenantRole != "" && !f.TenantRole.IsElevated() {
		return nil, operatorValidation("invalid_tenant_role", "tenant_role must be one of tenant_owner, tenant_admin, tender_admin")
	}
	if f.DepartmentID != nil && *f.DepartmentID == uuid.Nil {
		return nil, operatorValidation("invalid_uuid", "department_id is not a valid UUID")
	}
	members, err := s.loadRoster(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return pageRoster(members, f, cursor, limit), nil
}

func (s *TenantRosterService) loadRoster(ctx context.Context, tenantID uuid.UUID) ([]domain.RosterMember, error) {
	key := cacheKeyRoster(tenantID)
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, key); err == nil && raw != nil {
			var cached []domain.RosterMember
			if jsonUnmarshal(raw, &cached) == nil {
				return cached, nil
			}
		}
	}
	if _, err := s.tenants.FindByID(ctx, tenantID); err != nil {
		return nil, err
	}
	members, err := s.roster.ListRoster(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if raw, merr := jsonMarshal(members); merr == nil {
			_ = s.cache.Set(ctx, key, raw, TenantRosterTTL)
		}
	}
	return members, nil
}

// pageRoster filters the user_id-ordered roster and cuts one keyset page.
func pageRoster(members []domain.RosterMember, f domain.TenantMemberFilter, cursor *domain.TenantMemberCursor, limit int) *domain.TenantMemberPage {
	out := &domain.TenantMemberPage{UserIDs: []uuid.UUID{}}
	for _, m := range members {
		if cursor != nil && bytes.Compare(m.UserID[:], cursor.UserID[:]) <= 0 {
			continue
		}
		if !rosterMatches(m, f) {
			continue
		}
		if len(out.UserIDs) == limit {
			out.NextCursor = &domain.TenantMemberCursor{UserID: out.UserIDs[limit-1]}
			break
		}
		out.UserIDs = append(out.UserIDs, m.UserID)
	}
	return out
}

func rosterMatches(m domain.RosterMember, f domain.TenantMemberFilter) bool {
	switch {
	case f.TenantRole != "":
		for _, r := range m.Roles {
			if r == f.TenantRole {
				return true
			}
		}
		return false
	case f.DepartmentID != nil:
		for _, d := range m.DepartmentIDs {
			if d == *f.DepartmentID {
				return true
			}
		}
		return false
	}
	return true
}
