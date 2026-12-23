package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
)

// normalizeEmail trims surrounding whitespace and lowercases the address so
// invite-time and accept-time lookups match regardless of client casing.
// PI-4 matches acceptance by (tenant_id, email) as a fallback to keycloak_user_id;
// without this normalisation a mixed-case invite vs lowercase REGISTER webhook
// (or the reverse) silently misses the pending row and I-3 degrades to plain-add.
func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// InvitationService owns P-6/P-30/P-31 and the I-3 acceptance path.
// §8.10 two-step invite→accept with SEAT-1 cap enforcement (TM-13 locking
// discipline: FOR UPDATE on tenants inside RunInTx).
type InvitationService struct {
	invites            port.InvitationRepository
	memberships        port.MembershipRepository
	roles              port.TenantRoleRepository
	deptMems           port.DeptMembershipRepository
	tenants            port.TenantRepository
	rp                 port.RealmProvisionerClient
	tokenService       port.TokenServiceClient // AUTH-9 defense-in-depth — optional
	catalog            port.RoleCatalogReader  // ADR-0009 role validation — optional (fail-open)
	cache              port.Cache
	txRunner           port.TxRunner
	logger             port.SlogStyleLogger
	expiryDays         int
	reinviteCooldown   time.Duration // PI-11; ≤ 0 only when constructed directly (envInt ignores ≤ 0, LLD §12)
	maxPerHour         int           // PI-12; ≤ 0 only when constructed directly (envInt ignores ≤ 0, LLD §12)
	maxPerActorPerHour int           // SECURITY-5: 0 = disabled
}

// NewInvitationService builds an InvitationService. logger may be nil — see
// NewMembershipService's doc comment for the fallback/production-wiring
// contract, which applies identically here.
func NewInvitationService(
	inv port.InvitationRepository,
	m port.MembershipRepository,
	roles port.TenantRoleRepository,
	deptMems port.DeptMembershipRepository,
	t port.TenantRepository,
	rp port.RealmProvisionerClient,
	cache port.Cache,
	txRunner port.TxRunner,
	logger port.Logger,
	expiryDays int,
) *InvitationService {
	if expiryDays <= 0 {
		expiryDays = 7
	}
	return &InvitationService{
		invites: inv, memberships: m, roles: roles, deptMems: deptMems,
		tenants: t, rp: rp, cache: cache, txRunner: txRunner,
		logger: port.NewSlogStyleLogger(logger), expiryDays: expiryDays,
	}
}

// WithTokenServiceClient injects the AUTH-9 defense-in-depth check. Optional
// — nil (the zero value) means the check is skipped entirely (isServiceAccountOrDegrade
// treats a nil client the same as a failed call: allow the operation), which
// is safe because the primary guarantee is structural (composite FK bar).
func (s *InvitationService) WithTokenServiceClient(c port.TokenServiceClient) *InvitationService {
	s.tokenService = c
	return s
}

// WithCatalog injects the RoleCatalogReader for ADR-0009 role validation on
// invitation create. Optional — without it, role validation is skipped (fail-open).
func (s *InvitationService) WithCatalog(c port.RoleCatalogReader) *InvitationService {
	s.catalog = c
	return s
}

// isServiceAccountOrDegrade calls Token Service's TS-5 lookup and, on
// failure, degrades to false (allow the operation) rather than blocking the
// whole Invite/AddFromRegister — AUTH-9 is defense-in-depth on top of the
// structural composite-FK bar (TR-8/DM-4), not the primary guarantee.
func (s *InvitationService) isServiceAccountOrDegrade(ctx context.Context, tenantID, userID uuid.UUID) bool {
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
		s.logger.WarnContext(ctx, "invitation: IsServiceAccount call failed — degrading to allow (AUTH-9 is defense-in-depth, not the primary guarantee)",
			"tenant_id", tenantID, "user_id", userID, "error", err.Error())
		return false
	}
	return isServiceAccount
}

// WithReinviteCooldown sets the PI-11 per-email cooldown. A value ≤ 0 turns the
// check off for direct callers/tests; production config never passes one
// (envInt ignores ≤ 0, LLD §12 L3559).
func (s *InvitationService) WithReinviteCooldown(d time.Duration) *InvitationService {
	s.reinviteCooldown = d
	return s
}

// WithMaxInvitesPerHour sets the PI-12 per-tenant hourly ceiling. 0 disables.
func (s *InvitationService) WithMaxInvitesPerHour(n int) *InvitationService {
	s.maxPerHour = n
	return s
}

// WithMaxInvitesPerActorPerHour sets the SECURITY-5 per-actor hourly ceiling.
// 0 disables. Should be lower than the per-tenant ceiling so a single actor
// cannot starve other admins from sending invitations.
func (s *InvitationService) WithMaxInvitesPerActorPerHour(n int) *InvitationService {
	s.maxPerActorPerHour = n
	return s
}

func (s *InvitationService) List(ctx context.Context, tenantID uuid.UUID) ([]domain.PendingInvitation, error) {
	return s.invites.List(ctx, tenantID)
}

// ListIncludingTerminal is P-30 with ?include_terminal=true (GAP-8, §5.4):
// accepted, expired and revoked invitations are returned too, for an audit
// view. Erased PII (SECURITY-8) is returned as stored.
func (s *InvitationService) ListIncludingTerminal(ctx context.Context, tenantID uuid.UUID) ([]domain.PendingInvitation, error) {
	return s.invites.ListAll(ctx, tenantID)
}

// Invite is P-6. Enforces SEAT-1 cap: active + pending ≤ licensed_seats.
// Returns 409 seat_limit_reached at/above cap. Returns 409
// invitation_already_exists on duplicate email.
func (s *InvitationService) Invite(ctx context.Context, tenantID uuid.UUID, req InvitationInput, actorID uuid.UUID) (*domain.PendingInvitation, error) {
	inv, err := s.invite(ctx, tenantID, req, actorID)
	if errors.Is(err, domain.ErrSeatLimitReached) {
		// Counted once, here, whichever SEAT-1 check refused the invite
		// (pre-flight or the transactional re-check) — never inside the
		// retried transaction.
		metrics.IncSeatLimitReached(s.planLabel(ctx, tenantID))
	}
	return inv, err
}

// planLabel is the tenant's plan for metric labels, "unknown" if it cannot
// be read.
func (s *InvitationService) planLabel(ctx context.Context, tenantID uuid.UUID) string {
	if s.tenants == nil {
		return "unknown"
	}
	t, err := s.tenants.FindByID(ctx, tenantID)
	if err != nil || t == nil || t.Plan == "" {
		return "unknown"
	}
	return string(t.Plan)
}

func (s *InvitationService) invite(ctx context.Context, tenantID uuid.UUID, req InvitationInput, actorID uuid.UUID) (*domain.PendingInvitation, error) {
	req.Email = normalizeEmail(req.Email)
	if req.Email == "" {
		return nil, domain.NewError(domain.ErrValidation, "email is required")
	}
	// GAP-P6-2: basic RFC 5322 structural check — must contain exactly one @
	// with non-empty local and domain parts.
	if !isValidEmail(req.Email) {
		return nil, domain.NewError(domain.ErrValidation, "email is not a valid address")
	}
	if req.FullName == "" {
		return nil, domain.NewError(domain.ErrValidation, "full_name is required")
	}
	// BUG-5: the limit is 512 characters (chk_full_name_length uses
	// length(), which counts characters), not bytes.
	if utf8.RuneCountInString(req.FullName) > 512 {
		return nil, domain.NewError(domain.ErrValidation, "full_name must not exceed 512 characters")
	}
	// Validate initial roles against catalog; resolve names for admin-role guard.
	// When catalog is configured AND initial roles are requested, we must resolve
	// them now — fail-closed rather than storing uuid.Nil on catalog outage, which
	// would cause silent role-loss on acceptance (Finding #7, invariant review).
	var initialRoleNames []string
	var initialRoleMap map[uuid.UUID]domain.CatalogRole
	if s.catalog != nil && len(req.InitialTenantRoles) > 0 {
		initialRoleMap = map[uuid.UUID]domain.CatalogRole{}
		catalogRoles, cerr := s.catalog.Roles(ctx, tenantID)
		if cerr != nil {
			return nil, domain.NewError(domain.ErrCatalogUnavailable,
				"cannot validate initial roles: Catalog unavailable — retry after Catalog recovers")
		}
		for _, cr := range catalogRoles {
			initialRoleMap[cr.ID] = cr
		}
		for _, roleID := range req.InitialTenantRoles {
			cr, known := initialRoleMap[roleID]
			if !known || !cr.IsActive {
				return nil, domain.NewError(domain.ErrInvalidRole, "initial role not found or inactive").
					WithDetails(map[string]any{"code": "invalid_role", "role_id": roleID})
			}
			if cr.Name == domain.RoleMember {
				return nil, domain.NewError(domain.ErrInvalidRole, "member cannot be assigned; it is derived").
					WithDetails(map[string]any{"code": "invalid_role"})
			}
			initialRoleNames = append(initialRoleNames, cr.Name)
		}
	}
	// HLD §6.4: inviting straight into tenant_owner/tenant_admin is owner-only.
	if err := requireOwnerForAdminRoles(ctx, initialRoleNames); err != nil {
		return nil, err
	}

	// Existing pending for same email?
	existing, err := s.invites.FindPendingByEmail(ctx, tenantID, req.Email)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, domain.NewError(domain.ErrInvitationAlreadyExists, "invitation already exists for this email")
	}

	// PI-11: per-email re-invite cooldown (§16 A41). Checked pre-flight before
	// the RP call so a refused invite creates no Keycloak user and sends no email.
	if s.reinviteCooldown > 0 {
		mostRecent, err := s.invites.MostRecentCreatedAt(ctx, tenantID, req.Email)
		if err != nil {
			return nil, err
		}
		if !mostRecent.IsZero() {
			elapsed := time.Since(mostRecent)
			if elapsed < s.reinviteCooldown {
				remaining := s.reinviteCooldown - elapsed
				metrics.IncInviteThrottled(metrics.InviteThrottleReinviteTooSoon)
				return nil, domain.NewError(domain.ErrReinviteTooSoon, "re-invite too soon").
					WithDetails(map[string]any{
						"retry_after_seconds": int(remaining.Seconds()),
					})
			}
		}
	}

	// PI-12: per-tenant hourly invite ceiling (§16 A41). Checked pre-flight.
	if s.maxPerHour > 0 {
		since := time.Now().UTC().Add(-time.Hour)
		count, err := s.invites.CountCreatedInWindow(ctx, tenantID, since)
		if err != nil {
			return nil, err
		}
		if count >= s.maxPerHour {
			metrics.IncInviteThrottled(metrics.InviteThrottleTenantRate)
			return nil, domain.NewError(domain.ErrInviteRateLimited, "invite rate limit reached").
				WithDetails(map[string]any{
					"retry_after_seconds": 3600,
				})
		}
	}

	// SECURITY-5: per-actor hourly invite ceiling. Checked after the per-tenant
	// ceiling so a rogue admin cannot exhaust the full tenant quota and block
	// all other admins from sending invitations.
	if s.maxPerActorPerHour > 0 {
		since := time.Now().UTC().Add(-time.Hour)
		actorCount, err := s.invites.CountCreatedInWindowByActor(ctx, tenantID, actorID, since)
		if err != nil {
			return nil, err
		}
		if actorCount >= s.maxPerActorPerHour {
			metrics.IncInviteThrottled(metrics.InviteThrottleActorRate)
			return nil, domain.NewError(domain.ErrInviteRateLimited, "actor invite rate limit reached").
				WithDetails(map[string]any{
					"retry_after_seconds": 3600,
				})
		}
	}

	// Cheap pre-flight SEAT-1 check outside the tx — saves an RP round-trip
	// when the cap is already reached (SEAT-1 is re-enforced under FOR UPDATE
	// below; this pre-check is advisory only).
	// The tenant row it reads is reused below for RP-5's tenant_slug — no
	// second lookup.
	tenant, err := s.preflightSeatCheck(ctx, tenantID)
	if err != nil {
		return nil, err
	}

	// Create Keycloak user via RP (external call, outside the tx — never
	// hold a Postgres tx across a network call, CONS-2). required_actions
	// (F5): O&M knows initial_tenant_roles/initial_dept_mappings, RP
	// doesn't — CONFIGURE_TOTP is added here, not decided by RP (HLD
	// §8.2.2 step 3, RP-5 applies this list verbatim).
	requiredActions := []string{port.RequiredActionVerifyEmail, port.RequiredActionUpdatePassword}
	needsTOTP := false
	if initialRoleMap != nil {
		// Catalog available: use RequiresMFA flag from each role.
		for _, roleID := range req.InitialTenantRoles {
			if cr, ok := initialRoleMap[roleID]; ok && cr.RequiresMFA {
				needsTOTP = true
				break
			}
		}
	} else if len(req.InitialTenantRoles) > 0 {
		// Catalog unavailable: add TOTP conservatively whenever any initial role
		// is set (better to require MFA unnecessarily than to skip it for admin roles).
		needsTOTP = true
	}
	if !needsTOTP {
		for _, m := range req.InitialDeptMappings {
			if m.Level == domain.DeptApprover {
				needsTOTP = true
				break
			}
		}
	}
	if needsTOTP {
		requiredActions = append(requiredActions, port.RequiredActionConfigureTOTP)
	}

	rpResp, err := s.rp.CreateInvitedUser(ctx, port.CreateInvitedUserRequest{
		TenantID:        tenantID,
		Email:           req.Email,
		FullName:        req.FullName,
		RequiredActions: requiredActions,
		// RP-5 builds the invitation email's https://app.bcbpsolutions.com/t/<slug>/
		// link from it; required in practice for shared-realm (trial)
		// tenants, whose realm name alone does not identify the tenant.
		TenantSlug: tenant.Slug,
	})
	if err != nil {
		return nil, domain.NewError(domain.ErrRealmProvisionerUnavailable, "realm provisioner unavailable")
	}

	// AUTH-9 defense-in-depth: reject if the just-created Keycloak user
	// somehow resolves to the tenant's automation principal. In normal
	// operation this can never fire — the automation principal is minted
	// directly by the Realm Provisioner and never flows through this path
	// — but checked here, before any local write, rather than relying
	// solely on the structural composite-FK bar.
	if s.isServiceAccountOrDegrade(ctx, tenantID, rpResp.KeycloakUserID) {
		return nil, domain.NewError(domain.ErrServiceAccountNotGrantable,
			"service accounts cannot be invited as tenant members")
	}

	// SEAT-1/TM-13 (LLD line 815, 40): transactional cap re-check under
	// SELECT ... FOR UPDATE on the tenants row so two concurrent Invite
	// calls cannot both slip past a stale under-cap count. On a lost race,
	// PI-9: commit a terminal 'revoked' row carrying the already-created
	// keycloak_user_id with kc_cleanup_pending=true, rather than rolling
	// back and losing the only reference to that Keycloak user — the
	// invitation-kc-cleanup reconciler then durably converges the delete
	// even if the inline best-effort attempt below (or the pod) fails.
	var created *domain.PendingInvitation
	var seatLimitErr *domain.DomainError
	err = s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// RunInTx retries this closure on a deadlock/serialization failure
		// (pgcommon.RunInTxWithRetryOpts) — reset both outcome variables on
		// every invocation so a stale value from an earlier, rolled-back
		// attempt can never leak into the result of the attempt that
		// actually commits.
		created = nil
		seatLimitErr = nil
		licensedSeats, err := s.tenants.LicensedSeatsForUpdate(txCtx, tenantID)
		if err != nil {
			return err
		}
		active, err := s.memberships.CountActive(txCtx, tenantID)
		if err != nil {
			return err
		}
		pending, err := s.invites.CountPending(txCtx, tenantID)
		if err != nil {
			return err
		}
		if active+pending >= licensedSeats {
			orphan := &domain.PendingInvitation{
				TenantID:       tenantID,
				Email:          req.Email,
				FullName:       req.FullName,
				InvitedBy:      actorID,
				KeycloakUserID: &rpResp.KeycloakUserID,
				Status:         domain.InviteRevoked,
				ExpiresAt:      time.Now().UTC(),
			}
			row, ierr := s.invites.Insert(txCtx, orphan)
			if ierr != nil {
				return ierr
			}
			if ierr := s.invites.SetKCCleanupPending(txCtx, tenantID, row.ID, true, row.RecordVersion); ierr != nil {
				return ierr
			}
			seatLimitErr = domain.NewError(domain.ErrSeatLimitReached, "seat limit reached").WithDetails(map[string]any{
				"licensed_seats":      licensedSeats,
				"active_users":        active,
				"pending_invitations": pending,
			})
			return nil // commit the durable orphan-cleanup row
		}
		inv := &domain.PendingInvitation{
			TenantID:            tenantID,
			Email:               req.Email,
			FullName:            req.FullName,
			InitialTenantRoles:  req.InitialTenantRoles,
			InitialDeptMappings: req.InitialDeptMappings,
			InvitedBy:           actorID,
			KeycloakUserID:      &rpResp.KeycloakUserID,
			Status:              domain.InvitePending,
			ExpiresAt:           time.Now().UTC().Add(time.Duration(s.expiryDays) * 24 * time.Hour),
		}
		row, ierr := s.invites.Insert(txCtx, inv)
		if ierr != nil {
			return ierr
		}
		created = row
		// invitation.created (AL-5) commits with the row, after the SEAT-1
		// re-check: a refused invite (the orphan branch above) is not audited
		// as created.
		return recordInvitation(txCtx, row, actorID, port.AuditEntryInvitationCreated, "create", "InvitationCreated", row.CreatedAt)
	})
	if err != nil {
		// The KC user was created but no pending_invitations row exists to
		// point at it (the tx failed before either commit branch above ran,
		// e.g. a connectivity error) — best-effort delete it now. There is
		// no durable marker for this case.
		if delErr := s.rp.DeleteUser(ctx, tenantID, rpResp.KeycloakUserID); delErr != nil {
			s.logger.Warn("Invite tx failed — compensating RP DeleteUser failed",
				"tenant_id", tenantID, "keycloak_user_id", rpResp.KeycloakUserID, "error", delErr.Error())
		}
		return nil, err
	}
	if seatLimitErr != nil {
		// Durable kc_cleanup_pending row already committed above (PI-9) —
		// this immediate attempt is just a latency optimization, not the
		// correctness mechanism. Its failure is expected to be swept by
		// the invitation-kc-cleanup reconciler, so it only logs at Warn.
		if delErr := s.rp.DeleteUser(ctx, tenantID, rpResp.KeycloakUserID); delErr != nil {
			s.logger.Warn("SEAT-1 lost race — immediate RP DeleteUser failed, durable kc_cleanup_pending will retry",
				"tenant_id", tenantID, "keycloak_user_id", rpResp.KeycloakUserID, "error", delErr.Error())
		}
		return nil, seatLimitErr
	}

	if s.cache != nil {
		_ = s.cache.Delete(ctx, cacheKeySeatUsage(tenantID))
	}
	return created, nil
}

// preflightSeatCheck is the advisory pre-tx SEAT-1 check. It returns the
// tenant row it read so Invite can reuse it (RP-5's tenant_slug) without a
// second FindByID.
func (s *InvitationService) preflightSeatCheck(ctx context.Context, tenantID uuid.UUID) (*domain.Tenant, error) {
	t, err := s.tenants.FindByID(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	active, err := s.memberships.CountActive(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	pending, err := s.invites.CountPending(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if active+pending >= t.LicensedSeats {
		return nil, domain.NewError(domain.ErrSeatLimitReached, "seat limit reached").WithDetails(map[string]any{
			"licensed_seats":      t.LicensedSeats,
			"active_users":        active,
			"pending_invitations": pending,
		})
	}
	return t, nil
}

// AddFromRegister is I-3 (§8.10 acceptance + JIT plain add). Called by the
// Event Consumer's REGISTER webhook. If a matching pending_invitations row
// exists (by keycloak_user_id first, then by email), flip it to accepted
// and materialise the tenant_membership + queued initial_tenant_roles +
// initial_dept_mappings in the same tx (PI-4). Otherwise perform a plain
// add (no invitation). Emits TenantRoleGranted + DepartmentMembershipGranted
// per applied grant (§7.3, EVT-10).
//
// PI-10 idempotency: the (tenant_id, user_id) uq_tm_active_user + the
// pending→accepted flip make webhook redelivery a safe no-op.
// SEAT-4: on acceptance we re-check SEAT-1 under FOR UPDATE; a decrease in
// licensed_seats between Invite (which passed) and Accept can trip the cap
// — in that case we still let acceptance proceed (SEAT-3 keeps existing
// users; only new invites are blocked), matching the LLD's SEAT-4 posture.
func (s *InvitationService) AddFromRegister(ctx context.Context, tenantID, userID uuid.UUID, keycloakUserID uuid.UUID, email string) (*domain.TenantMembership, error) {
	return s.addFromRegister(ctx, tenantID, userID, keycloakUserID, email, nil)
}

// AddFromRegisterWithInviter is AddFromRegister that also reports who sent
// the invitation this call accepted (C-IAM-2: the Event Consumer forwards it
// to User Profile as invited_by). invitedBy is nil on every plain-add and on
// an idempotent replay (the invitation was already accepted by an earlier
// call, and this call matched none) — the field is advisory, never a gate.
func (s *InvitationService) AddFromRegisterWithInviter(ctx context.Context, tenantID, userID uuid.UUID, keycloakUserID uuid.UUID, email string) (mem *domain.TenantMembership, invitedBy *uuid.UUID, err error) {
	var inviter uuid.UUID
	mem, err = s.addFromRegister(ctx, tenantID, userID, keycloakUserID, email, &inviter)
	if err != nil {
		return nil, nil, err
	}
	if inviter != uuid.Nil {
		invitedBy = &inviter
	}
	return mem, invitedBy, nil
}

func (s *InvitationService) addFromRegister(ctx context.Context, tenantID, userID uuid.UUID, keycloakUserID uuid.UUID, email string, inviterOut *uuid.UUID) (*domain.TenantMembership, error) {
	// AUTH-9 defense-in-depth: reject if the registering subject resolves to
	// the tenant's automation principal. Skip when keycloakUserID is the zero
	// UUID (uuid.Nil) — that sentinel means "no Keycloak user linked to this
	// registration" and is a valid plain-add path; a nil UUID cannot be a
	// service account. Reserved-principal and Token Service checks only apply
	// when a real Keycloak UUID is present.
	if keycloakUserID != uuid.Nil && s.isServiceAccountOrDegrade(ctx, tenantID, keycloakUserID) {
		return nil, domain.NewError(domain.ErrServiceAccountNotGrantable,
			"service accounts cannot be enrolled as tenant members")
	}
	// Look for a matching pending invitation.
	email = normalizeEmail(email)
	// GAP-I3-1: reject structurally invalid email before any DB call.
	if email != "" && !strings.Contains(email, "@") {
		return nil, domain.NewError(domain.ErrValidation, "invalid email address")
	}
	var pending *domain.PendingInvitation
	var err error
	pending, err = s.invites.FindPendingByKeycloakUser(ctx, tenantID, keycloakUserID)
	if err != nil {
		return nil, err
	}
	if pending == nil && email != "" {
		pending, err = s.invites.FindPendingByEmail(ctx, tenantID, email)
		if err != nil {
			return nil, err
		}
	}
	if pending == nil {
		// Neither keycloak_user_id nor email matched an outstanding invitation;
		// I-3 falls through to plain-add (PI-4 additive branch). Log so operators
		// can distinguish "invited user onboarded normally" from "phantom accept"
		// where the acceptance branch was skipped and initial_tenant_roles /
		// initial_dept_mappings were never applied.
		s.logger.Warn("I-3 plain-add: no matching pending invitation, initial roles/depts NOT applied",
			"tenant_id", tenantID,
			"user_id", userID,
			"keycloak_user_id", keycloakUserID,
			"email_supplied", email != "",
		)
	}

	var mem *domain.TenantMembership
	err = s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// TM-13 lock on tenants for the entire acceptance.
		if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
			return err
		}

		// PI-4/PI-8 (§8.10 line 1651-1656): re-lock the candidate pending row
		// inside the tx via FOR UPDATE so accept-vs-revoke races serialize
		// deterministically instead of racing to a 409 optimistic-lock
		// conflict. If status flipped under us between the outer lookup
		// and this lock, treat as no-op (idempotent plain-add path).
		if pending != nil {
			locked, err := s.invites.LockByID(txCtx, pending.ID)
			switch {
			case err != nil:
				return err
			case locked == nil:
				pending = nil // row vanished — proceed as plain add
			case locked.Status != domain.InvitePending:
				pending = nil // already accepted/revoked/expired — plain add
			case !locked.ExpiresAt.IsZero() && !locked.ExpiresAt.After(time.Now().UTC()):
				// Invitation is status=pending but past expires_at (expiry cron
				// hasn't run yet). Per LLD I-3: acceptance is still honoured on a
				// best-effort basis, but the seat is re-checked under the tenant
				// FOR UPDATE lock (already held above) since expired invitations no
				// longer hold a seat (SEAT-1 counts status='pending' AND
				// expires_at > now() only). On over-cap → reject with 409.
				licensed, err := s.tenants.LicensedSeatsForUpdate(txCtx, tenantID)
				if err != nil {
					return err
				}
				active, err := s.memberships.CountActive(txCtx, tenantID)
				if err != nil {
					return err
				}
				pendCount, err := s.invites.CountPending(txCtx, tenantID)
				if err != nil {
					return err
				}
				if active+pendCount >= licensed {
					return domain.NewError(domain.ErrSeatLimitReached, "seat limit reached; expired invitation cannot be honoured")
				}
				pending.RecordVersion = locked.RecordVersion
			default:
				pending.RecordVersion = locked.RecordVersion
			}
		}

		// PI-10 / §17 (GAP-24): on the plain-add branch an existing active or
		// suspended membership is refused with 409 member_already_exists —
		// how a webhook redelivery after acceptance, or a concurrent
		// duplicate add, bounces. Race-free: the tenant row lock taken above
		// serializes every I-3 for this tenant. A 'left' row is not found
		// here and is reactivated by Insert (TM-1 re-add).
		if pending == nil {
			existing, ferr := s.memberships.FindByUserID(txCtx, tenantID, userID)
			if ferr == nil && existing != nil {
				return domain.NewError(domain.ErrMemberAlreadyExists, "user already has an active membership")
			}
			if ferr != nil && !errors.Is(ferr, domain.ErrMemberNotFound) {
				return ferr
			}
		}
		// SEAT-1 (CD-54): plain-add JIT path holds no prior seat reservation
		// (no pending invitation was issued), so we must enforce the cap here
		// under the tenant FOR UPDATE lock already held above. The invited path
		// (pending != nil) held a seat at invite time (P-6) so no re-check is
		// needed; the expired-invitation sub-case above already re-checks.
		if pending == nil {
			licensed, err := s.tenants.LicensedSeatsForUpdate(txCtx, tenantID)
			if err != nil {
				return err
			}
			active, err := s.memberships.CountActive(txCtx, tenantID)
			if err != nil {
				return err
			}
			pendCount, err := s.invites.CountPending(txCtx, tenantID)
			if err != nil {
				return err
			}
			if active+pendCount >= licensed {
				return domain.NewError(domain.ErrSeatLimitReached, "seat limit reached").WithDetails(map[string]any{
					"licensed_seats":      licensed,
					"active_users":        active,
					"pending_invitations": pendCount,
				})
			}
		}

		// Insert, or re-add a removed user (a 'left' row is reactivated in
		// place, TM-1), or find the existing row (uq_tm_active_user).
		out, ierr := s.memberships.Insert(txCtx, &domain.TenantMembership{
			TenantID: tenantID, UserID: userID, Status: domain.MembershipActive,
		})
		if ierr != nil {
			return ierr
		}
		mem = out
		pub, _ := port.EventPublisherFromContext(txCtx)

		if pending != nil {
			// Flip invitation to accepted (PI-4).
			if _, err := s.invites.SetStatus(txCtx, tenantID, pending.ID, domain.InviteAccepted, pending.RecordVersion); err != nil {
				return err
			}
			if inviterOut != nil {
				*inviterOut = pending.InvitedBy
			}
			// Apply queued initial tenant roles (ADR-0009: stored as UUID[]).
			for _, roleID := range pending.InitialTenantRoles {
				if roleID == uuid.Nil {
					continue // skip zero entries (TR-7: member UUID never stored here)
				}
				tr, gerr := s.roles.Grant(txCtx, &domain.TenantRole{
					TenantID: tenantID, UserID: userID,
					TenantMembershipID: mem.ID, RoleID: roleID, GrantedBy: pending.InvitedBy,
				})
				if gerr != nil {
					return gerr
				}
				if pub != nil {
					if err := pub.Enqueue(txCtx, &domain.DomainEvent{
						Type: domain.EventTenantRoleGranted, TenantID: tenantID,
						Subject: userID.String(), Actor: pending.InvitedBy.String(),
						Data: domain.TenantRoleGrantedPayload{
							UserID: userID, TenantID: tenantID, RoleID: tr.RoleID, RoleName: tr.RoleName, ActorID: pending.InvitedBy,
						},
					}); err != nil {
						return err
					}
				}
			}
			// Apply queued initial dept mappings.
			for _, dm := range pending.InitialDeptMappings {
				assigned, _, aerr := s.deptMems.Assign(txCtx, tenantID, userID, dm.DepartmentID, mem.ID, dm.Level, pending.InvitedBy)
				if aerr != nil {
					return aerr
				}
				if pub != nil {
					if err := pub.Enqueue(txCtx, &domain.DomainEvent{
						Type: domain.EventDepartmentMembershipGranted, TenantID: tenantID,
						Subject: userID.String(), Actor: pending.InvitedBy.String(),
						Data: domain.DepartmentMembershipGrantedPayload{
							UserID: userID, TenantID: tenantID,
							DepartmentID: assigned.DepartmentID, Level: assigned.RoleLevel,
							ActorID: pending.InvitedBy,
						},
					}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// SECURITY-8: best-effort PII erasure for the invitation that was just
	// accepted. Runs outside the transaction so a failure here cannot roll
	// back the acceptance. Only attempted when an invitation was matched.
	if pending != nil {
		if err := s.invites.ErasePII(ctx, tenantID, pending.ID); err != nil {
			s.logger.WarnContext(ctx, "AddFromRegister: ErasePII failed (best-effort, non-fatal)",
				"tenant_id", tenantID, "invitation_id", pending.ID, "error", err.Error())
		}
	}
	if s.cache != nil {
		// CACHE-7: a rejoining user may still have an I-8 entry from before
		// their removal; evict it along with the list projections.
		_ = s.cache.Delete(ctx, cacheKeySeatUsage(tenantID), cacheKeyMembers(tenantID, 50), cacheKeyRoster(tenantID), cacheKeyMemberships(tenantID, userID))
	}
	return mem, nil
}

// deleteInvitedUserInline is PI-6's inline best-effort Keycloak-user delete
// for a revoked invitation. Errors are logged, never returned.
func (s *InvitationService) deleteInvitedUserInline(ctx context.Context, tenantID uuid.UUID, inv *domain.PendingInvitation) {
	if s.rp == nil || inv == nil || inv.KeycloakUserID == nil {
		return // nothing created at RP yet: the cleanup job clears the marker
	}
	if err := s.rp.DeleteUser(ctx, tenantID, *inv.KeycloakUserID); err != nil {
		s.logger.WarnContext(ctx, "Revoke: inline RP DeleteUser failed — invitation-kc-cleanup will retry (PI-9)",
			"tenant_id", tenantID, "invitation_id", inv.ID, "error", err.Error())
		return
	}
	if err := s.invites.ClearKCCleanupPendingByID(ctx, inv.ID); err != nil {
		s.logger.WarnContext(ctx, "Revoke: clearing kc_cleanup_pending failed — invitation-kc-cleanup will clear it",
			"tenant_id", tenantID, "invitation_id", inv.ID, "error", err.Error())
	}
}

// Revoke is P-31. Sets status='revoked' and kc_cleanup_pending=true for the
// invitation-kc-cleanup reconciler (PI-9). Both updates are optimistic-
// locked (PI-8): SetStatus bumps record_version via TRG-1, and we pass the
// new version to SetKCCleanupPending so a concurrent accept can't overwrite
// the flag.
func (s *InvitationService) Revoke(ctx context.Context, tenantID, id uuid.UUID, expectedVersion int64) (*domain.PendingInvitation, error) {
	actorID := uuid.Nil
	if rc, _ := requestctx.FromContext(ctx); rc != nil {
		actorID = rc.UserID
	}
	// PI-6: the status flip, the durable kc_cleanup_pending marker (PI-9) and
	// the invitation.revoked audit entry (AL-5) commit together, so a crash
	// between them cannot leave a revoked row whose Keycloak user nobody will
	// delete.
	var inv *domain.PendingInvitation
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		inv = nil
		// Tenant row first — the same lock order as I-3 acceptance (tenant,
		// then invitation), so a concurrent revoke and accept cannot deadlock.
		if s.tenants != nil {
			if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
				return err
			}
		}
		revoked, err := s.invites.SetStatus(txCtx, tenantID, id, domain.InviteRevoked, expectedVersion)
		if err != nil {
			return err
		}
		if err := s.invites.SetKCCleanupPending(txCtx, tenantID, id, true, revoked.RecordVersion); err != nil {
			return err
		}
		inv = revoked
		return recordInvitation(txCtx, revoked, actorID, port.AuditEntryInvitationRevoked, "revoke", "InvitationRevoked", revoked.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	// GAP-17, PI-6: a best-effort compensating Realm-Provisioner DeleteUser is
	// attempted inline, after commit. On success the marker is cleared; on
	// failure it stays and the invitation-kc-cleanup job retries (PI-9). It
	// never fails the revoke.
	s.deleteInvitedUserInline(ctx, tenantID, inv)
	// SECURITY-8: PII erasure for the now-terminal invitation. While the PI-11
	// re-invite cooldown is enabled the email must survive until the cooldown
	// window (counted from created_at) has passed — the cooldown looks the
	// most recent row up by email, so erasing here would let an admin churn
	// invite→revoke→re-invite unbounded, the exact abuse PI-11 exists to stop.
	// The invitation-expiry reconciler erases those rows once the window
	// closes (EraseRevokedPII). With the cooldown disabled, erase now (not
	// reachable from configuration — §12 ignores ≤ 0; kept as a defensive default).
	// Best-effort either way: a failure never rolls back the revoke.
	if s.reinviteCooldown <= 0 {
		if err := s.invites.ErasePII(ctx, tenantID, id); err != nil {
			s.logger.WarnContext(ctx, "Revoke: ErasePII failed (best-effort, non-fatal)",
				"tenant_id", tenantID, "invitation_id", id, "error", err.Error())
		}
	}
	if s.cache != nil {
		_ = s.cache.Delete(ctx, cacheKeySeatUsage(tenantID))
	}
	return inv, nil
}

// runInTx runs fn in a transaction, or inline when no TxRunner is wired
// (unit tests): the writes then run without one and nothing is audited.
func (s *InvitationService) runInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.txRunner == nil {
		return fn(ctx)
	}
	return s.txRunner.RunInTx(ctx, fn)
}

// recordInvitation enqueues an invitation lifecycle audit entry (AL-5) on
// the transaction in ctx. The entry carries ids only — never the invitee's
// email or name. The key <type>:<tenant>:<invitation> identifies the
// transition (each happens at most once per invitation). No recorder in ctx
// (tests without one) skips it.
func recordInvitation(ctx context.Context, inv *domain.PendingInvitation, actorID uuid.UUID, entryType, action, sourceEventType string, occurredAt time.Time) error {
	rec, ok := port.AuditRecorderFromContext(ctx)
	if !ok || inv == nil {
		return nil
	}
	ipAddress, userAgent := "", ""
	if rc, _ := requestctx.FromContext(ctx); rc != nil {
		ipAddress = rc.ClientIP
		userAgent = rc.UserAgent
	}
	if occurredAt.IsZero() {
		// OccurredAt must come from the change (platform-audit LLD §5.3
		// rule 2): the row's timestamp, which RETURNING / the re-read always
		// sets. A zero value is a bug, so fail the transaction rather than
		// key the entry on the call time.
		return errors.New("audit: zero OccurredAt — the written row carried no timestamp")
	}
	return rec.Record(ctx, port.AuditEntry{
		IdempotencyKey:  fmt.Sprintf("%s:%s:%s", entryType, inv.TenantID, inv.ID),
		TenantID:        inv.TenantID,
		EntryType:       entryType,
		Action:          action,
		Actor:           port.AuditActorFor(actorID),
		Target:          &port.AuditTarget{Type: "invitation", ID: inv.ID.String()},
		OccurredAt:      occurredAt,
		SourceEventType: sourceEventType,
		IPAddress:       ipAddress,
		UserAgent:       userAgent,
	})
}

type InvitationInput struct {
	Email               string
	FullName            string
	InitialTenantRoles  []uuid.UUID // Catalog role UUIDs (ADR-0009)
	InitialDeptMappings []domain.InvitationDeptMapping
}

// isValidEmail is a lightweight structural check (GAP-P6-2): exactly one @,
// non-empty local and domain parts. Full RFC 5322 validation is out of scope.
func isValidEmail(s string) bool {
	at := strings.Index(s, "@")
	return at > 0 && at < len(s)-1 && !strings.Contains(s[at+1:], "@")
}
