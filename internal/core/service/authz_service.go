package service

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// AuthZService owns I-8 (the hot path — every authenticated request goes
// through it). Returns the full membership projection AuthZ Enrichment
// uses to inject headers. See LLD §5.4 / §8.3 / §21.
//
// Depends only on port.AuthZRepository, never on *pgcommon.Pool directly
// (Clean Architecture). The four-table join lives in the postgres adapter;
// this service adds: TR-7 derived "member" role, department-code enrichment
// (port.DepartmentCatalogReader), PLAN-6 effective-feature-flags merge
// (port.PlanCatalogReader), and ADR-0009 role-name resolution
// (port.RoleCatalogReader).
type AuthZService struct {
	repo  port.AuthZRepository
	plans port.PlanCatalogReader
	depts port.DepartmentCatalogReader
	roles port.RoleCatalogReader
	cache port.Cache
	log   port.SlogStyleLogger // optional — see WithLogger

	// Uncached catalog readers for GetMembershipFresh — see WithFreshCatalog.
	freshPlans port.PlanCatalogReader
	freshDepts port.DepartmentCatalogReader
	freshRoles port.RoleCatalogReader
}

func NewAuthZService(repo port.AuthZRepository, plans port.PlanCatalogReader, depts port.DepartmentCatalogReader, cache port.Cache) *AuthZService {
	return &AuthZService{repo: repo, plans: plans, depts: depts, cache: cache}
}

// WithLogger injects the shared gincommon Zap logger so catalog-outage
// warnings on the I-8 hot path flow through the same sink (optional, no-op when nil).
func (s *AuthZService) WithLogger(log port.Logger) *AuthZService {
	s.log = port.NewSlogStyleLogger(log)
	return s
}

// WithRoles injects the RoleCatalogReader so I-8 can resolve role names and
// display names from om:roles cache (ADR-0009). Optional — when nil, roles are
// returned with empty display names (safe degradation on cold Catalog).
func (s *AuthZService) WithRoles(roles port.RoleCatalogReader) *AuthZService {
	s.roles = roles
	return s
}

// WithFreshCatalog injects catalog readers that use no cache, for
// GetMembershipFresh (CatalogService.Uncached). Without them a fresh read
// omits the catalog-derived fields rather than take them from a cache.
func (s *AuthZService) WithFreshCatalog(plans port.PlanCatalogReader, depts port.DepartmentCatalogReader, roles port.RoleCatalogReader) *AuthZService {
	s.freshPlans, s.freshDepts, s.freshRoles = plans, depts, roles
	return s
}

// freshCatalogBudget bounds the live Catalog calls of one fresh read, so a
// slow Catalog degrades role names, department codes and plan defaults instead
// of spending the caller's deadline.
const freshCatalogBudget = 500 * time.Millisecond

// GetMembershipFresh is I-8 for `Cache-Control: no-cache` (LLD rev 2.79): it
// reads the database and no cache — not om:memberships, and not the catalog
// caches behind role names, department codes and plan defaults. It writes no
// cache either, so cached readers behave as before.
func (s *AuthZService) GetMembershipFresh(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipProjection, error) {
	fresh := *s
	fresh.plans, fresh.depts, fresh.roles, fresh.cache = s.freshPlans, s.freshDepts, s.freshRoles, nil
	proj, err := fresh.readFromDB(ctx, freshCatalogBudget, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if proj == nil {
		return fresh.automationPrincipal(ctx, tenantID, userID)
	}
	return proj, nil
}

// MembershipProjection is the I-8 response envelope (ADR-0009: Roles changed
// from []TenantRoleCode to []TenantRoleView with role_id + role_name).
//
// `subscription_status` is the authoritative name (LLD §16 A53, billing vocabulary).
// `read_only` is DERIVED at read time from subscription_status (§16 A53 CACHE-9).
type MembershipProjection struct {
	UserID               uuid.UUID                 `json:"user_id"`
	TenantID             uuid.UUID                 `json:"tenant_id"`
	Status               domain.MembershipStatus   `json:"status"`
	Plan                 domain.TenantPlan         `json:"plan"`
	SubscriptionStatus   domain.SubscriptionStatus `json:"subscription_status"`
	ReadOnly             bool                      `json:"read_only"`
	Locale               string                    `json:"default_locale"`
	MFAFreshnessSeconds  int                       `json:"mfa_freshness_seconds"`
	LocalAccountsEnabled bool                      `json:"local_accounts_enabled"`
	ResidencyMode        domain.ResidencyMode      `json:"residency_mode"` // CD-37
	Roles                []domain.TenantRoleView   `json:"roles"`
	// RoleNames provides the flat []string of role names that AuthZ Enrichment
	// previously read from "roles" (before ADR-0009 changed the shape).
	// Populated from Roles[].RoleName for backward compatibility until AuthZ
	// Enrichment is updated to read the new TenantRoleView shape (IAPI-5).
	RoleNames   []string                    `json:"role_names,omitempty"`
	Departments []domain.DeptMembershipView `json:"departments"`
	// FeatureFlags is the effective set (planDefaults(plan) ⊕ tenants.feature_flags,
	// PLAN-6), projected as the sorted list of enabled flag names.
	FeatureFlags []string `json:"feature_flags"`
	// IsAutomationPrincipal is true when the caller is the tenant's platform-automation
	// service account (AUTH-9, Option A §6.2.3.10).
	IsAutomationPrincipal bool `json:"is_automation_principal,omitempty"`
}

// readOnlyForStatus returns true for subscription states that must render
// the tenant as read-only in the UI. LLD §16 A53 (line 2394+2418):
// `read_only = true iff subscription_status='cancelled'`. Suspended and
// offboarded tenants are blocked at earlier gates (Keycloak returns 403
// on login; the tenant row is soft-deleted respectively), so they never
// reach this projection with a live user session — narrowing the check
// to match the spec literally.
func readOnlyForStatus(status domain.SubscriptionStatus) bool {
	return status == domain.StatusCancelled
}

// GetMembership implements I-8. Cache-through with 300 s ± 30 s jitter
// (CACHE-4). Miss/timeout/outage falls through to Postgres (CACHE-9 /
// I8-2). 404 when the caller has no membership (active or suspended) in the tenant.
//
// A cached entry is also a miss when its plan generation no longer matches
// om:plans:gen:{plan} (CACHE-11, LLD §6.3): a PlanCatalogChanged for that
// plan has landed since the entry was built, so its feature_flags may carry
// the old planDefaults.
//
// AUTH-9 / AE-56 automation principal contract (Option A §6.2.3.10):
// When userID matches tenants.automation_principal_id the response is:
//
//	is_automation_principal: true
//	roles:          [] (empty — service accounts hold no tenant roles)
//	departments:    [] (empty — service accounts hold no dept memberships)
//	feature_flags:  [] (empty — plan entitlements do not apply)
//	subscription_status: "" (empty — not derived from tenant row)
//	read_only:      false
//
// Callers (authz-enrichment) MUST:
//  1. Detect is_automation_principal=true and bypass the status=="active" guard.
//  2. Bypass the I-14 MFA freshness check entirely — automation principals
//     have no interactive session and no auth_time.
//  3. Synthesise x-tenant-roles as empty or a fixed "automation_service"
//     sentinel — no roles are returned from this endpoint.
//
// Cache eviction: the automation principal entry is cached under the standard
// om:memberships:{tenant}:{user} key (same TTL). It is NOT evicted by membership
// events (the principal has no membership row). Eviction happens on TTL expiry
// or when tenants.automation_principal_id is updated via I-23 — authz-enrichment
// should not subscribe to any new event types for this path (AE-56).
func (s *AuthZService) GetMembership(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipProjection, error) {
	cached, gens := s.getCached(ctx, tenantID, userID)
	if cached != nil {
		return cached, nil
	}
	proj, err := s.readFromDB(ctx, 0, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if proj == nil {
		return s.automationPrincipal(ctx, tenantID, userID)
	}
	s.setCached(ctx, proj, gens)
	return proj, nil
}

// automationPrincipal answers for a user with no membership row: the tenant's
// automation principal (Option A, §6.2.3.10; AUTH-9: it has no row by
// design), else 404. A failed lookup is returned as it is: only a completed
// read may answer "not a member".
func (s *AuthZService) automationPrincipal(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipProjection, error) {
	isAuto, autoErr := s.repo.IsAutomationPrincipal(ctx, tenantID, userID)
	if autoErr != nil {
		return nil, autoErr
	}
	if isAuto {
		return &MembershipProjection{
			UserID:                userID,
			TenantID:              tenantID,
			IsAutomationPrincipal: true,
			Roles:                 []domain.TenantRoleView{},
			Departments:           []domain.DeptMembershipView{},
			FeatureFlags:          []string{},
		}, nil
	}
	return nil, domain.NewError(domain.ErrMemberNotFound, "no active membership in this tenant")
}

// readFromDB composes the I-8 projection over port.AuthZRepository's raw
// join result. Arrays are COALESCE'd to [] so the response body never
// carries JSON null in the collection positions (I8-4). A positive catalogBudget
// bounds the catalog lookups together, counted from when the row has been read,
// so a slow database does not spend it.
func (s *AuthZService) readFromDB(ctx context.Context, catalogBudget time.Duration, tenantID, userID uuid.UUID) (*MembershipProjection, error) {
	row, err := s.repo.FindMembershipProjection(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil // 404 → caller (GetMembership) sees ErrMemberNotFound
	}

	catalogCtx := ctx
	if catalogBudget > 0 {
		var cancel context.CancelFunc
		catalogCtx, cancel = context.WithTimeout(ctx, catalogBudget)
		defer cancel()
	}

	// TR-7: "member" is derived at read time (never persisted in tenant_roles).
	// ADR-0009: resolve role UUIDs → TenantRoleView objects from om:roles cache.
	// The "member" platform default is injected first (LLD §6.2). On Catalog
	// outage the view carries empty display names — still correct for AuthZ.
	roleMap := map[uuid.UUID]domain.CatalogRole{}
	if s.roles != nil {
		if catalogRoles, rErr := s.roles.Roles(catalogCtx, tenantID); rErr == nil {
			for _, cr := range catalogRoles {
				roleMap[cr.ID] = cr
			}
		} else {
			// Catalog outage on the I-8 hot path: roles will have empty names.
			// AuthZ Enrichment still gets role UUIDs; name resolution degrades.
			// Record via platform-gincommon metrics; the stale path was already
			// attempted by CatalogService.Roles before returning the error.
			metrics.IncDependencyError("catalog", "roles", metrics.DependencyReasonFallbackServed)
			s.log.WarnContext(ctx, "authz: Catalog unavailable for role name resolution — I-8 roles will have empty names",
				"tenant_id", tenantID, "error", rErr.Error())
		}
	}
	// Build TenantRoleView slice, member first (TR-7).
	roles := make([]domain.TenantRoleView, 0, len(row.RoleIDs)+1)
	var memberView domain.TenantRoleView
	memberView.RoleName = domain.RoleMember
	for id, cr := range roleMap {
		if cr.Name == domain.RoleMember {
			memberView = domain.TenantRoleView{
				RoleID: id, RoleName: cr.Name,
				RoleDisplayName: cr.DisplayName, RequiresMFA: cr.RequiresMFA,
			}
			break
		}
	}
	roles = append(roles, memberView)
	for _, roleID := range row.RoleIDs {
		view := domain.TenantRoleView{RoleID: roleID}
		if cr, ok := roleMap[roleID]; ok {
			view.RoleName = cr.Name
			view.RoleDisplayName = cr.DisplayName
			view.RequiresMFA = cr.RequiresMFA
		}
		roles = append(roles, view)
	}

	// Department code lookup (LLD §5.4 I-8 response shape) — a single
	// om:departments cache read (CatalogService.Departments, 600s TTL),
	// not a per-department cross-service call; degrades to an empty
	// code (never fails I-8) on a cold-cache/Catalog-down intersection,
	// same posture as the feature-flags plan lookup below.
	deptCodes := map[uuid.UUID]string{}
	if s.depts != nil {
		if all, dErr := s.depts.Departments(catalogCtx); dErr == nil {
			for _, d := range all {
				deptCodes[d.ID] = d.Code
			}
		}
	}
	depts := make([]domain.DeptMembershipView, len(row.Departments))
	for i, d := range row.Departments {
		d.Code = deptCodes[d.DepartmentID]
		depts[i] = d
	}

	// Effective feature flags = planDefaults(plan) ⊕ tenants.feature_flags (PLAN-6).
	// Errors from PlanByCode are deliberately swallowed (err == nil
	// gate below), unchanged from this method's pre-cutover behavior:
	// a catalog-admin-config outage degrades I-8 to "no plan
	// baseline" rather than failing the request — this service has
	// no caller relationship with the catalog service (LLD §3), and
	// must not newly acquire one via an unswallowed error here.
	effective := map[string]any{}
	if s.plans != nil {
		plan, planErr := s.plans.PlanByCode(catalogCtx, row.TenantPlan)
		if planErr == nil && plan != nil {
			for k, v := range plan.FeatureSet {
				effective[k] = v
			}
		}
	}
	for k, v := range row.TenantFeatureFlags {
		effective[k] = v
	}

	// Project the effective map down to the sorted list of enabled flag
	// names (LLD §5.4 I-8 shape). A bool value must be true to count;
	// any other non-nil value is treated as "set" (this codebase's
	// feature_flags values are boolean in practice, but the domain type
	// is map[string]any, so this doesn't assume that).
	enabledFlags := make([]string, 0, len(effective))
	for k, v := range effective {
		switch b, ok := v.(bool); {
		case ok && b:
			enabledFlags = append(enabledFlags, k)
		case !ok && v != nil:
			enabledFlags = append(enabledFlags, k)
		}
	}
	sort.Strings(enabledFlags)

	// Populate RoleNames from Roles for backward-compatible consumers
	// (e.g. AuthZ Enrichment prior to ADR-0009 cutover — IAPI-5).
	roleNames := make([]string, len(roles))
	for i, rv := range roles {
		roleNames[i] = rv.RoleName
	}

	return &MembershipProjection{
		UserID:               userID,
		TenantID:             tenantID,
		Status:               row.MembershipStatus,
		Plan:                 row.TenantPlan,
		SubscriptionStatus:   row.SubscriptionStatus,
		ReadOnly:             readOnlyForStatus(row.SubscriptionStatus),
		Locale:               row.Locale,
		MFAFreshnessSeconds:  row.MFAFreshnessSeconds,
		LocalAccountsEnabled: row.LocalAccountsEnabled,
		ResidencyMode:        row.ResidencyMode,
		Roles:                roles,
		RoleNames:            roleNames,
		Departments:          depts,
		FeatureFlags:         enabledFlags,
	}, nil
}

// ── cache with jitter ─────────────────────────────────────────────────

const (
	membershipCacheBaseTTL = 300 * time.Second
	membershipCacheJitter  = 30 * time.Second
)

// cachedMembership is the om:memberships value: the I-8 projection plus the
// plan generation it was built under. Kept out of MembershipProjection so the
// I-8 response never carries it.
type cachedMembership struct {
	MembershipProjection
	PlanGen string `json:"plan_gen,omitempty"`
}

// getCached reads om:memberships:{tenant}:{user} and every
// om:plans:gen:{plan} key in one MGET, so the generation check costs no extra
// round trip on the hot path. It returns the hit (nil on a miss, a decode
// failure or a stale generation) and the generations it read. gens is nil
// when the cache could not be read at all; setCached then skips the
// back-fill.
//
// The generations are read before readFromDB resolves planDefaults. The
// catalog consumer clears om:plans before it bumps the generation, so a
// back-fill stamped with the generation it read either saw the cleared
// om:plans or carries an older generation and is discarded on its next read.
func (s *AuthZService) getCached(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipProjection, map[domain.TenantPlan]string) {
	if s.cache == nil {
		return nil, nil
	}
	plans := domain.KnownPlans()
	keys := make([]string, 0, 1+len(plans))
	keys = append(keys, cacheKeyMemberships(tenantID, userID))
	for _, p := range plans {
		keys = append(keys, port.PlanGenerationKey(p))
	}
	vals, err := s.cache.MGet(ctx, keys)
	if err != nil {
		return nil, nil
	}
	gens := make(map[domain.TenantPlan]string, len(plans))
	for i, p := range plans {
		if 1+i < len(vals) && vals[1+i] != nil {
			gens[p] = string(vals[1+i])
		}
	}
	if len(vals) == 0 || vals[0] == nil {
		return nil, gens
	}
	var entry cachedMembership
	if err := json.Unmarshal(vals[0], &entry); err != nil {
		return nil, gens
	}
	if entry.PlanGen != gens[entry.Plan] {
		return nil, gens // built before the plan's last PlanCatalogChanged
	}
	return &entry.MembershipProjection, gens
}

func (s *AuthZService) setCached(ctx context.Context, proj *MembershipProjection, gens map[domain.TenantPlan]string) {
	if s.cache == nil || proj == nil || gens == nil {
		return
	}
	raw, err := json.Marshal(cachedMembership{MembershipProjection: *proj, PlanGen: gens[proj.Plan]})
	if err != nil {
		return
	}
	// CACHE-4 jitter: +/- 10% around base to prevent stampede.
	//nolint:gosec // pseudo-random jitter — not security-sensitive
	jitter := time.Duration(rand.Int64N(int64(membershipCacheJitter*2))) - membershipCacheJitter
	ttl := membershipCacheBaseTTL + jitter
	_ = s.cache.Set(ctx, cacheKeyMemberships(proj.TenantID, proj.UserID), raw, ttl)
}

func cacheKeyMemberships(tenantID, userID uuid.UUID) string {
	return "om:memberships:" + tenantID.String() + ":" + userID.String()
}
