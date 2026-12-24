package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
)

// jsonMarshal / jsonUnmarshal are thin aliases used by SeatUsage cache
// read/write so callers stay readable without repeating json.Marshal/Unmarshal.
var jsonMarshal = json.Marshal
var jsonUnmarshal = json.Unmarshal

// MembershipService owns P-4/P-5/P-7/P-8/P-26/P-27/P-28/P-34. P-6 (invite) lives
// in InvitationService; P-11 (dept remove) in DeptMembershipService.
// RemoveUser is the shared cascade for P-8 (actor) and I-5 (system) per
// WFI-1.
type MembershipService struct {
	memberships     port.MembershipRepository
	roles           port.TenantRoleRepository
	deptMemberships port.DeptMembershipRepository
	tenants         port.TenantRepository
	invitations     port.InvitationRepository
	cache           port.Cache
	rp              port.RealmProvisionerClient
	tokenService    port.TokenServiceClient // AUTH-9 defense-in-depth — optional, see WithTokenServiceClient
	workflow        port.WorkflowClient
	txRunner        port.TxRunner
	logger          port.SlogStyleLogger
	catalog         port.RoleCatalogReader
}

// NewMembershipService builds a MembershipService. logger may be nil —
// logs are then a no-op (never slog.Default()). Production wiring
// (cmd/server/main.go) passes the gincommon Zap logger from logger.NewLogger.
func NewMembershipService(
	memberships port.MembershipRepository,
	roles port.TenantRoleRepository,
	deptMemberships port.DeptMembershipRepository,
	tenants port.TenantRepository,
	invitations port.InvitationRepository,
	cache port.Cache,
	rp port.RealmProvisionerClient,
	workflow port.WorkflowClient,
	txRunner port.TxRunner,
	logger port.Logger,
) *MembershipService {
	return &MembershipService{
		memberships: memberships, roles: roles, deptMemberships: deptMemberships,
		tenants: tenants, invitations: invitations,
		cache: cache, rp: rp, workflow: workflow, txRunner: txRunner,
		logger: port.NewSlogStyleLogger(logger),
	}
}

// WithTokenServiceClient injects the AUTH-9 defense-in-depth check. Optional
// — nil (the zero value) means the check is skipped entirely (isServiceAccountOrDegrade
// treats a nil client the same as a failed call: allow the operation), which
// is safe because the primary guarantee is structural (composite FK bar).
func (s *MembershipService) WithTokenServiceClient(c port.TokenServiceClient) *MembershipService {
	s.tokenService = c
	return s
}

// WithCatalog injects the RoleCatalogReader used for ADR-0009 role validation
// and owner-role UUID lookup. Optional — nil means role catalog validation is
// skipped (catalog unavailable degrades to allow, same as AUTH-9 pattern).
func (s *MembershipService) WithCatalog(c port.RoleCatalogReader) *MembershipService {
	s.catalog = c
	return s
}

// resolveRoleNames populates TenantRole.RoleName for each row in trs by
// looking up the catalog (ADR-0009). After migration 000015 the DB no longer
// stores role_code; name resolution must happen at the service layer.
// On catalog outage (nil catalog or error) the rows are returned unmodified —
// callers that need an exact name match (SetStatus, DeleteMember,
// ValidateAndEmitAssigneeOverride) fall back to the uuid-based ownerRoleID
// guard where possible, or degrade to allow (consistent with AUTH-9).
func (s *MembershipService) resolveRoleNames(ctx context.Context, tenantID uuid.UUID, trs []domain.TenantRole) []domain.TenantRole {
	if len(trs) == 0 || s.catalog == nil {
		return trs
	}
	catalogRoles, err := s.catalog.Roles(ctx, tenantID)
	if err != nil || len(catalogRoles) == 0 {
		return trs
	}
	nameByID := make(map[uuid.UUID]string, len(catalogRoles))
	for _, cr := range catalogRoles {
		nameByID[cr.ID] = cr.Name
	}
	out := make([]domain.TenantRole, len(trs))
	for i, tr := range trs {
		if tr.RoleName == "" {
			tr.RoleName = nameByID[tr.RoleID]
		}
		out[i] = tr
	}
	return out
}

// isServiceAccountOrDegrade calls Token Service's TS-5 lookup and, on
// failure, degrades to false (allow the operation) rather than blocking the
// whole ReconcileRoles call — AUTH-9 is defense-in-depth on top of the
// structural composite-FK bar (TR-8/DM-4), not the primary guarantee.
func (s *MembershipService) isServiceAccountOrDegrade(ctx context.Context, tenantID, userID uuid.UUID) bool {
	// Reserved system principals (iam-system, commercial-system) must never
	// be enrolled as members. Hard-reject before the Token Service call so
	// AUTH-9's fail-open degradation cannot accidentally allow enrollment.
	if domain.IsReservedSystemPrincipal(userID) {
		return true
	}
	if s.tokenService == nil {
		return false
	}
	isServiceAccount, err := s.tokenService.IsServiceAccount(ctx, tenantID, userID)
	if err != nil {
		s.logger.WarnContext(ctx, "membership: IsServiceAccount call failed — degrading to allow (AUTH-9 is defense-in-depth, not the primary guarantee)",
			"tenant_id", tenantID, "user_id", userID, "error", err.Error())
		return false
	}
	return isServiceAccount
}

// ownerRoleID looks up the tenant_owner role UUID from the catalog cache.
// Returns uuid.Nil on failure (catalog nil, not found, or error) — callers
// must treat uuid.Nil as "unknown" and choose a safe default (e.g. skip the
// guard or fall back to a name-based check).
func (s *MembershipService) ownerRoleID(ctx context.Context, tenantID uuid.UUID) uuid.UUID {
	if s.catalog == nil {
		return uuid.Nil
	}
	r, err := s.catalog.FindRoleByName(ctx, tenantID, domain.RoleTenantOwner)
	if err != nil || r == nil {
		return uuid.Nil
	}
	return r.ID
}

// DelegateImpactAdvisory carries the WFI-13 advisory attached to a P-7
// suspension response when the user is a delegate on active workflows.
// `Checked=false` means the Workflow Service call failed (fail-open); a
// nil advisory means the user had no active delegations to warn about.
type DelegateImpactAdvisory struct {
	Checked         bool        `json:"checked"`
	ActiveWorkflows int         `json:"active_workflows,omitempty"`
	WorkflowIDs     []uuid.UUID `json:"workflow_ids,omitempty"`
}

// SetStatusResult wraps the updated membership plus the optional WFI-13
// advisory. The advisory is populated only on suspend paths (§8.8.5).
type SetStatusResult struct {
	Membership     *domain.TenantMembership
	DelegateImpact *DelegateImpactAdvisory
}

// List is P-4 — keyset-paginated. Hydrates tenant_roles and dept_memberships
// for the page in two batch queries (one per relation) rather than N+1.
func (s *MembershipService) List(ctx context.Context, tenantID uuid.UUID, cursor *domain.MembershipListCursor, limit int) (*domain.MembershipListPage, error) {
	page, err := s.memberships.List(ctx, tenantID, cursor, limit)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return page, nil
	}

	// Collect the page's user IDs for the two batch lookups below.
	userIDs := make([]uuid.UUID, len(page.Items))
	for i, item := range page.Items {
		userIDs[i] = item.Membership.UserID
	}

	// Batch-fetch elevated roles for all users on the page (one query).
	allRoles, err := s.roles.ListByUsers(ctx, tenantID, userIDs)
	if err != nil {
		return nil, err
	}
	rolesByUser := make(map[uuid.UUID][]string, len(userIDs))
	for _, tr := range allRoles {
		rolesByUser[tr.UserID] = append(rolesByUser[tr.UserID], tr.RoleID.String())
	}

	// Batch-fetch dept memberships for all users on the page (one query).
	allDepts, err := s.deptMemberships.ListByUsers(ctx, tenantID, userIDs)
	if err != nil {
		return nil, err
	}
	deptsByUser := make(map[uuid.UUID][]domain.DeptMembershipView, len(userIDs))
	for _, d := range allDepts {
		deptsByUser[d.UserID] = append(deptsByUser[d.UserID], domain.DeptMembershipView{
			DepartmentID: d.DepartmentID,
			RoleLevel:    d.RoleLevel,
		})
	}

	// Hydrate each page item from the in-memory maps — no further DB round-trips.
	for i := range page.Items {
		mem := &page.Items[i]
		uid := mem.Membership.UserID
		// TR-7: "member" is derived at read time — never stored in tenant_roles.
		codes := []string{domain.RoleMember}
		codes = append(codes, rolesByUser[uid]...)
		mem.TenantRoles = codes
		mem.Departments = deptsByUser[uid] // nil → empty slice acceptable (I8-4 pattern)
	}
	return page, nil
}

// RoleMemberEntry is one element in the list-by-role response (new endpoint §5).
type RoleMemberEntry struct {
	UserID    uuid.UUID `json:"user_id"`
	RoleID    uuid.UUID `json:"role_id"`
	RoleName  string    `json:"role_name"`
	GrantedAt time.Time `json:"granted_at"`
}

// ListRoleMembers returns all users holding roleID in the tenant (new I-21 §5).
// Role name is resolved from the om:roles cache; falls back to tr.RoleName on
// Catalog outage (UUID is always present and authoritative for callers).
func (s *MembershipService) ListRoleMembers(ctx context.Context, tenantID, roleID uuid.UUID) ([]RoleMemberEntry, error) {
	rows, err := s.roles.ListByRoleID(ctx, tenantID, roleID)
	if err != nil {
		return nil, err
	}
	resolvedName := ""
	if s.catalog != nil {
		if cr, cerr := s.catalog.RoleByID(ctx, tenantID, roleID); cerr == nil && cr != nil {
			resolvedName = cr.Name
		} else if cerr != nil {
			s.logger.WarnContext(ctx,
				"membership: Catalog unavailable for role name resolution in ListRoleMembers — using DB row name",
				"tenant_id", tenantID, "role_id", roleID, "error", cerr.Error())
		}
	}
	out := make([]RoleMemberEntry, len(rows))
	for i, r := range rows {
		name := r.RoleName // prefer name stored on the grant row
		if name == "" {
			name = resolvedName // fall back to catalog lookup
		}
		out[i] = RoleMemberEntry{UserID: r.UserID, RoleID: r.RoleID, RoleName: name, GrantedAt: r.CreatedAt}
	}
	return out, nil
}

// CheckActiveMembership backs the new internal GET
// /tenants/:id/members/:user_id/exists route, added for iam-tender-acl's
// grant-time membership-existence check (that service's ADR-0007 Wave 3
// extraction, Phase 3 — see iam-tender-acl/O_AND_M_DELTA.md §4). It is
// deliberately a thin FindByUserID wrapper, not a call to Get(): Get()
// also resolves tenant roles and department memberships, which this
// existence check has no use for and which iam-tender-acl calls
// synchronously on every ACL grant (LLD §7.6.2's ≤50ms-p99 budget) —
// the extra queries Get() performs are pure overhead here.
func (s *MembershipService) CheckActiveMembership(ctx context.Context, tenantID, userID uuid.UUID) (*domain.TenantMembership, error) {
	return s.memberships.FindByUserID(ctx, tenantID, userID)
}

// Get is P-5 — single member with roles + dept memberships.
func (s *MembershipService) Get(ctx context.Context, tenantID, userID uuid.UUID) (*domain.MembershipListItem, error) {
	m, err := s.memberships.FindByUserID(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	trs, err := s.roles.ListByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	// TR-7: "member" is derived at read time — never stored in tenant_roles.
	codes := []string{domain.RoleMember}
	for _, tr := range trs {
		codes = append(codes, tr.RoleID.String())
	}
	dms, err := s.deptMemberships.ListByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	views := make([]domain.DeptMembershipView, len(dms))
	for i, d := range dms {
		views[i] = domain.DeptMembershipView{DepartmentID: d.DepartmentID, RoleLevel: d.RoleLevel}
	}
	return &domain.MembershipListItem{Membership: *m, TenantRoles: codes, Departments: views}, nil
}

// setStatusGuarded writes a P-7 status change. For a caller that is not a
// tenant_owner it takes the TM-13 tenant-row lock, re-reads the target's
// roles and applies the HLD §6.4 lifecycle rule inside the same tx, so the
// check serialises with a concurrent P-28 admin-role grant (which takes the
// same lock). Grants made outside P-28 (JIT I-10, invite accept) do not take
// it, so this narrows the window rather than closing it for those paths.
// An owner caller, or a call with no request context, needs no check and
// keeps the single-statement path.
func (s *MembershipService) setStatusGuarded(ctx context.Context, tenantID, userID uuid.UUID, status domain.MembershipStatus, expectedVersion int64) (*domain.TenantMembership, error) {
	if !callerNeedsOwnerCheck(ctx) {
		return s.memberships.SetStatus(ctx, tenantID, userID, status, expectedVersion)
	}
	var m *domain.TenantMembership
	err := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
			return err
		}
		rawTrs, err := s.roles.ListByUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		// ADR-0009: role_code column was dropped; resolve names from catalog.
		trs := s.resolveRoleNames(txCtx, tenantID, rawTrs)
		if err := requireOwnerForPrivilegedTarget(txCtx, trs); err != nil {
			return err
		}
		m, err = s.memberships.SetStatus(txCtx, tenantID, userID, status, expectedVersion)
		return err
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// SetStatus is P-7 (suspend/reactivate). AUTH-8: after commit, call RP
// RevokeUserSessions best-effort (fail-open, TTL backstop). On suspend we
// also run the WFI-13 §8.8.5 advisory: a best-effort GetDelegateImpact
// whose result rides the 200 response — never a 409, never blocking.
// A Workflow Service 5xx/timeout is logged and omitted (fail-open); an
// urgent security freeze must not depend on Workflow availability.
//
// TM-13: if the target user holds tenant_owner, the suspend is wrapped in a
// RunInTx with SELECT FOR UPDATE on the tenants row, then TM-8 is checked
// inside the lock — same serialisation pattern as P-8 and P-28.
func (s *MembershipService) SetStatus(ctx context.Context, tenantID, userID uuid.UUID, status domain.MembershipStatus, expectedVersion int64) (*SetStatusResult, error) {
	var m *domain.TenantMembership

	if status == domain.MembershipSuspended {
		// TM-13: check whether the target holds tenant_owner before deciding
		// whether to take the serialising lock.
		rawTrs, err := s.roles.ListByUser(ctx, tenantID, userID)
		if err != nil {
			return nil, err
		}
		// ADR-0009: role_code column was dropped; resolve names from catalog.
		trs := s.resolveRoleNames(ctx, tenantID, rawTrs)
		// HLD §6.4 extended to lifecycle actions: suspending a tenant_owner
		// or tenant_admin is tenant_owner-only. Fast pre-check; a non-owner
		// caller is re-checked under the TM-13 lock (setStatusGuarded).
		if err := requireOwnerForPrivilegedTarget(ctx, trs); err != nil {
			return nil, err
		}
		isOwner := false
		for _, tr := range trs {
			if tr.RoleName == domain.RoleTenantOwner {
				isOwner = true
				break
			}
		}

		if isOwner {
			// Owner-affecting suspend: take TM-13 tenant row lock, then check
			// TM-8 last-owner guard inside the lock (same pattern as P-8/P-28).
			suspendOwnerRoleID := s.ownerRoleID(ctx, tenantID)
			var txErr error
			err = s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
				if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
					return err
				}
				// BUG-9: re-suspending an owner who is already suspended does
				// not change the active-owner count, so TM-8 does not apply;
				// it is the same repo call as a non-owner suspend. Any other
				// state (active, or not found) keeps the guard.
				cur, ferr := s.memberships.FindByUserID(txCtx, tenantID, userID)
				if ferr != nil && !errors.Is(ferr, domain.ErrMemberNotFound) {
					return ferr
				}
				alreadySuspended := ferr == nil && cur != nil && cur.Status == domain.MembershipSuspended
				if !alreadySuspended {
					owners, err := s.roles.CountActiveOwnersActive(txCtx, tenantID, suspendOwnerRoleID)
					if err != nil {
						return err
					}
					if owners <= 1 {
						return domain.NewError(domain.ErrLastOwnerRemoval,
							"cannot suspend the last tenant_owner")
					}
				}
				m, txErr = s.memberships.SetStatus(txCtx, tenantID, userID, status, expectedVersion)
				return txErr
			})
			if err != nil {
				return nil, err
			}
		} else {
			// Non-owner suspend: direct SetStatus call. When MembershipSuspended
			// is added (§16 open item B2-TODO, requires platform registry
			// ratification), this will be wrapped in RunInTx with pub.Enqueue
			// to satisfy CONS-1. Until then, wrapping in RunInTx adds an
			// unnecessary BEGIN+COMMIT round-trip with no functional benefit —
			// except for a non-owner caller, see setStatusGuarded.
			var sErr error
			m, sErr = s.setStatusGuarded(ctx, tenantID, userID, status, expectedVersion)
			if sErr != nil {
				return nil, sErr
			}
		}
	} else {
		// Reactivate: direct SetStatus call for the same reason as non-owner
		// suspend above. MembershipReactivated event (§16 open item B2-TODO)
		// will wrap this in RunInTx + pub.Enqueue once the schema is registered.
		// Reactivating a tenant_owner/tenant_admin is owner-only too (rev
		// 2.58), so a tenant_admin cannot undo an owner's suspension.
		var sErr error
		m, sErr = s.setStatusGuarded(ctx, tenantID, userID, status, expectedVersion)
		if sErr != nil {
			return nil, sErr
		}
	}

	s.invalidateMember(ctx, tenantID, userID)

	res := &SetStatusResult{Membership: m}

	if status == domain.MembershipSuspended {
		// AUTH-8: privilege reduction → best-effort RP session revoke.
		if s.rp != nil {
			_ = s.rp.RevokeUserSessions(ctx, tenantID, userID)
		}

		// WFI-13 (§8.8.5): advisory-only delegate-impact check.
		if s.workflow != nil {
			impact, ierr := s.workflow.GetDelegateImpact(ctx, tenantID, userID, nil)
			if ierr != nil {
				// Fail-open: log, count as unchecked, do not surface.
				if metrics.DelegateSuspendImpact != nil {
					metrics.DelegateSuspendImpact.WithLabelValues("false").Inc()
				}
				s.logger.Warn("WFI-13 delegate-impact advisory: workflow-service unavailable — suspend still committed",
					"tenant_id", tenantID, "user_id", userID, "error", ierr.Error())
				res.DelegateImpact = &DelegateImpactAdvisory{Checked: false}
			} else if impact.ActiveWorkflows > 0 {
				if metrics.DelegateSuspendImpact != nil {
					metrics.DelegateSuspendImpact.WithLabelValues("true").Inc()
				}
				s.logger.Info("delegate_suspend_impact — advisory fired on P-7",
					"tenant_id", tenantID, "user_id", userID,
					"active_workflows", impact.ActiveWorkflows)
				res.DelegateImpact = &DelegateImpactAdvisory{
					Checked:         true,
					ActiveWorkflows: impact.ActiveWorkflows,
					WorkflowIDs:     impact.WorkflowIDs,
				}
			}
		}
	}
	return res, nil
}

// ReconcileRoles is P-28 — full-replacement multi-role reconcile (ADR-0009).
// Accepts desired role UUIDs from the Catalog roles table; validates each
// against the om:roles cache. Enforces TM-8 last-owner guard: if the actor
// is stripping the tenant_owner role from the last active owner, return 422
// last_owner_removal.
func (s *MembershipService) ReconcileRoles(ctx context.Context, tenantID, userID uuid.UUID, desired []uuid.UUID, actorID uuid.UUID) ([]domain.TenantRole, []domain.TenantRole, error) {
	// AUTH-9 defense-in-depth: reject a service-account target before any
	// other check. In normal operation this can never fire — the automation
	// principal never acquires a tenant_memberships row, so the membership
	// lookup below would already reject it with 404 member_not_found — but
	// this returns the more specific 403 rather than relying solely on that
	// structural side effect.
	if s.isServiceAccountOrDegrade(ctx, tenantID, userID) {
		return nil, nil, domain.NewError(domain.ErrServiceAccountNotGrantable,
			"service accounts cannot be granted a tenant role")
	}

	// Validate desired role IDs against om:roles catalog cache (ADR-0009).
	// Fail-open when catalog is nil or the Roles() call returns an error
	// (network/timeout): the DB constraint chk_tr_role_id_not_nil still guards.
	// When the catalog call succeeds (even returning an empty list), unknown or
	// inactive role IDs are rejected.
	roleInfo := map[uuid.UUID]domain.CatalogRole{}
	roleCatalogOK := false
	if s.catalog != nil {
		if catalogRoles, cerr := s.catalog.Roles(ctx, tenantID); cerr == nil {
			roleCatalogOK = true
			for _, cr := range catalogRoles {
				roleInfo[cr.ID] = cr
			}
		}
		// cerr != nil → catalog unavailable → skip validation (fail-open)
	}
	if roleCatalogOK {
		for _, roleID := range desired {
			cr, known := roleInfo[roleID]
			if !known || !cr.IsActive {
				return nil, nil, domain.NewError(domain.ErrInvalidRole, "role not found or inactive").
					WithDetails(map[string]any{"code": "invalid_role", "role_id": roleID})
			}
			if cr.Name == domain.RoleMember {
				return nil, nil, domain.NewError(domain.ErrInvalidRole, "member cannot be granted; it is derived").
					WithDetails(map[string]any{"code": "invalid_role"})
			}
			if !cr.IsAssignable {
				return nil, nil, domain.NewError(domain.ErrInvalidRole, "role is not assignable").
					WithDetails(map[string]any{"code": "invalid_role", "role_id": roleID})
			}
		}
	}

	m, err := s.memberships.FindByUserID(ctx, tenantID, userID)
	if err != nil {
		return nil, nil, err
	}

	current, err := s.roles.ListByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, nil, err
	}
	currentSet := map[uuid.UUID]domain.TenantRole{}
	for _, tr := range current {
		currentSet[tr.RoleID] = tr
	}
	desiredSet := map[uuid.UUID]struct{}{}
	for _, roleID := range desired {
		desiredSet[roleID] = struct{}{}
	}

	// HLD §6.4 / web-shell OM-6: only a tenant_owner may add or remove
	// tenant_owner or tenant_admin. A tenant_admin may still reconcile
	// tender_admin, as long as the admin roles are left as they are.
	// Resolve touched role names for the owner-only check.
	var touchedNames []string
	for roleID := range desiredSet {
		if _, ok := currentSet[roleID]; !ok {
			if cr, ok := roleInfo[roleID]; ok {
				touchedNames = append(touchedNames, cr.Name)
			}
		}
	}
	for roleID := range currentSet {
		if _, ok := desiredSet[roleID]; !ok {
			if cr, ok := roleInfo[roleID]; ok {
				touchedNames = append(touchedNames, cr.Name)
			} else if tr := currentSet[roleID]; tr.RoleName != "" {
				touchedNames = append(touchedNames, tr.RoleName)
			}
		}
	}
	if err := requireOwnerForAdminRoles(ctx, touchedNames); err != nil {
		return nil, nil, err
	}

	// TM-8 pre-check outside tx: fast-path rejection avoids acquiring the lock.
	// BUG-P28-1 fix: authoritative re-check with SELECT FOR UPDATE is inside the tx.
	ownerID := s.ownerRoleID(ctx, tenantID)
	strippingOwner := false
	for id, tr := range currentSet {
		// Match owner by UUID when catalog is available; fall back to role name
		// when catalog is nil (ownerID == uuid.Nil) so TM-8 still fires in tests.
		isOwner := (ownerID != uuid.Nil && id == ownerID) ||
			(ownerID == uuid.Nil && tr.RoleName == domain.RoleTenantOwner)
		if isOwner {
			if _, keepsOwner := desiredSet[id]; !keepsOwner {
				strippingOwner = true
				if err := s.lastOwnerGuard(ctx, tenantID, m.Status); err != nil {
					return nil, nil, err
				}
			}
			break
		}
	}
	// GAP-P28-2: if the desired set is empty ([]) and the user held elevated
	// roles, they become a plain member. This is allowed by LLD — only TM-8
	// (last owner) is a hard block. Logged for observability but not rejected.

	// Compute grants + revokes inside one tx so state writes + events
	// commit atomically (§16 A14: one event per role UUID, EVT-10).
	var granted []domain.TenantRole
	var revoked []domain.TenantRole
	err = s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// BUG-P28-1: TM-13 SELECT FOR UPDATE + TM-8 re-check inside the tx
		// so two concurrent P-28 calls stripping different owners serialize
		// correctly and the last-owner invariant holds under contention.
		// Rev 2.58: a change to tenant_owner/tenant_admin also takes the lock,
		// so it serialises with P-7's privileged-target re-check.
		if strippingOwner || touchesAdminRole(touchedNames) {
			if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
				return err
			}
		}
		if strippingOwner {
			// BUG-9: re-read the target under the lock; its status may have
			// changed since the read outside the tx.
			cur, err := s.memberships.FindByUserID(txCtx, tenantID, userID)
			if err != nil {
				return err
			}
			if err := s.lastOwnerGuard(txCtx, tenantID, cur.Status); err != nil {
				return err
			}
		}
		pub, _ := port.EventPublisherFromContext(txCtx)
		var rcIP, rcUA string
		if rc, ok := requestctx.FromContext(txCtx); ok {
			rcIP = rc.ClientIP
			rcUA = rc.UserAgent
		}
		for roleID := range desiredSet {
			if _, ok := currentSet[roleID]; ok {
				continue
			}
			// NEW-CONC-01 (EVT-10): Grant is INSERT … ON CONFLICT DO NOTHING
			// and returns the existing row when a concurrent identical call
			// inserted it first. Only a row carrying the ID this call asked
			// for was inserted here, so only then is it reported as granted
			// and a TenantRoleGranted enqueued — no event without its DB change.
			cr := roleInfo[roleID]
			newID := uuid.New()
			tr, err := s.roles.Grant(txCtx, &domain.TenantRole{
				ID: newID, TenantID: tenantID, UserID: userID,
				TenantMembershipID: m.ID, RoleID: roleID, RoleName: cr.Name, GrantedBy: actorID,
			})
			if err != nil {
				return err
			}
			if tr.ID != newID {
				continue
			}
			granted = append(granted, *tr)
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type:      domain.EventTenantRoleGranted,
					TenantID:  tenantID,
					Subject:   userID.String(),
					Actor:     actorID.String(),
					IPAddress: rcIP,
					UserAgent: rcUA,
					Data: domain.TenantRoleGrantedPayload{
						UserID: userID, TenantID: tenantID, RoleID: roleID, RoleName: cr.Name, ActorID: actorID,
					},
				}); err != nil {
					return err
				}
			}
		}
		for roleID, tr := range currentSet {
			if _, ok := desiredSet[roleID]; ok {
				continue
			}
			rtr, err := s.roles.Revoke(txCtx, tenantID, userID, roleID)
			if err != nil {
				return err
			}
			revoked = append(revoked, *rtr)
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type:      domain.EventTenantRoleRevoked,
					TenantID:  tenantID,
					Subject:   userID.String(),
					Actor:     actorID.String(),
					IPAddress: rcIP,
					UserAgent: rcUA,
					Data: domain.TenantRoleRevokedPayload{
						UserID: userID, TenantID: tenantID, RoleID: roleID, RoleName: tr.RoleName, ActorID: actorID,
					},
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	s.invalidateMember(ctx, tenantID, userID)

	// AUTH-8: if we revoked any role, best-effort session revoke.
	if len(revoked) > 0 && s.rp != nil {
		_ = s.rp.RevokeUserSessions(ctx, tenantID, userID)
	}
	// ADR-0009: role_code dropped; populate RoleName on delta roles from catalog
	// so callers (tests, event payloads) get human-readable names.
	granted = s.resolveRoleNames(ctx, tenantID, granted)
	revoked = s.resolveRoleNames(ctx, tenantID, revoked)
	return granted, revoked, nil
}

// lastOwnerGuard is the TM-8 actor-path refusal (LLD L881) used by P-8 and
// P-28 when the target holds tenant_owner and is about to lose it. It
// returns 422 last_owner_removal when no other owner role row would remain
// (the rule before BUG-9, kept as is), or when the target is an ACTIVE owner
// and no other ACTIVE owner would remain (TM-8's definition of an owner: a
// suspended owner does not count). A suspended target does not lower the
// active-owner count, so only the first rule applies to it.
func (s *MembershipService) lastOwnerGuard(ctx context.Context, tenantID uuid.UUID, targetStatus domain.MembershipStatus) error {
	ownerID := s.ownerRoleID(ctx, tenantID)
	// When catalog is unavailable, ownerID == uuid.Nil and CountActiveOwners would
	// query for role_id = nil (returning 0), causing a false-positive 422.
	// Return a retriable error so the caller can retry once catalog recovers.
	if ownerID == uuid.Nil {
		return domain.NewError(domain.ErrCatalogUnavailable,
			"cannot verify last-owner invariant: tenant_owner role UUID unavailable from Catalog")
	}
	owners, err := s.roles.CountActiveOwners(ctx, tenantID, ownerID)
	if err != nil {
		return err
	}
	if owners <= 1 {
		return domain.NewError(domain.ErrLastOwnerRemoval, "cannot remove the last tenant_owner")
	}
	if targetStatus != domain.MembershipActive {
		return nil
	}
	active, err := s.roles.CountActiveOwnersActive(ctx, tenantID, ownerID)
	if err != nil {
		return err
	}
	if active <= 1 {
		return domain.NewError(domain.ErrLastOwnerRemoval, "cannot remove the last tenant_owner")
	}
	return nil
}

// RemovalAction is the P-26 request body's action field.
type RemovalAction string

const (
	RemovalReplaceDelegate RemovalAction = "replace_delegate"
	RemovalStopWorkflows   RemovalAction = "stop_workflows"
)

// RemoveUser is P-8 — the tenant-facing user removal. Shared with I-5 via
// WFI-1 (both entry points call this method so the delegate-impact
// pre-check applies uniformly).
//
// Flow (§8.8, LLD line 3388-3405):
//  1. WorkflowClient.GetDelegateImpact — if active_workflows > 0, refuse
//     409 workflow_resolution_required (WFI-3, no state change, no event).
//  2. TM-13: SELECT ... FOR UPDATE on tenants inside RunInTx so two
//     concurrent owner-removals serialize on the same row (§16 A44).
//  3. TM-8: inside the lock, refuse 422 last_owner_removal if this would
//     drop active tenant_owner count to zero on the actor path (P-8).
//  4. Cascade: soft-delete tenant_roles, dept_memberships; emit
//     TenantRoleRevoked + DepartmentMembershipRevoked for every affected
//     row, plus one MembershipRevoked signal (ADR-0008 §6.4, LLD §15.2.2)
//     so the Delegation and Tender-ACL services asynchronously end this
//     user's rows in their own databases — atomically (EVT-10).
//  5. Mark the tenant_memberships row status='left' (TM-4/TM-5; deleted_at stays NULL).
//  6. AUTH-8: post-commit best-effort RP RevokeUserSessions (fail-open).
func (s *MembershipService) RemoveUser(ctx context.Context, tenantID, userID, actorID uuid.UUID) error {
	// HLD §6.4 extended to lifecycle actions: removing a tenant_owner or
	// tenant_admin is tenant_owner-only. Checked first, so a refused caller
	// never sees the delegate-impact answer; re-checked under the TM-13
	// lock below against the authoritative role set.
	if err := s.targetPrivilegeGuard(ctx, tenantID, userID); err != nil {
		return err
	}

	// Step 1 — WFI-3 pre-check (outside tx, before any state change).
	if s.workflow != nil {
		impact, werr := s.workflow.GetDelegateImpact(ctx, tenantID, userID, nil)
		if werr != nil {
			// Hard dependency (WFI-8): a 5xx here surfaces as 503, matching
			// the LLD's "the freeze must never depend on Workflow" only
			// applies to suspend (WFI-13). Removal blocks on Workflow.
			return domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service unavailable")
		}
		if impact.ActiveWorkflows > 0 {
			metrics.IncDelegateRemovalBlocked(metrics.DelegateBlockScopeTenantRemoval)
			return domain.NewError(domain.ErrWorkflowResolutionRequired, "active workflows depend on this delegate").
				WithDetails(map[string]any{
					"active_workflows": impact.ActiveWorkflows,
					"delegate_user_id": userID,
					"workflow_ids":     impact.WorkflowIDs,
					"allowed_actions":  []string{string(RemovalReplaceDelegate), string(RemovalStopWorkflows)},
				})
		}
	}

	err := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// Step 2 — TM-13 lock (LLD line 1183).
		if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
			return err
		}
		mem, err := s.memberships.FindByUserID(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		rawTrs, err := s.roles.ListByUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		// ADR-0009: role_code column was dropped; resolve names from catalog.
		trs := s.resolveRoleNames(txCtx, tenantID, rawTrs)
		if err := requireOwnerForPrivilegedTarget(txCtx, trs); err != nil {
			return err
		}
		wasOwner := false
		for _, tr := range trs {
			if tr.RoleName == domain.RoleTenantOwner {
				wasOwner = true
				break
			}
		}
		// Step 3 — TM-8 actor-path last-owner refusal (§8.8, LLD 1178).
		if wasOwner {
			if err := s.lastOwnerGuard(txCtx, tenantID, mem.Status); err != nil {
				return err
			}
		}

		pub, _ := port.EventPublisherFromContext(txCtx)
		var rcIP, rcUA string
		if rc, ok := requestctx.FromContext(txCtx); ok {
			rcIP = rc.ClientIP
			rcUA = rc.UserAgent
		}

		// Step 4 — cascade + events. Order chosen so downstream authz
		// state (roles, delegations) is revoked before the membership row
		// disappears; consumers see a consistent sequence.
		revokedRoles, err := s.roles.SoftDeleteAllForUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		for _, r := range revokedRoles {
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type: domain.EventTenantRoleRevoked, TenantID: tenantID,
					Subject: userID.String(), Actor: actorID.String(),
					IPAddress: rcIP, UserAgent: rcUA,
					Data: domain.TenantRoleRevokedPayload{
						UserID: userID, TenantID: tenantID, RoleID: r.RoleID, RoleName: r.RoleName, ActorID: actorID,
					},
				}); err != nil {
					return err
				}
			}
		}
		revokedDepts, err := s.deptMemberships.SoftDeleteAllForUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		for _, d := range revokedDepts {
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type: domain.EventDepartmentMembershipRevoked, TenantID: tenantID,
					Subject: userID.String(), Actor: actorID.String(),
					IPAddress: rcIP, UserAgent: rcUA,
					Data: domain.DepartmentMembershipRevokedPayload{
						UserID: userID, TenantID: tenantID, DepartmentID: d.DepartmentID, ActorID: actorID,
					},
				}); err != nil {
					return err
				}
			}
		}
		// ADR-0008 (§6.4): the delegation and tender-ACL cascades that used
		// to run inline here (s.delegations.SoftDeleteForUser + per-row
		// DelegationEnded{delegate_removed}; s.acls.SoftDeleteForUser)
		// moved to the Delegation Service's and Tender-ACL Service's own
		// async consumers, both of which subscribe to this single shared
		// MembershipRevoked emission (LLD §15.2.2) and run their own
		// cascades. Emitted unconditionally — not gated on whether the
		// user actually held any delegation/ACL rows; both consumers are
		// idempotent regardless.
		if pub != nil {
			if err := pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventMembershipRevoked, TenantID: tenantID,
				Subject: userID.String(), Actor: actorID.String(),
				IPAddress: rcIP, UserAgent: rcUA,
				Data: domain.MembershipRevokedPayload{
					TenantID: tenantID, UserID: userID, ActorID: actorID,
				},
			}); err != nil {
				return err
			}
		}
		// Step 5 — the membership row itself. TM-4/TM-5: a normal removal
		// keeps the row with status='left'; deleted_at is reserved for the
		// identity-deletion / GDPR path (I-5, §15.2.2).
		if _, err := s.memberships.SetStatus(txCtx, tenantID, userID, domain.MembershipLeft, mem.RecordVersion); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.invalidateMember(ctx, tenantID, userID)

	// Step 6 — AUTH-8 best-effort session revoke.
	if s.rp != nil {
		_ = s.rp.RevokeUserSessions(ctx, tenantID, userID)
	}
	return nil
}

// RemovalResolution is P-26 (§8.8.3). Resolves a blocked P-8 by either
// (a) reassigning the user's active delegations to a replacement user, or
// (b) stopping all workflows the user is delegate on — then the caller
// retries P-8. This method does NOT itself remove the user (that's P-8);
// it clears the workflow-side dependency and returns success so the
// caller can re-issue DELETE and race-safety-re-check (WFI-6).
func (s *MembershipService) RemovalResolution(ctx context.Context, tenantID, userID uuid.UUID, action RemovalAction, replacementUserID *uuid.UUID, actorID uuid.UUID) error {
	if s.workflow == nil {
		return domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service not configured")
	}
	// HLD §6.4 extended (rev 2.58): resolving for a tenant_owner or
	// tenant_admin target is tenant_owner-only, so a caller P-8 would refuse
	// cannot reassign or cancel that member's delegated workflows. This
	// also covers a P-10/P-11 department demotion of such a target.
	if err := s.targetPrivilegeGuard(ctx, tenantID, userID); err != nil {
		return err
	}
	switch action {
	case RemovalReplaceDelegate:
		if replacementUserID == nil {
			return domain.NewError(domain.ErrValidation, "replacement_user_id is required for replace_delegate")
		}
		if *replacementUserID == userID {
			return domain.NewError(domain.ErrInvalidReplacement, "replacement cannot be the same user being removed").
				WithDetails(map[string]any{"code": "invalid_replacement"})
		}
		// WFI-5: the replacement must be an active member of this tenant.
		rep, err := s.memberships.FindByUserID(ctx, tenantID, *replacementUserID)
		if err != nil || rep.Status != domain.MembershipActive {
			return domain.NewError(domain.ErrInvalidReplacement, "replacement is not an active member").
				WithDetails(map[string]any{"code": "invalid_replacement"})
		}
		if err := s.workflow.ReassignDelegate(ctx, tenantID, userID, *replacementUserID, nil); err != nil {
			return domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service unavailable")
		}
	case RemovalStopWorkflows:
		if err := s.workflow.CancelByDelegate(ctx, tenantID, userID, nil); err != nil {
			return domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service unavailable")
		}
	default:
		return domain.NewError(domain.ErrInvalidAction, "action must be replace_delegate or stop_workflows")
	}
	metrics.IncDelegateReassignment(string(action))
	return nil
}

// ValidateAndEmitAssigneeOverride is the I-13 (§5.4/A55) service method:
// authorize the actor, validate the new assignee against the
// Workflow-supplied (department_id, required_level), then emit
// TenderAssigneeOverridden via the outbox (§7.3, OVR-1). Persists nothing
// else — the override record is Workflow-owned (§2.2/A32(d)).
//
// Accepted actor roles: tender_admin, tenant_admin, or tenant_owner (Tender HLD §10.3, TND-Q4).
// A plain member — or any caller with no elevated role row — receives 403 insufficient_role.
//
// Returns 422 assignee_ineligible if the new assignee is not an active
// member holding required_level in department_id.
func (s *MembershipService) ValidateAndEmitAssigneeOverride(ctx context.Context, tenantID, tenderID, newUserID, departmentID uuid.UUID, requiredLevel domain.DeptRole, actorID uuid.UUID) error {
	// AUTH-3 defense-in-depth: actor must hold tender_admin, tenant_admin, or
	// tenant_owner in this tenant (Tender HLD §10.3, TND-Q4). LLD §5.4 I-13 step 1.
	rawActorRoles, err := s.roles.ListByUser(ctx, tenantID, actorID)
	if err != nil {
		return fmt.Errorf("actor role check: %w", err)
	}
	// ADR-0009: role_code column was dropped; resolve names from catalog.
	actorRoles := s.resolveRoleNames(ctx, tenantID, rawActorRoles)
	hasElevated := false
	for _, tr := range actorRoles {
		if tr.RoleName == domain.RoleTenderAdmin ||
			tr.RoleName == domain.RoleTenantAdmin ||
			tr.RoleName == domain.RoleTenantOwner {
			hasElevated = true
			break
		}
	}
	if !hasElevated {
		return domain.NewError(domain.ErrInsufficientRole, "actor must hold tender_admin, tenant_admin, or tenant_owner")
	}

	// Lighter than s.Get: we only need membership status + one dept row.
	// s.Get issues three DB queries (membership + all tenant roles + all dept
	// memberships); the two calls below skip the unnecessary roles fetch and
	// avoid pulling every dept membership when only departmentID matters.
	//
	// TOCTOU note (OVR-1): these reads run outside the outbox transaction.
	// A concurrent P-8 (RemoveUser) or P-11 (dept remove) committed between
	// here and the RunInTx below could invalidate the eligibility check before
	// TenderAssigneeOverridden is emitted. This is an acknowledged design
	// tradeoff (OVR-1: validate+emit only, Workflow persists the override) —
	// the event is an authorization signal, not authoritative state; Workflow
	// must handle the case where the assignee is no longer eligible at the
	// time it processes the event (e.g. via a re-check at assignment time).
	assigneeMem, err := s.memberships.FindByUserID(ctx, tenantID, newUserID)
	if err != nil {
		return domain.NewError(domain.ErrAssigneeIneligible, "assignee is not a member of this tenant")
	}
	if assigneeMem.Status != domain.MembershipActive {
		return domain.NewError(domain.ErrAssigneeIneligible, "assignee is not an active member")
	}
	assigneeDepts, err := s.deptMemberships.ListByUser(ctx, tenantID, newUserID)
	if err != nil {
		return fmt.Errorf("assignee department membership lookup: %w", err)
	}
	eligible := false
	for _, d := range assigneeDepts {
		if d.DepartmentID == departmentID && d.RoleLevel.Satisfies(requiredLevel) {
			eligible = true
			break
		}
	}
	if !eligible {
		return domain.NewError(domain.ErrAssigneeIneligible, "assignee not at required level in department")
	}

	// Emit the event inside a tx so the outbox insert commits atomically
	// (EVT-10 — even though nothing else is written on this path, the
	// outbox pattern still requires a tx).
	return s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		pub, _ := port.EventPublisherFromContext(txCtx)
		if pub == nil {
			return nil
		}
		evt := &domain.DomainEvent{
			Type: domain.EventTenderAssigneeOverridden, TenantID: tenantID,
			Subject: tenderID.String(), Actor: actorID.String(),
			Data: domain.TenderAssigneeOverriddenPayload{
				TenderID: tenderID, TenantID: tenantID,
				UserID: newUserID, ActorID: actorID,
			},
		}
		if rc, ok := requestctx.FromContext(txCtx); ok {
			evt.IPAddress = rc.ClientIP
			evt.UserAgent = rc.UserAgent
		}
		return pub.Enqueue(txCtx, evt)
	})
}

// ResetUserMFA is P-34 (§16 OQ-8/F6) — POST .../members/:user_id/reset-mfa.
// Validates the target is an active member, then calls
// RealmProvisionerClient.ResetMFA (RP-9) synchronously to clear the user's
// TOTP/WebAuthn credentials. Fail-CLOSED, unlike RevokeUserSessions'
// best-effort posture (AUTH-8): there is no reconciler for "eventually
// reset MFA", so an RP-9 failure surfaces as realm_provisioner_unavailable
// (503) and nothing is recorded — the caller must retry. On success, emits
// MFAReset (§7.3) via the outbox for the Audit Log consumer, matching RP's
// confirmed HLD §8.2.6 flow ("Audit Log records MFAReset with actor and
// target").
//
// Role authorization (tenant_admin/tenant_owner) is enforced by the HTTP
// handler (requireTenantAdmin), the same split P-8/P-28 use — this method
// does not re-check it. The actor's own MFA step-up, also part of RP's
// confirmed flow, is a gateway/AuthZ Enrichment concern: pkg/requestctx
// carries no actor-MFA-freshness signal, so O&M's own code has nothing to
// check here (§16 OQ-8).
func (s *MembershipService) ResetUserMFA(ctx context.Context, tenantID, userID, actorID uuid.UUID) error {
	// HLD §6.4 extended (rev 2.58): resetting a tenant_owner's or
	// tenant_admin's MFA is tenant_owner-only.
	if err := s.targetPrivilegeGuard(ctx, tenantID, userID); err != nil {
		return err
	}
	mem, err := s.memberships.FindByUserID(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	if mem.Status != domain.MembershipActive {
		return domain.NewError(domain.ErrMemberNotActive, "member is not active")
	}

	if s.rp == nil {
		return domain.NewError(domain.ErrRealmProvisionerUnavailable, "realm provisioner not configured")
	}
	if err := s.rp.ResetMFA(ctx, tenantID, userID); err != nil {
		return domain.NewError(domain.ErrRealmProvisionerUnavailable, "realm provisioner unavailable")
	}
	// RP succeeded — MFA credentials wiped in Keycloak. The outbox Enqueue
	// below commits the audit event. If it fails (transient DB error), the
	// caller receives 500 and must retry; RP.ResetMFA is idempotent so the
	// retry re-clears MFA and the event commits. The failed attempt has no
	// event record, but the successful retry's event timestamp is accurate.
	// Log at INFO now so ops can correlate a 500 spike with a successful reset.
	s.logger.Info("ResetUserMFA: RP succeeded, committing audit event",
		"tenant_id", tenantID, "user_id", userID)

	return s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		pub, _ := port.EventPublisherFromContext(txCtx)
		if pub == nil {
			return nil
		}
		evt := &domain.DomainEvent{
			Type: domain.EventMFAReset, TenantID: tenantID,
			Subject: userID.String(), Actor: actorID.String(),
			Data: domain.MFAResetPayload{TenantID: tenantID, UserID: userID, ActorID: actorID},
		}
		if rc, ok := requestctx.FromContext(txCtx); ok {
			evt.IPAddress = rc.ClientIP
			evt.UserAgent = rc.UserAgent
		}
		return pub.Enqueue(txCtx, evt)
	})
}

// SeatUsage is P-27/I-11. Reads active_users + pending_invitations vs
// licensed_seats. PERF-4: cache read before Postgres; cache write after — 30s TTL (CACHE-5).
// SEAT-1 mutators already evict cacheKeySeatUsage on every membership/invite change.
func (s *MembershipService) SeatUsage(ctx context.Context, tenantID uuid.UUID) (*domain.SeatUsage, error) {
	const seatTTL = 30 * time.Second
	cacheKey := cacheKeySeatUsage(tenantID)
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, cacheKey); err == nil && raw != nil {
			var cached domain.SeatUsage
			if jsonErr := jsonUnmarshal(raw, &cached); jsonErr == nil {
				return &cached, nil
			}
		}
	}
	t, err := s.tenants.FindByIDIncludingDeleted(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	active, err := s.memberships.CountActive(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	pending, err := s.invitations.CountPending(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	usage := &domain.SeatUsage{
		TenantID:           tenantID,
		ActiveUsers:        active,
		PendingInvitations: pending,
		LicensedSeats:      t.LicensedSeats,
	}
	if s.cache != nil {
		if raw, err := jsonMarshal(usage); err == nil {
			_ = s.cache.Set(ctx, cacheKey, raw, seatTTL)
		}
	}
	return usage, nil
}

// invalidateMember evicts the tenant list projections plus the user's I-8
// projection (CACHE-7) after a status change, role reconcile or removal.
// Uses context.WithoutCancel so a client disconnect or HTTP timeout that
// cancels the request ctx cannot silently skip the cache eviction — a
// stale om:memberships entry would let suspended/removed users pass I-8
// for up to the full 300 s TTL (CACHE-7).
func (s *MembershipService) invalidateMember(ctx context.Context, tenantID, userID uuid.UUID) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Delete(context.WithoutCancel(ctx),
		cacheKeyMembers(tenantID, 50),
		cacheKeyRoster(tenantID),
		cacheKeySeatUsage(tenantID),
		cacheKeyMemberships(tenantID, userID),
	)
}
