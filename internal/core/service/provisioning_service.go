package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
)

// ProvisioningService owns I-1 (tenant creation), I-2 (RP realm patch),
// I-4 (Keycloak lifecycle status), I-5 (delete cascade). Called by Realm
// Provisioner + Signup BFF + Event Consumer over the /internal/* mesh.
type ProvisioningService struct {
	tenants     port.TenantRepository
	memberships port.MembershipRepository
	roles       port.TenantRoleRepository
	deptMems    port.DeptMembershipRepository
	labels      port.DeptRoleLabelRepository
	tenantDepts port.TenantDepartmentRepository
	depts       port.DepartmentCatalogReader
	plans       port.PlanCatalogReader
	catalog     port.RoleCatalogReader // ADR-0009 — optional (fail-open)
	txRunner    port.TxRunner
	cache       port.Cache
	rp          port.RealmProvisionerClient
	log         port.SlogStyleLogger // optional — see WithLogger
	// parked / replayer are the EVT-18 park-and-replay hooks (CD-50) — see
	// WithParkedEvents. Optional: nil skips both.
	parked   port.ParkedTenantEventStore
	replayer port.ParkedTenantEventReplayer
	// trialLedger is the CR-4 append-only cross-tenant ledger (trial_signup_ledger).
	// Optional: nil disables both the eligibility check and the atomic write in I-1.
	trialLedger port.TrialSignupLedgerRepository
	// sharedTrialRealm is SHARED_TRIAL_REALM — see WithSharedTrialRealm.
	sharedTrialRealm string
}

// WithSharedTrialRealm sets the shared trial realm name I-1 records for a new
// trial tenant (SHARED_TRIAL_REALM, which must equal Realm Provisioner's).
// Empty means domain.DefaultSharedTrialRealm.
func (s *ProvisioningService) WithSharedTrialRealm(name string) *ProvisioningService {
	s.sharedTrialRealm = name
	return s
}

// WithLogger injects the shared gincommon Zap logger so this service's
// tenant_ownerless_escalation alert flows through the same sink as HTTP/
// consumer/outbound-client logs. Optional — the zero value is a no-op.
func (s *ProvisioningService) WithLogger(log port.Logger) *ProvisioningService {
	s.log = port.NewSlogStyleLogger(log)
	return s
}

func NewProvisioningService(
	tenants port.TenantRepository, memberships port.MembershipRepository,
	roles port.TenantRoleRepository, deptMems port.DeptMembershipRepository,
	labels port.DeptRoleLabelRepository, tenantDepts port.TenantDepartmentRepository,
	depts port.DepartmentCatalogReader,
	plans port.PlanCatalogReader,
	txRunner port.TxRunner, cache port.Cache, rp port.RealmProvisionerClient,
) *ProvisioningService {
	return &ProvisioningService{
		tenants: tenants, memberships: memberships,
		roles: roles, deptMems: deptMems, labels: labels,
		tenantDepts: tenantDepts, depts: depts,
		plans:    plans,
		txRunner: txRunner, cache: cache, rp: rp,
	}
}

// TrialSignupInput carries the I-1 payload from Realm Provisioner /
// Signup BFF after the shared trial-realm user has been created (§8.1).
// WithParkedEvents wires EVT-18 (CD-50). TrialSignup takes the tenant's
// provisioning lock (store) while it creates the row, then replays the
// events the consumer parked because they arrived before the tenant existed
// (replayer). The consumer takes the same lock before it parks, so no event
// can be parked after this replay has run.
func (s *ProvisioningService) WithParkedEvents(store port.ParkedTenantEventStore, replayer port.ParkedTenantEventReplayer) *ProvisioningService {
	s.parked = store
	s.replayer = replayer
	return s
}

// WithTrialLedger wires the CR-4 trial_signup_ledger repository. Optional:
// if not called, CheckTrialEligibility is a no-op and I-1 skips the ledger write.
func (s *ProvisioningService) WithTrialLedger(ledger port.TrialSignupLedgerRepository) *ProvisioningService {
	s.trialLedger = ledger
	return s
}

// WithCatalog wires the ADR-0009 RoleCatalogReader used to look up owner role
// UUIDs by name. Optional (fail-open): when nil, ownerRoleID returns uuid.Nil.
func (s *ProvisioningService) WithCatalog(c port.RoleCatalogReader) *ProvisioningService {
	s.catalog = c
	return s
}

// ownerRoleID resolves the UUID of the "tenant_owner" platform default role
// from the role catalog (ADR-0009). Returns uuid.Nil on any failure so callers
// that need a best-effort check can still proceed (fail-open).
func (s *ProvisioningService) ownerRoleID(ctx context.Context, tenantID uuid.UUID) uuid.UUID {
	if s.catalog == nil {
		return uuid.Nil
	}
	role, err := s.catalog.FindRoleByName(ctx, tenantID, domain.RoleTenantOwner)
	if err != nil || role == nil {
		return uuid.Nil
	}
	return role.ID
}

type TrialSignupInput struct {
	TenantID      uuid.UUID
	Slug          string
	Name          string
	Plan          domain.TenantPlan
	OwnerUserID   uuid.UUID
	DefaultLocale string
	// EmailHash is the HMAC-SHA256 hex of the owner's lower-cased email (CR-4).
	// Optional: Realm Provisioner and the TenantIdentityProvisioned backstop do
	// not send it; only the Signup BFF does. Validated and lower-cased by
	// TrialSignup (NormalizeEmailHash).
	EmailHash string
	// LicensedSeats is the seat cap for the new tenant (SEAT-1). 0 means the
	// trial allowance (DefaultTrialSeats); the BFF's direct-paid path sends
	// the purchased count. Negative is rejected.
	LicensedSeats int
}

// DefaultTrialSeats is the trial seat allowance (T-8, HLD §6.6).
const DefaultTrialSeats = domain.DefaultTrialSeats

var emailHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// NormalizeEmailHash lower-cases a CR-4 email hash and checks it is an
// HMAC-SHA256 hex digest (64 hex characters), so an upper-case spelling of
// a used hash cannot slip past the ledger and an oversized one is a 400,
// not a CHECK violation inside I-1's transaction.
func NormalizeEmailHash(h string) (string, error) {
	h = strings.ToLower(strings.TrimSpace(h))
	if !emailHashRe.MatchString(h) {
		return "", domain.NewError(domain.ErrValidation,
			"email_hash must be the 64-character hex HMAC-SHA256 of the lower-cased email")
	}
	return h, nil
}

// TrialSignup is I-1: creates the tenant row + 5 system dept activations
// + 3 role labels + owner membership + tenant_owner role grant, and emits
// TenantCreated + TrialStarted in one RunInTx (§8.1). Runs under GUCSet
// (target tenant + iam-system principal, RLS-5) so the RLS WITH CHECK
// passes on inserts into tenant-scoped tables.
//
// Returns (tenant, wasCreated, err). wasCreated=false means the tenant row
// already existed (LLD I-1 idempotent replay via ON CONFLICT (id)); we skip
// all seeding + event emission and return the existing row so the handler
// serves 200 rather than 201.
func (s *ProvisioningService) TrialSignup(ctx context.Context, req TrialSignupInput) (*domain.Tenant, bool, error) {
	// LLD line 2460: plan is required. The handler enforces this + the
	// {starter, pro, enterprise} whitelist, so an empty/unknown plan should
	// never reach here — but the belt-and-suspenders check protects direct
	// service callers (tests, future BFF) from producing a raw pgconn.PgError
	// on the DB-enum cast.
	switch req.Plan {
	case domain.PlanStarter, domain.PlanPro, domain.PlanEnterprise:
	default:
		return nil, false, domain.NewError(domain.ErrInvalidPlan,
			"plan must be one of starter, pro, enterprise").
			WithDetails(map[string]any{"received": string(req.Plan)})
	}
	// GAP-I1-3: slug format — lowercase alphanumeric and hyphens only,
	// no leading/trailing hyphens, 3–63 chars (DNS label convention).
	if !isValidSlug(req.Slug) {
		return nil, false, domain.NewError(domain.ErrValidation,
			"slug must be 3–63 lowercase alphanumeric characters or hyphens, "+
				"and must not start or end with a hyphen")
	}
	if req.EmailHash != "" {
		h, err := NormalizeEmailHash(req.EmailHash)
		if err != nil {
			return nil, false, err
		}
		req.EmailHash = h
	}
	seats := req.LicensedSeats
	switch {
	case seats < 0:
		return nil, false, domain.NewError(domain.ErrValidation, "licensed_seats must not be negative")
	case seats == 0:
		seats = DefaultTrialSeats
	}
	// GAP-I1-4: name max length 255 chars.
	if len(req.Name) > 255 {
		return nil, false, domain.NewError(domain.ErrValidation, "name must not exceed 255 characters")
	}
	// GAP-I1-5: default_locale basic BCP-47 format (e.g. "en-US", "fr", "zh-Hant").
	if req.DefaultLocale != "" && !isValidLocale(req.DefaultLocale) {
		return nil, false, domain.NewError(domain.ErrValidation,
			"default_locale must be a valid BCP-47 language tag (e.g. en-US, fr, zh-Hant)")
	}
	// Look up plan for trial_duration_days.
	plan, err := s.plans.PlanByCode(ctx, req.Plan)
	if err != nil {
		return nil, false, err
	}
	trialEnds := time.Now().UTC().Add(time.Duration(plan.TrialDurationDays) * 24 * time.Hour)

	// Fetch the system-department seeding set BEFORE the tx starts (outer
	// ctx, not gucCtx/txCtx) — catalog-admin-config's client+cache call has
	// no business running while a Postgres tx is open (LLD §7: CAT-I1 is a
	// mesh HTTP call, ≤30ms p99 but still a new failure mode inside a tx
	// boundary that didn't exist when this was a local repo.List call).
	// §8.1 fixes the trial-activation set to exactly these 7 system-dept
	// codes; activeOnly=true's old semantic (only activate depts that are
	// still globally active) is preserved here via the explicit IsActive
	// filter below.
	// TENDER_BD and CONTRACTS added (Gap 10): Tender Service requires both
	// departments active on every new tenant.
	trialCodes := map[string]struct{}{
		"ENGINEERING": {},
		"DESIGN":      {},
		"PROCUREMENT": {},
		"FINANCE":     {},
		"LEGAL":       {},
		"TENDER_BD":   {},
		"CONTRACTS":   {},
	}
	allDepts, err := s.depts.Departments(ctx)
	if err != nil {
		return nil, false, err
	}
	var trialDeptIDs []uuid.UUID
	for _, d := range allDepts {
		if !d.IsSystem || !d.IsActive {
			continue
		}
		if _, ok := trialCodes[d.Code]; !ok {
			continue
		}
		trialDeptIDs = append(trialDeptIDs, d.ID)
	}

	// Set GUC to the new tenant + iam-system so RLS WITH CHECK passes on
	// inserts. This is the RLS-5 internal-provisioning path.
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.UserID = "iam-system"
	g.TenantID = req.TenantID.String()
	gucCtx := pgcommon.WithGUCSet(ctx, g)

	locale := req.DefaultLocale
	if locale == "" {
		locale = "en-US"
	}

	var created *domain.Tenant
	var wasCreated bool
	err = s.txRunner.RunInTx(gucCtx, func(txCtx context.Context) error {
		// EVT-18: hold the provisioning lock so the consumer cannot park an
		// event for this tenant between our commit and the replay below.
		if s.parked != nil {
			if err := s.parked.LockTenantProvisioning(txCtx, req.TenantID); err != nil {
				return err
			}
		}

		// 1) Create the tenant row. LLD I-1 ON CONFLICT (id) DO NOTHING —
		// if the row already exists (idempotent replay), skip the whole
		// seeding + event storm and return the existing row so the handler
		// serves 200 instead of 201.
		t, freshInsert, err := s.tenants.Insert(txCtx, &domain.Tenant{
			ID:                   req.TenantID,
			Slug:                 req.Slug,
			Name:                 req.Name,
			Plan:                 req.Plan,
			Status:               domain.StatusTrial,
			TrialEndsAt:          &trialEnds,
			RealmID:              domain.SharedTrialRealm(s.sharedTrialRealm),
			RealmType:            domain.RealmShared,
			KeycloakShard:        domain.SharedTrialKeycloakShard,
			MFAFreshnessSeconds:  300,
			LocalAccountsEnabled: true,
			DefaultLocale:        locale,
			LicensedSeats:        seats,
		})
		if err != nil {
			return err
		}
		created = t
		wasCreated = freshInsert

		// CR-4: claim email_hash for this tenant atomically with the tenant
		// row, before the replay short-circuit — a tenant first created by a
		// caller without the hash (RP, the TenantIdentityProvisioned
		// backstop) still gets it recorded when the BFF's I-1 arrives. A hash
		// held by another tenant fails with TRIAL_ALREADY_USED and rolls the
		// whole I-1 back, so a CR-4 check that raced another signup cannot
		// yield a second trial. Same tenant = no-op (replay).
		if req.EmailHash != "" && s.trialLedger != nil {
			if err := s.trialLedger.ClaimEmailHash(txCtx, req.EmailHash, req.TenantID); err != nil {
				return err
			}
		}
		if !freshInsert {
			// Idempotent replay: the tenant already exists. Per LLD I-1
			// "no re-seed", so short-circuit the tx here.
			return nil
		}

		// 2) Activate the pre-fetched system departments (§8.1) — the
		// catalog read itself already happened outside this tx (see above).
		// If the global catalog ever grows a 6th is_system dept, it's opt-in
		// per-tenant via P-24; trial signup never auto-activates it.
		for _, deptID := range trialDeptIDs {
			if _, err := s.tenantDepts.Activate(txCtx, req.TenantID, deptID); err != nil {
				return err
			}
		}

		// 3) Seed 3 dept-role labels (DRL-1).
		if _, err := s.labels.Seed(txCtx, req.TenantID); err != nil {
			return err
		}

		// 4) Owner membership.
		mem, err := s.memberships.Insert(txCtx, &domain.TenantMembership{
			TenantID: req.TenantID,
			UserID:   req.OwnerUserID,
			Status:   domain.MembershipActive,
		})
		if err != nil {
			return err
		}

		// 5) Grant tenant_owner role. The role UUID is mandatory — if the catalog
		// is unavailable we must fail rather than store uuid.Nil (which the DB
		// would reject via chk_tr_role_id_not_nil, and which would leave the
		// tenant with no resolvable owner in I-8). MIG-10-equivalent: fail hard.
		ownerRoleID := s.ownerRoleID(ctx, req.TenantID)
		if ownerRoleID == uuid.Nil {
			return domain.NewError(domain.ErrCatalogUnavailable,
				"cannot provision tenant: tenant_owner role UUID unavailable from Catalog (CAT-I3 unreachable)")
		}
		if _, err := s.roles.Grant(txCtx, &domain.TenantRole{
			TenantID:           req.TenantID,
			UserID:             req.OwnerUserID,
			TenantMembershipID: mem.ID,
			RoleID:             ownerRoleID,
			RoleName:           domain.RoleTenantOwner,
			GrantedBy:          req.OwnerUserID,
		}); err != nil {
			return err
		}

		// 6) Emit TenantCreated + TrialStarted (both on iam.tenant.events
		// via RoutingPublisher).
		pub, _ := port.EventPublisherFromContext(txCtx)
		if pub != nil {
			if err := pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventTenantCreated, TenantID: req.TenantID,
				Subject: req.TenantID.String(), Actor: "iam-system",
				Data: domain.TenantCreatedPayload{
					TenantID: req.TenantID, Slug: req.Slug, Plan: req.Plan, Status: domain.StatusTrial,
				},
			}); err != nil {
				return err
			}
			if err := pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventTrialStarted, TenantID: req.TenantID,
				Subject: req.TenantID.String(), Actor: "iam-system",
				Data: domain.TrialStartedPayload{
					TenantID: req.TenantID, Plan: req.Plan, TrialEndsAt: trialEnds,
				},
			}); err != nil {
				return err
			}
			// Also emit TenantRoleGranted for the owner (§16 A14).
			// LLD I-1: granted_by = owner_user_id itself, since no other
			// admin exists yet — mirror that in the event payload so the
			// ActorID matches tenant_roles.granted_by written above.
			if err := pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventTenantRoleGranted, TenantID: req.TenantID,
				Subject: req.OwnerUserID.String(), Actor: "iam-system",
				Data: domain.TenantRoleGrantedPayload{
					UserID: req.OwnerUserID, TenantID: req.TenantID,
					RoleID: ownerRoleID, RoleName: domain.RoleTenantOwner, ActorID: req.OwnerUserID,
				},
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	s.replayParked(ctx, req.TenantID)
	return created, wasCreated, nil
}

// replayParked applies the events parked for this tenant before it existed
// (EVT-18, CD-50). It runs on every successful I-1 — a replayed I-1 is
// cheap and also retries a replay that failed earlier. A failure never fails
// I-1: the tenant is created, and the parked-events-replay CronJob retries.
func (s *ProvisioningService) replayParked(ctx context.Context, tenantID uuid.UUID) {
	if s.replayer == nil {
		return
	}
	if _, err := s.replayer.ReplayParked(ctx, tenantID); err != nil {
		s.log.WarnContext(ctx, "I-1: replay of parked tenant events failed — the parked-events-replay CronJob will retry",
			"tenant_id", tenantID, "error", err)
	}
}

// SetRealmFields is I-2: RP updates realm_id/realm_type/keycloak_shard
// atomically after dedicated-realm provisioning (TenantConverted flow).
// Routed through the shared TxRunner so unit tests can inject a fake tx.
// Returns ErrTenantNotFound (→ 404) when the id has no tenant row at all.
// Intentionally includes offboarded (deleted_at IS NOT NULL) tenants — RP
// must be able to write realm fields during KC realm cleanup even after O&M
// has soft-deleted the tenant row (§15.5 offboarding sequence).
func (s *ProvisioningService) SetRealmFields(ctx context.Context, tenantID uuid.UUID, realmID string, realmType domain.RealmType, shard string, recordVersion int64) error {
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.UserID = "iam-system"
	g.TenantID = tenantID.String()
	gucCtx := pgcommon.WithGUCSet(ctx, g)
	if err := s.txRunner.RunInTx(gucCtx, func(txCtx context.Context) error {
		return s.tenants.SetRealmFields(txCtx, tenantID, realmID, realmType, shard, recordVersion)
	}); err != nil {
		return err
	}
	// BUG-I2-1: evict cached tenant so I-8 hot-path reads updated realm fields (CACHE-6).
	if s.cache != nil {
		_ = s.cache.Delete(gucCtx, cacheKeyTenant(tenantID), cacheKeyLocale(tenantID))
	}
	return nil
}

// SetMembershipStatus is I-4: Event Consumer updates lifecycle status.
func (s *ProvisioningService) SetMembershipStatus(ctx context.Context, tenantID, userID uuid.UUID, status domain.MembershipStatus, expectedVersion int64) (*domain.TenantMembership, error) {
	// GAP-AUTH-2: validate status against the allowed set before hitting DB.
	// Without this, an invalid value like "unknown" returns a raw pgconn 500
	// instead of a clean 400 validation_error.
	// I-4 carries Keycloak enable/disable only. 'left' is refused: a removal
	// must go through I-5 or P-8, which cascade tenant_roles/dept_memberships,
	// emit MembershipRevoked and re-check owners and seats. A bare status flip
	// to 'left' would leave the user's role grants live, and an I-3 re-add
	// (which reactivates a 'left' row, TM-1) would silently restore them.
	switch status {
	case domain.MembershipActive, domain.MembershipSuspended:
	case domain.MembershipLeft:
		return nil, domain.NewError(domain.ErrValidation, "status must be one of active, suspended (remove a member with I-5)")
	default:
		return nil, domain.NewError(domain.ErrValidation, "status must be one of active, suspended")
	}
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.UserID = "iam-system"
	g.TenantID = tenantID.String()
	gucCtx := pgcommon.WithGUCSet(ctx, g)
	var mem *domain.TenantMembership
	var err error
	escalated := false
	if status == domain.MembershipSuspended && s.txRunner != nil && s.roles != nil {
		// DEC-2 / TM-12: Keycloak disabling the last active tenant_owner cannot
		// be refused (the IdP already disabled the user), so complete and
		// escalate exactly as I-5 does: lock the tenant row (BUG-6/TM-13, same
		// lock order as I-5, P-7 and P-8), suspend, then recount active owners
		// and set ownerless_since in the same tx.
		ownerRID := s.ownerRoleID(ctx, tenantID)
		err = s.txRunner.RunInTx(gucCtx, func(txCtx context.Context) error {
			escalated = false
			if s.tenants != nil {
				if lerr := s.tenants.LockByID(txCtx, tenantID); lerr != nil && !errors.Is(lerr, domain.ErrTenantNotFound) {
					return lerr
				}
			}
			// Escalate only on a real active→suspended transition of an owner.
			wasActiveOwner := false
			prev, ferr := s.memberships.FindByUserID(txCtx, tenantID, userID)
			switch {
			case ferr == nil && prev.Status == domain.MembershipActive:
				trs, rerr := s.roles.ListByUser(txCtx, tenantID, userID)
				if rerr != nil {
					return rerr
				}
				for _, tr := range trs {
					// ADR-0009: role_code column was dropped; RoleName is always "" from
					// the DB scan. Use role UUID comparison when ownerRID is known;
					// fall back to name comparison only when catalog is unavailable
					// (ownerRID == uuid.Nil) so old behaviour is preserved on outage.
					if (ownerRID != uuid.Nil && tr.RoleID == ownerRID) ||
						(ownerRID == uuid.Nil && tr.RoleName == domain.RoleTenantOwner) {
						wasActiveOwner = true
						break
					}
				}
			case ferr != nil && !errors.Is(ferr, domain.ErrMemberNotFound):
				return ferr
			}
			m, serr := s.memberships.SetStatus(txCtx, tenantID, userID, status, expectedVersion)
			if serr != nil {
				return serr
			}
			mem = m
			if wasActiveOwner && s.tenants != nil {
				ownerRemaining, cerr := s.roles.CountActiveOwnersActive(txCtx, tenantID, ownerRID)
				if cerr != nil {
					return cerr
				}
				if ownerRemaining == 0 {
					flipped, merr := s.tenants.MarkOwnerlessIfUnset(txCtx, tenantID)
					if merr != nil {
						return merr
					}
					escalated = flipped
				}
			}
			return nil
		})
	} else {
		mem, err = s.memberships.SetStatus(gucCtx, tenantID, userID, status, expectedVersion)
	}
	if err != nil {
		return nil, err
	}
	// CACHE-7: evict per-user and list caches so I-8 hot path does not serve
	// stale membership status after a KC lifecycle event (e.g. suspended user
	// still appearing active to AuthZ Enrichment).
	if s.cache != nil {
		if err := s.cache.Delete(gucCtx,
			cacheKeyMemberships(tenantID, userID),
			cacheKeyMembers(tenantID, 50),
			cacheKeyRoster(tenantID),
		); err != nil {
			s.log.WarnContext(gucCtx, "SetMembershipStatus: cache eviction failed — I-8 may serve stale status until TTL expiry",
				"tenant_id", tenantID, "user_id", userID, "error", err)
		}
	}
	// Counted and logged after commit, like I-5: only when this call flipped
	// ownerless_since.
	if escalated {
		if metrics.TenantOwnerlessEscalated != nil {
			metrics.TenantOwnerlessEscalated.WithLabelValues("user_suspended").Inc()
		}
		s.log.ErrorContext(ctx, "tenant_ownerless_escalation",
			"tenant_id", tenantID.String(),
			"suspended_user_id", userID.String(),
			"reason", "last_active_owner_suspended",
		)
	}
	return mem, nil
}

// DeleteMember is I-5: full cascade on Keycloak USER_DELETE. Soft-deletes
// tenant_memberships + cascades tenant_roles, dept_memberships. Sets
// ownerless_since if we just removed the last active tenant_owner
// (TM-12/T-13). Emits MembershipRevoked atomically (ADR-0008 §6.4 — the
// delegation and tender-ACL cascades this used to run inline moved to the
// Delegation Service's and Tender-ACL Service's own async consumers, both
// subscribed to this one shared event, LLD §15.2.2).
func (s *ProvisioningService) DeleteMember(ctx context.Context, tenantID, userID uuid.UUID) error {
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.UserID = "iam-system"
	g.TenantID = tenantID.String()
	gucCtx := pgcommon.WithGUCSet(ctx, g)

	ownerRID := s.ownerRoleID(ctx, tenantID)
	escalated := false
	err := s.txRunner.RunInTx(gucCtx, func(txCtx context.Context) error {
		escalated = false
		// BUG-6, TM-13: serialize on the tenant row before reading the owner
		// set, so two concurrent removals of the last two owners cannot each
		// count "one owner left" and both skip ownerless_since (TM-12).
		if s.tenants != nil {
			if err := s.tenants.LockByID(txCtx, tenantID); err != nil {
				// TM-12: a USER_DELETE for a tenant that is already offboarded
				// or hard-deleted is an idempotent no-op, never a 404 retry loop.
				if errors.Is(err, domain.ErrTenantNotFound) {
					return nil
				}
				return err
			}
		}
		// Look up membership (need expected version for soft delete).
		mem, err := s.memberships.FindByUserID(txCtx, tenantID, userID)
		if err != nil {
			// TM-12 idempotency: member already deleted, or already removed by
			// P-8 (status='left', which FindByUserID does not return). Return
			// success so KC webhook retries are safe no-ops — but for a P-8
			// 'left' row the identity is now gone, so stamp deleted_at
			// (§15.2.2; P-8 already cascaded and emitted MembershipRevoked).
			if errors.Is(err, domain.ErrMemberNotFound) {
				if eraser, ok := s.memberships.(port.LeftMembershipEraser); ok {
					return eraser.MarkLeftMembershipDeleted(txCtx, tenantID, userID)
				}
				return nil
			}
			return err
		}
		// Check whether this user is the last active tenant_owner BEFORE
		// cascading revokes.
		wasOwner := false
		trs, err := s.roles.ListByUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		for _, tr := range trs {
			// ADR-0009: role_code column was dropped; RoleName is always "" from
			// the DB scan. Use role UUID comparison when ownerRID is known;
			// fall back to name comparison only when catalog is unavailable
			// (ownerRID == uuid.Nil) so old behaviour is preserved on outage.
			if (ownerRID != uuid.Nil && tr.RoleID == ownerRID) ||
				(ownerRID == uuid.Nil && tr.RoleName == domain.RoleTenantOwner) {
				wasOwner = true
				break
			}
		}

		pub, _ := port.EventPublisherFromContext(txCtx)

		// Cascade 1: revoke all elevated roles.
		revokedRoles, err := s.roles.SoftDeleteAllForUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		for _, r := range revokedRoles {
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type: domain.EventTenantRoleRevoked, TenantID: tenantID,
					Subject: userID.String(), Actor: "iam-system",
					Data: domain.TenantRoleRevokedPayload{
						UserID: userID, TenantID: tenantID, RoleID: r.RoleID, RoleName: r.RoleName, ActorID: uuid.Nil,
					},
				}); err != nil {
					return err
				}
			}
		}

		// Cascade 2: soft-delete dept memberships.
		revokedDepts, err := s.deptMems.SoftDeleteAllForUser(txCtx, tenantID, userID)
		if err != nil {
			return err
		}
		for _, d := range revokedDepts {
			if pub != nil {
				if err := pub.Enqueue(txCtx, &domain.DomainEvent{
					Type: domain.EventDepartmentMembershipRevoked, TenantID: tenantID,
					Subject: userID.String(), Actor: "iam-system",
					Data: domain.DepartmentMembershipRevokedPayload{
						UserID: userID, TenantID: tenantID, DepartmentID: d.DepartmentID,
					},
				}); err != nil {
					return err
				}
			}
		}

		// Cascade 3 (ADR-0008 §6.4): the delegation and tender-ACL cascades
		// that used to run inline here (s.delegations.SoftDeleteForUser +
		// per-row DelegationEnded{delegate_removed}; s.acls.
		// SoftDeleteForUser) moved to the Delegation Service's and
		// Tender-ACL Service's own async consumers, both of which subscribe
		// to this single shared MembershipRevoked emission (LLD §15.2.2,
		// mirroring MembershipService.RemoveUser's identical emission) and
		// run their own cascades.
		if pub != nil {
			if err := pub.Enqueue(txCtx, &domain.DomainEvent{
				Type: domain.EventMembershipRevoked, TenantID: tenantID,
				Subject: userID.String(), Actor: "iam-system",
				Data: domain.MembershipRevokedPayload{
					TenantID: tenantID, UserID: userID, ActorID: domain.SystemActorID,
				},
			}); err != nil {
				return err
			}
		}

		// Membership itself.
		if err := s.memberships.SoftDelete(txCtx, tenantID, userID, mem.RecordVersion); err != nil {
			return err
		}

		// TM-12: if we just removed the last active owner, set
		// ownerless_since. LLD §11.4 / TM-12 line 3807: fire an event-time
		// counter + ERROR log so on-call is paged the moment escalation
		// triggers, without waiting for the periodic ownerless-scanner gauge.
		// BUG-9: count only owners whose membership is active; a suspended
		// owner left behind does not stop the escalation.
		if wasOwner {
			ownerRemaining, err := s.roles.CountActiveOwnersActive(txCtx, tenantID, ownerRID)
			if err != nil {
				return err
			}
			if ownerRemaining == 0 {
				flipped, err := s.tenants.MarkOwnerlessIfUnset(txCtx, tenantID)
				if err != nil {
					return err
				}
				// Only page if this call actually flipped the flag (idempotent
				// re-removals must not double-alert).
				escalated = flipped
			}
		}
		return nil
	})
	// CACHE-8: evict the removed user's I-8 projection and the list caches
	// after commit, so AuthZ Enrichment and eligibility readers stop seeing
	// the deleted membership. Also runs on the idempotent already-deleted
	// path — harmless, and clears any entry a prior attempt left behind.
	if err == nil && s.cache != nil {
		_ = s.cache.Delete(gucCtx,
			cacheKeyMemberships(tenantID, userID),
			cacheKeyMembers(tenantID, 50),
			cacheKeyRoster(tenantID),
			cacheKeySeatUsage(tenantID),
		)
	}
	// Counted and logged after commit: a rolled-back or retried attempt
	// must not page.
	if err == nil && escalated {
		if metrics.TenantOwnerlessEscalated != nil {
			metrics.TenantOwnerlessEscalated.WithLabelValues("user_removed").Inc()
		}
		s.log.ErrorContext(ctx, "tenant_ownerless_escalation",
			"tenant_id", tenantID.String(),
			"removed_user_id", userID.String(),
			"reason", "last_active_owner_removed",
		)
	}
	return err
}

// CheckTrialEligibility is CR-4: the Signup BFF's pre-signup gate (step E).
// Returns ErrTrialAlreadyUsed when email_hash is already in trial_signup_ledger.
// Returns nil (eligible) when the hash is absent or trialLedger is not wired.
func (s *ProvisioningService) CheckTrialEligibility(ctx context.Context, emailHash string) error {
	emailHash, err := NormalizeEmailHash(emailHash)
	if err != nil {
		return err
	}
	if s.trialLedger == nil {
		return nil
	}
	exists, err := s.trialLedger.ExistsEmailHash(ctx, emailHash)
	if err != nil {
		return err
	}
	if exists {
		return domain.NewError(domain.ErrTrialAlreadyUsed, "this email address has already been used for a trial")
	}
	return nil
}

// ── validation helpers (GAP-I1-3/I1-4/I1-5) ──────────────────────────────

var slugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,61}[a-z0-9])?$`)

// isValidSlug enforces DNS-label rules: lowercase alphanumeric + hyphens,
// 3–63 chars, no leading/trailing hyphens.
func isValidSlug(s string) bool {
	return len(s) >= 3 && len(s) <= 63 && slugRe.MatchString(s)
}

var localeRe = regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)

// isValidLocale does a lightweight BCP-47 structural check.
func isValidLocale(s string) bool {
	return localeRe.MatchString(s)
}
