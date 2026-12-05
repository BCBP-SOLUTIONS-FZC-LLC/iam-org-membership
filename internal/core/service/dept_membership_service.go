package service

import (
	"context"
	"errors"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
)

// DeptMembershipService owns P-9/P-10/P-11.
type DeptMembershipService struct {
	deptMemberships port.DeptMembershipRepository
	memberships     port.MembershipRepository
	tenantDepts     port.TenantDepartmentRepository
	catalog         port.DepartmentCatalogReader // global catalog — D-5/TD-6 retired check
	delegationCheck port.DelegationCheckClient   // ADR-0008 v2 §6.4: Core→Delegation DLG-I3 call, replaces the local FindActiveDeptDelegateForUser lookup
	tokenService    port.TokenServiceClient      // AUTH-9 defense-in-depth — optional, see WithTokenServiceClient
	workflow        port.WorkflowClient
	cache           port.Cache
	txRunner        port.TxRunner
	log             port.SlogStyleLogger // optional — see WithLogger
}

func NewDeptMembershipService(
	dm port.DeptMembershipRepository,
	m port.MembershipRepository,
	td port.TenantDepartmentRepository,
	catalog port.DepartmentCatalogReader,
	delegationCheck port.DelegationCheckClient,
	wf port.WorkflowClient,
	cache port.Cache,
	txRunner port.TxRunner,
) *DeptMembershipService {
	return &DeptMembershipService{
		deptMemberships: dm, memberships: m, tenantDepts: td, catalog: catalog, delegationCheck: delegationCheck, workflow: wf, cache: cache, txRunner: txRunner,
	}
}

// WithLogger injects the shared gincommon Zap logger so this service's
// degraded-path warnings flow through the same sink as HTTP/consumer/
// outbound-client logs. Optional — the zero value is a no-op.
func (s *DeptMembershipService) WithLogger(log port.Logger) *DeptMembershipService {
	s.log = port.NewSlogStyleLogger(log)
	return s
}

// WithTokenServiceClient injects the AUTH-9 defense-in-depth check. Optional
// — nil (the zero value) means the check is skipped entirely (isServiceAccountOrDegrade
// treats a nil client the same as a failed call: allow the operation), which
// is safe because the primary guarantee is structural (composite FK bar).
func (s *DeptMembershipService) WithTokenServiceClient(c port.TokenServiceClient) *DeptMembershipService {
	s.tokenService = c
	return s
}

// isServiceAccountOrDegrade calls Token Service's TS-5 lookup and, on
// failure, degrades to false (allow the operation) rather than blocking the
// whole Assign — AUTH-9 is defense-in-depth on top of the structural
// composite-FK bar (TR-8/DM-4), not the primary guarantee.
func (s *DeptMembershipService) isServiceAccountOrDegrade(ctx context.Context, tenantID, userID uuid.UUID) bool {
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
		s.log.WarnContext(ctx, "deptmembership: IsServiceAccount call failed — degrading to allow (AUTH-9 is defense-in-depth, not the primary guarantee)",
			"tenant_id", tenantID, "user_id", userID, "error", err.Error())
		return false
	}
	return isServiceAccount
}

// deptScope is the outcome of the §8.8.4 dept-scope pre-filter that runs
// before any Workflow call on a P-10 demotion or a P-11 removal.
type deptScope int

const (
	// deptScopeNone: the lookup succeeded and the user is not the delegate
	// on an active dept-scoped delegation for this dept — zero Workflow
	// calls (WFI-9: "nil result → zero added Workflow Service calls").
	deptScopeNone deptScope = iota
	// deptScopeDelegation: a dept delegation was found — dept-scoped
	// Workflow check with its delegation_id (§8.8.4).
	deptScopeDelegation
	// deptScopeTenantWide: the lookup could not be performed — fall back to
	// the tenant-wide Workflow check (§20.5 "falls back to tenant-wide
	// impact (correct, less precise)", WFI-11). Also used when no Delegation
	// client is wired, since "not found" cannot then be established.
	deptScopeTenantWide
)

// deptDelegateScope calls the Delegation Service's DLG-I3 dept-delegate
// lookup and tells "not found" apart from "lookup failed". A failed lookup
// never fails the Assign/Remove; it widens the Workflow check instead.
func (s *DeptMembershipService) deptDelegateScope(ctx context.Context, tenantID, userID, deptID uuid.UUID) (*uuid.UUID, deptScope) {
	if s.delegationCheck == nil {
		return nil, deptScopeTenantWide
	}
	id, err := s.delegationCheck.DeptDelegate(ctx, tenantID, userID, deptID)
	if err != nil {
		s.log.WarnContext(ctx, "deptmembership: DeptDelegate call failed — degrading to tenant-wide impact",
			"tenant_id", tenantID, "user_id", userID, "dept_id", deptID, "error", err.Error())
		return nil, deptScopeTenantWide
	}
	if id == nil {
		return nil, deptScopeNone
	}
	return id, deptScopeDelegation
}

// ListByDepartment is P-9 — dept members by level.
// Verifies the department is activated for this tenant before listing (P9-VAL-04).
func (s *DeptMembershipService) ListByDepartment(ctx context.Context, tenantID, deptID uuid.UUID) ([]domain.DeptMembership, error) {
	if _, err := s.tenantDepts.Find(ctx, tenantID, deptID); err != nil {
		return nil, domain.NewError(domain.ErrDepartmentNotFound, "department not found or not activated for this tenant")
	}
	return s.deptMemberships.ListByDepartment(ctx, tenantID, deptID)
}

// Assign is P-10 — assign a user to a dept at a level. Idempotent when
// level unchanged. Dept must be activated for the tenant (fk_dm_tenant_dept
// enforces this at DB level).
func (s *DeptMembershipService) Assign(ctx context.Context, tenantID, userID, deptID uuid.UUID, level domain.DeptRole, actorID uuid.UUID) (*domain.DeptMembership, error) {
	if level != domain.DeptPreparator && level != domain.DeptReviewer && level != domain.DeptApprover {
		return nil, domain.NewError(domain.ErrInvalidRole, "invalid role_level").
			WithDetails(map[string]any{"code": "invalid_role_level"})
	}
	// AUTH-9 defense-in-depth: reject a service-account target before any
	// other check. In normal operation this can never fire — the automation
	// principal never acquires a tenant_memberships row (it never flows
	// through the invite/registration paths), so the membership check below
	// would already reject it with 422 member_not_active — but this returns
	// the more specific 403 rather than relying solely on that structural
	// side effect.
	if s.isServiceAccountOrDegrade(ctx, tenantID, userID) {
		return nil, domain.NewError(domain.ErrServiceAccountNotGrantable,
			"service accounts cannot be granted a department role")
	}
	// D-5/TD-6 step 1: global catalog must be active (department_retired).
	if s.catalog != nil {
		dept, err := s.catalog.DepartmentByID(ctx, deptID)
		if err != nil {
			return nil, err
		}
		if !dept.IsActive {
			return nil, domain.NewError(domain.ErrDepartmentRetired,
				"cannot assign to a globally retired department")
		}
	}
	// D-5/TD-6 step 2: tenant must have activated the department (department_deactivated).
	// ErrDepartmentNotFound (no row in tenant_departments) = never activated → 422.
	td, err := s.tenantDepts.Find(ctx, tenantID, deptID)
	if err != nil {
		if errors.Is(err, domain.ErrDepartmentNotFound) {
			return nil, domain.NewError(domain.ErrDepartmentDeactivated,
				"department is not activated for this tenant")
		}
		return nil, err
	}
	if !td.IsActive {
		return nil, domain.NewError(domain.ErrDepartmentDeactivated,
			"department is deactivated for this tenant")
	}
	m, err := s.memberships.FindByUserID(ctx, tenantID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			// DM-2: user is not a tenant member at all → same 422 as inactive members
			return nil, domain.NewError(domain.ErrMemberNotActive, "grantee must be an active tenant member")
		}
		return nil, err
	}
	// DM-2 / BUG-P10-1: only an active tenant membership may receive new
	// dept assignments. Suspended members are rejected with 422 member_not_active.
	if m.Status != domain.MembershipActive {
		return nil, domain.NewError(domain.ErrMemberNotActive, "grantee must be an active tenant member")
	}
	// WFI-9/12 delegate-impact gate, BEFORE the write transaction: it makes
	// up to two outbound HTTP calls (Delegation dept-delegate, Workflow
	// delegate-impact), which must never run while a transaction holds row
	// locks and a pooled connection, and must not be repeated by a
	// deadlock retry. The snapshot it reads is best-effort by design (the
	// gate fails open on a race, WFI-9); it is NOT used to classify the
	// Granted/LevelChanged/no-op event — that needs the atomically-accurate
	// `previous` value Assign() returns inside the transaction (B15).
	if err := s.demotionGate(ctx, tenantID, userID, deptID, level); err != nil {
		return nil, err
	}

	var dm *domain.DeptMembership
	err = s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		out, previous, err := s.deptMemberships.Assign(txCtx, tenantID, userID, deptID, m.ID, level, actorID)
		if err != nil {
			return err
		}
		dm = out
		pub, _ := port.EventPublisherFromContext(txCtx)
		if pub == nil {
			return nil
		}
		var rcIP, rcUA string
		if rc, ok := requestctx.FromContext(txCtx); ok {
			rcIP = rc.ClientIP
			rcUA = rc.UserAgent
		}
		if previous == nil {
			// Fresh grant.
			return pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventDepartmentMembershipGranted, TenantID: tenantID,
				Subject: userID.String(), Actor: actorID.String(),
				IPAddress: rcIP, UserAgent: rcUA,
				Data: domain.DepartmentMembershipGrantedPayload{
					UserID: userID, TenantID: tenantID, DepartmentID: deptID, Level: level, ActorID: actorID,
				},
			})
		}
		if previous.RoleLevel != level {
			// Level change.
			return pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventDepartmentMembershipLevelChanged, TenantID: tenantID,
				Subject: userID.String(), Actor: actorID.String(),
				IPAddress: rcIP, UserAgent: rcUA,
				Data: domain.DepartmentMembershipLevelChangedPayload{
					UserID: userID, TenantID: tenantID, DepartmentID: deptID,
					PreviousLevel: previous.RoleLevel, NewLevel: level, ActorID: actorID,
				},
			})
		}
		// No-op — same level; skip emission (matches TRG-3 spirit).
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidate(ctx, tenantID, userID)
	return dm, nil
}

// Remove is P-11 — remove a user from a dept. The §8.8.4 dept-scope
// pre-filter decides the Workflow check (deptDelegateScope):
//   - no dept delegation found → zero Workflow calls, removal proceeds (WFI-9);
//   - dept delegation found    → dept-scoped check with its delegation_id;
//   - lookup failed            → tenant-wide check (§20.5, WFI-11).
//
// A Workflow failure on either check is a hard dependency — 503
// workflow_service_unavailable, no DB write, retryable (WFI-8, §20.5).
func (s *DeptMembershipService) Remove(ctx context.Context, tenantID, userID, deptID uuid.UUID, actorID uuid.UUID) (*domain.DeptMembership, error) {
	delegationID, scope := s.deptDelegateScope(ctx, tenantID, userID, deptID)
	if scope != deptScopeNone {
		impact, err := s.workflow.GetDelegateImpact(ctx, tenantID, userID, delegationID)
		if err != nil {
			return nil, domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service unavailable")
		}
		if impact.ActiveWorkflows > 0 {
			metrics.IncDelegateRemovalBlocked(metrics.DelegateBlockScopeDeptRemoval)
			return nil, domain.NewError(domain.ErrWorkflowResolutionRequired, "active workflows depend on this delegate").
				WithDetails(map[string]any{
					"active_workflows": impact.ActiveWorkflows,
					"delegate_user_id": userID,
					"workflow_ids":     impact.WorkflowIDs,
					"allowed_actions":  []string{"replace_delegate", "stop_workflows"},
				})
		}
	}
	var dm *domain.DeptMembership
	err := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		out, rerr := s.deptMemberships.Remove(txCtx, tenantID, userID, deptID)
		if rerr != nil {
			return rerr
		}
		dm = out
		pub, _ := port.EventPublisherFromContext(txCtx)
		if pub == nil {
			return nil
		}
		evt := &domain.DomainEvent{
			Type: domain.EventDepartmentMembershipRevoked, TenantID: tenantID,
			Subject: userID.String(), Actor: actorID.String(),
			Data: domain.DepartmentMembershipRevokedPayload{
				UserID: userID, TenantID: tenantID, DepartmentID: deptID, ActorID: actorID,
			},
		}
		if rc, ok := requestctx.FromContext(txCtx); ok {
			evt.IPAddress = rc.ClientIP
			evt.UserAgent = rc.UserAgent
		}
		return pub.Enqueue(txCtx, evt)
	})
	if err != nil {
		return nil, err
	}
	s.invalidate(ctx, tenantID, userID)
	if s.cache != nil {
		_ = s.cache.Delete(ctx, cacheKeyDeptMembers(tenantID, deptID))
	}
	return dm, nil
}

// CheckEligibility is I-19 — may userID hold a Workflow task that needs
// requiredLevel in deptID? Eligible iff the tenant membership is active, the
// department is active for the tenant, and the user's level there satisfies
// requiredLevel (DeptRole.Satisfies — the preparator < reviewer < approver
// order this service owns, same rule as I-13). Reads Postgres directly, never
// om:memberships, so a demotion or removal is visible on the next call.
// "Not eligible" is a normal answer with a reason, never an error.
func (s *DeptMembershipService) CheckEligibility(ctx context.Context, tenantID, userID, deptID uuid.UUID, requiredLevel domain.DeptRole) (*domain.AssigneeEligibility, error) {
	if requiredLevel.Rank() < 0 {
		return nil, domain.NewError(domain.ErrValidation, "required_level must be one of preparator, reviewer, approver").
			WithDetails(map[string]any{"code": "invalid_role_level"})
	}
	m, err := s.memberships.FindByUserID(ctx, tenantID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			return &domain.AssigneeEligibility{Reason: domain.EligibilityNotMember}, nil
		}
		return nil, err
	}
	if m.Status != domain.MembershipActive {
		return &domain.AssigneeEligibility{Reason: domain.EligibilityMemberNotActive}, nil
	}
	// Deactivating a department leaves its dept_memberships rows in place,
	// so the membership check alone would still pass (same check as P-10).
	td, err := s.tenantDepts.Find(ctx, tenantID, deptID)
	if err != nil {
		if errors.Is(err, domain.ErrDepartmentNotFound) {
			return &domain.AssigneeEligibility{Reason: domain.EligibilityDepartmentNotActive}, nil
		}
		return nil, err
	}
	if !td.IsActive {
		return &domain.AssigneeEligibility{Reason: domain.EligibilityDepartmentNotActive}, nil
	}
	dms, err := s.deptMemberships.ListByUser(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	for _, dm := range dms {
		if dm.DepartmentID != deptID {
			continue
		}
		if !dm.RoleLevel.Satisfies(requiredLevel) {
			return &domain.AssigneeEligibility{Reason: domain.EligibilityLevelInsufficient, RoleLevel: dm.RoleLevel}, nil
		}
		return &domain.AssigneeEligibility{Eligible: true, RoleLevel: dm.RoleLevel}, nil
	}
	return &domain.AssigneeEligibility{Reason: domain.EligibilityNotInDepartment}, nil
}

// invalidate evicts the tenant list projections plus the user's I-8
// projection (CACHE-7): a dept grant/level change/removal changes the
// departments[] I-8 serves, so leaving om:memberships behind would let a
// demoted or removed user keep the old level for up to the 300 s TTL.
func (s *DeptMembershipService) invalidate(ctx context.Context, tenantID, userID uuid.UUID) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Delete(ctx,
		cacheKeyMembers(tenantID, 50),
		cacheKeyRoster(tenantID),
		cacheKeySeatUsage(tenantID),
		cacheKeyMemberships(tenantID, userID),
	)
}

// demotionGate is the §8.8.4 check for a dept role-level decrease.
// Promotions and same-level assignments never trigger it (WFI-12). For a
// decrease, the dept-scope pre-filter decides the Workflow check
// (deptDelegateScope): no dept delegation found → zero Workflow calls,
// demotion proceeds (WFI-9); found → dept-scoped check; lookup failed →
// tenant-wide check (§20.5, WFI-11). Active workflows → 409
// workflow_resolution_required. A Workflow failure → 503
// workflow_service_unavailable with no DB write — fail-closed (WFI-8,
// §20.5). Runs outside any transaction.
func (s *DeptMembershipService) demotionGate(ctx context.Context, tenantID, userID, deptID uuid.UUID, level domain.DeptRole) error {
	if s.workflow == nil {
		return nil
	}
	snapshot, _ := s.deptMemberships.ListByUser(ctx, tenantID, userID)
	var current *domain.DeptMembership
	for i := range snapshot {
		if snapshot[i].DepartmentID == deptID {
			current = &snapshot[i]
			break
		}
	}
	// WFI-10: scope='all' delegations are excluded (GetDelegateImpact takes
	// the specific dept delegation).
	if current == nil || level.Rank() >= current.RoleLevel.Rank() {
		return nil
	}
	delegationID, scope := s.deptDelegateScope(ctx, tenantID, userID, deptID)
	if scope == deptScopeNone {
		return nil
	}
	impact, err := s.workflow.GetDelegateImpact(ctx, tenantID, userID, delegationID)
	if err != nil {
		return domain.NewError(domain.ErrWorkflowServiceUnavailable, "workflow service unavailable")
	}
	if impact.ActiveWorkflows == 0 {
		return nil
	}
	metrics.IncDelegateRemovalBlocked(metrics.DelegateBlockScopeDeptDemotion)
	return domain.NewError(domain.ErrWorkflowResolutionRequired,
		"active workflows depend on this delegate at the current level").
		WithDetails(map[string]any{
			"active_workflows": impact.ActiveWorkflows,
			"delegate_user_id": userID,
			"workflow_ids":     impact.WorkflowIDs,
			"allowed_actions":  []string{"replace_delegate", "stop_workflows"},
		})
}
