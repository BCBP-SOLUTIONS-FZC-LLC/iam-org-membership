# Request Flows, Concurrency & GDPR

## 8.1 Tenant Provisioning — Trial Signup

Signup BFF → `POST /internal/tenants` (I-1). One `RunInTx`:
1. `INSERT tenants ON CONFLICT DO NOTHING`
2. `INSERT tenant_departments` for 5 system departments
3. `INSERT dept_role_labels` for 3 default role labels (preparator/reviewer/approver)
4. `INSERT tenant_memberships` (owner, `status='active'`)
5. `INSERT tenant_roles` (owner, `tenant_membership_id=<owner membership id>`, `role_id=<tenant_owner Catalog role UUID>`, `granted_by=owner_user_id`) — I1-3, TM-8, TR-8
6. `outbox.Enqueue(TenantCreated)` + `outbox.Enqueue(TrialStarted)`
7. COMMIT

**Provisioning backstop (BFF-2, LLD rev 2.33).** RP-1/RP-2 run first and emit `TenantIdentityProvisioned` from RP's outbox once the admin's Keycloak user exists. If the BFF's I-1 never succeeds (retries exhausted, pod restart, Valkey loss, tab closed), the `tenant-orgm-q` consumer runs this same I-1 flow from the event payload — no tenant row → create; row exists → no-op. I-1's `ON CONFLICT (id) DO NOTHING` makes the BFF and the backstop race safely (first writer decides slug/name/plan, so the BFF must send I-1 exactly what it sent RP). RP's other events for the new tenant may arrive first: EVT-17 retries them until the tenant exists.

Returns `201 {tenant_id}`. Outbox runner publishes both events to `iam.tenant.events`.

## 8.1b Direct-Paid Signup (F11, RP↔O&M alignment review)

**Event ordering (CD-50, EVT-18, LLD rev 2.41).** The Signup BFF calls RP-2 *before* I-1, and RP-2 emits `TenantRealmReady`, `DirectPaidSignup` and `TenantConverted(direct_signup=true)` on the unordered `iam.tenant.events` during that call, so they normally reach `tenant-orgm-q` before the row exists. The consumer parks them in `pending_tenant_events` (under the tenant's provisioning advisory lock, re-checking the row first) and acknowledges them. I-1 takes the same lock inside its transaction and, after commit, replays them in `occurred_at` order through the normal projection — so the tenant leaves I-1 already `active`, on its paid plan, in its dedicated realm. The `parked-events-replay` CronJob (`*/5`) backstops a replay I-1 didn't run. Before rev 2.41 these were retried (EVT-17) and went to the DLQ after ~2 minutes if I-1 hadn't run yet.

Identical to §8.1 — I-1 has no plan-conditional branch; every tenant is created trial-shaped (`status='trial'`, shared realm, computed `trial_ends_at`) regardless of the requested `plan`. There is no distinct direct-paid creation path. A tenant later determined to be direct-paid is settled by a consumed `DirectPaidSignup{plan}` event on `tenant-orgm-q`:
```
RunInTx: UPDATE tenants SET status='active', subscription_started_at=now(), plan=$plan, suspension_source=NULL
         WHERE id=$1
```
Byte-for-byte the same projection as §8.2's `TenantConverted` handler — `DirectPaidSignup` and `TenantConverted` differ only in event *name* (audit signal for "converted from trial" vs "never really trialed"), not in mechanism. RP's own realm-provisioning sequencing relative to this settle event is not confirmed on O&M's side — O&M's handler reads only `{plan}` and never branches on realm state.

## 8.2 Trial → Paid Conversion

Realm Provisioner emits `TenantConverted` on `iam.tenant.events`. O&M consumes via `tenant-orgm-q`:
```
RunInTx: UPDATE tenants SET status='active', subscription_started_at=now(), plan='starter'
         WHERE id=$1 AND record_version=$2
```
`feature_flags` untouched (T-9). No `plan_quotas` write (§16 A26 out of scope). Evict `om:tenant:{id}`, `om:locale:{id}`. AuthZ Enrichment independently consumes the same event to refresh its own plan-flag cache.

## 8.3 AuthZ Enrichment Hot Path (I-8)

```
Envoy → AuthZ.CheckRequest
  → AuthZ.Valkey GET ae:ctx:{tenant}:{user}
    hit → return
    miss → O&M I-8
      → O&M.Valkey GET om:memberships:{tenant}:{user}
        hit → return
        miss → AuthZService.readFromDB (port.AuthZRepository) → SET om:memberships:{tenant}:{user} TTL=300s±jitter
      → AuthZ.SET ae:ctx:{tenant}:{user} TTL=60s
  → OKResponse {x-tenant-id, x-user-id, x-tenant-roles, x-plan, ...}
```

SLO: 15 ms p99 cache hit, 30 ms p99 cache miss. Derived `member` role always injected at projection layer.

**Layering (Clean-Architecture split, landed alongside I-16):** `AuthZService` (`internal/core/service/authz_service.go`) depends only on `port.AuthZRepository` — never `*pgcommon.Pool` directly. The query itself lives in `internal/adapter/outbound/postgres/authz_repository.go`'s `FindMembershipProjection`, one transaction running three scoped queries against `(tenant_id, user_id)` — `tenant_memberships JOIN tenants`, then `tenant_roles`, then `dept_memberships` — not a single `array_agg`-based four-table join statement. `AuthZService.readFromDB` composes the response on top: TR-7's derived `member` role prepended to the raw role set, department codes filled in from the `om:departments` catalog cache, PLAN-6's feature-flag merge. This split makes I-8's business logic unit-testable against a hand-written fake repository, with the real join verified separately against Postgres in `test/postgres`.

## 8.4 User Added to Department (P-10 upsert)

```
Validate: user has active tenant_membership (DM-2) and dept active for tenant (D-5/TD-6)
RunInTx: SELECT current dept_membership (incl. soft-deleted) then UPSERT SET role_level, deleted_at=NULL
  Event selection (state-dependent):
    new membership OR reactivated (prior deleted_at NOT NULL) → DepartmentMembershipGranted
    existing active + role_level changed → DepartmentMembershipLevelChanged {previous_level, new_level}
    existing active + role_level unchanged → NO EVENT (TRG-3 no-op, no record_version bump)
COMMIT → DEL om:memberships:{tenant}:{user}, om:dept_members:{tenant}:{dept}
```

## 8.5 SAML Group Assertion → JIT

Event Consumer → `POST /internal/tenants/:id/dept-memberships` (I-10) with `{user_id, groups[]}`.

Resolution (ADR-0007 Wave 2 — no longer a local join; `group_dept_mappings`/
`group_dept_role_mappings`/`group_tenant_role_mappings` now live in Group
Mapping Service):
```
MGET om:grm:{tenant}, om:gdm:{tenant}, om:gtrm:{tenant}
  all 3 hit → use cached resolution
  any miss → GroupMappingClient.ResolveGroups(tenant, groups[]) [GM-I1, mesh-only]
    success → SET om:grm/gdm/gtrm TTL=600s + om:*:stale TTL=24h, use resolution
    failure → MGET om:grm:stale/gdm:stale/gtrm:stale
      all 3 hit → use stale resolution (tagged distinctly for observability)
      miss → fail OPEN: empty resolution, I-10 still returns 200 (never fail the SAML login)
RunInTx:
  For each resolved (dept, role_level) → UPSERT dept_memberships (same rule as §8.4)
  For each resolved role_id → INSERT tenant_roles ON CONFLICT DO NOTHING (GTRM-4, additive-only)
    (granted_by = iam-system)
COMMIT → DEL om:memberships, DEL om:dept_members per affected dept
```

**Additive-only rule (GTRM-4):** JIT **never revokes** — a group no longer including a previously-granted role does NOT remove the grant. Revocation is explicit admin action only (P-28). Mirrors DM-1/SEAT-3/DEL-5's passive-trigger philosophy.

## 8.6 Delegation — Moved to Delegation Service

The full OOO delegation lifecycle previously documented in this section and §8.7 — create with User Profile availability coordination, the 5-minute expiry sweep, the `delegation-review` CronJob's review-window nudges, and P-32/P-33 extend/reassign — no longer exists in this repo. It moved in its entirety to the standalone **Delegation Service** (`iam-delegation`, ADR-0008), along with the `delegations` table (+ its two ENUMs) and `tenants.delegation_max_duration_days`/`delegation_review_window_days`. The `port.UserProfileClient`/`userprofile` outbound adapter that this flow used is also gone — it became dead code (zero remaining call sites) once the coordination flow left, and has been deleted (LLD §16 OQ-5). See the Delegation Service's own LLD for its equivalent flow documentation.

**Core's only remaining delegation touchpoints** are both synchronous, read-only, and off the I-8 hot path:
1. The delegate-impact gate on user removal (§8.8) via `port.WorkflowClient` — this talks to the **Workflow** Service, not Delegation, and is completely unaffected by the decomposition.
2. The department-scope precision lookup on the admin dept-membership Assign/Remove path (§8.8.4) via `port.DelegationCheckClient` → `GET {DELEGATION_BASE_URL}/internal/delegations/dept-delegate`, which replaces the local `delegations` table lookup Core lost. On a Delegation Service outage, a removal (P-11) degrades to tenant-wide impact scoping (still correct, less precise) and a demotion (P-10) proceeds ungated — never a hard failure.

## 8.7 (removed — see §8.6)

Delegation expiry and the review-window flow formerly documented here moved to the Delegation Service along with the rest of the delegation lifecycle.

## 8.8 User Removal — Delegate-Impact Resolution (resolves §16 C2)

**Problem:** removing a user could strand active workflows routed to them as delegate.

**Solution:** synchronous `port.WorkflowClient.GetDelegateImpact` pre-check before removal cascade. If `active_workflows > 0`, refuse `409 workflow_resolution_required`. Admin resolves via P-26.

### 8.8.1 `port.WorkflowClient`

```go
type WorkflowClient interface {
    GetDelegateImpact(ctx, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (DelegateImpact, error)
    ReassignDelegate(ctx, tenantID, oldDelegateID, newDelegateID uuid.UUID, delegationID *uuid.UUID) (ReassignResult, error)
    CancelByDelegate(ctx, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (CancelResult, error)
}
```

**Request shape (§16 A12 confirmed with Workflow Service):**
- `GET /internal/workflows/delegate-impact?tenant_id=&delegate_user_id=&delegation_id=` — query params, NOT JSON body on GET.
- `POST /internal/workflows/reassign-delegate` — body `{tenant_id, old_delegate_id, new_delegate_id, delegation_id?}`.
- `POST /internal/workflows/cancel-by-delegate` — body `{tenant_id, delegate_user_id, delegation_id?}`.

`delegation_id`: nil = tenant-wide (§8.8 full removal); non-nil = scoped to that specific delegation (§8.8.4 dept-level). Workflow Service already tags task assignments `reason="delegation:<id>"`.

HTTP adapter: `adapter/outbound/workflow/http_client.go`, `httpx.NewClient(timeout)` for W3C trace propagation (`otelhttp`-wrapped transport, not a local `propagateTraceparent` helper and not `gincommon.PropagateHeaders` — every outbound client in this repo follows the same pattern), `WORKFLOW_SERVICE_TIMEOUT_MS` (default 3000).

### 8.8.2 DELETE Pre-check

```
DELETE /tenants/:id/members/:user_id (P-8) OR /internal/tenants/:id/members/:user_id (I-5)
  → P-8 only: target ∋ tenant_owner/tenant_admin and caller ∌ tenant_owner → 403 insufficient_role
      (rev 2.58, HLD §6.4; re-checked under the TM-13 lock)
  → WorkflowClient.GetDelegateImpact(tenant, user, delegation_id=nil)
      5xx/timeout → 503 workflow_service_unavailable (no DB write, WFI-8)
      active_workflows > 0 → 409 workflow_resolution_required
        body: {active_workflows, delegate_user_id, workflow_ids[], allowed_actions: [replace_delegate, stop_workflows]}
        iam_org_membership_delegate_removal_blocked_total{scope=tenant_removal}++
        NO membership/delegation change, NO event (WFI-3)
      active_workflows == 0 → proceed to existing §15.2.2 cascade
```

### 8.8.3 P-26 Resolution Endpoint

`POST /tenants/:id/users/:user_id/removal-resolution {action, replacement_user_id?}`

**action=`replace_delegate`:**
1. Pre-validate `replacement_user_id` is active member same-tenant → else `422 invalid_replacement` (WFI-5) **before** any Workflow call.
2. `WorkflowClient.ReassignDelegate(tenant, oldDelegateID=userID, newDelegateID=replacementID)` → `iam_org_membership_delegate_reassignment_total++`.
3. Re-invoke `GetDelegateImpact` for race-safety re-check (WFI-6). If still `> 0` (a new workflow attached concurrently) → `409 workflow_resolution_required` again — admin resubmits.
4. Apply the §15.2.2 removal cascade.

**action=`stop_workflows`:**
1. `WorkflowClient.CancelByDelegate(tenant, userID)` → `iam_delegate_workflow_cancel_total++`.
2. Re-check + cascade as above.

**On cascade:** Core no longer owns a `delegations` table or a delegation-specific event. It emits a single `MembershipRevoked{tenant_id, user_id, actor_id}` (LLD §15.2.2, unconditional — not gated on whether the user held any delegation rows), consumed asynchronously by the Delegation Service (which ends this user's delegation rows, including any where they were delegate), the Tender-ACL Service (which soft-deletes their ACL overlay rows), and AuthZ Enrichment (which evicts the user's `om:memberships` cache entry, `membership-authz-q` filter policy, LLD §7.3.2). See §8.8's cascade step and §15.2 for the full event.

### 8.8.4 Department-Level Extension (P-10 decrease / P-11)

Same gate, now backed by the Delegation Service's dept-delegate lookup instead of a local `delegations` table query (ADR-0008 §6.4 — Core lost that table):
- **Pre-filter:** `port.DelegationCheckClient.DeptDelegate(tenant, user, dept)` → `GET {DELEGATION_BASE_URL}/internal/delegations/dept-delegate` returns the id of the active `scope='department'` delegation where this user is delegate for `(user, dept)`, or none. On a Delegation Service error/timeout this degrades to a nil id (`deptDelegateOrDegrade`) rather than failing the request — Assign/Remove is never blocked by this dependency.
- **P-10 promotion or unchanged** → check is **skipped entirely** (WFI-12, mock `AssertNotCalled`).
- **P-10 decrease** → if the pre-filter yields no id (none found, or degraded on outage) → proceed unchanged, `WorkflowClient.GetDelegateImpact` is not called. If it yields an id → `WorkflowClient.GetDelegateImpact(tenant, user, delegation_id=<id>)`.
- **P-11** → always calls `WorkflowClient.GetDelegateImpact(tenant, user, delegation_id)` with whatever the pre-filter returned — a specific id, or nil (which the Workflow Service's contract treats as tenant-wide, §8.8.1 — still correct, less precise, never a hard failure).
- `active_workflows > 0` → `409 workflow_resolution_required` (`scope=dept_demotion`/`dept_removal`; the demotion gate's Delegation and Workflow calls run before the write transaction).
- `scope='all'` delegations remain outside this dept-scoped pre-filter (WFI-10) — they still gate full removal (§8.8), not dept demotion.

### 8.8.5 Suspension Advisory (§16 C3, WFI-13, fail-open)

P-7 suspend or reactivate of a member holding `tenant_owner`/`tenant_admin` requires a `tenant_owner` caller (`403 insufficient_role`, rev 2.58, HLD §6.4); a non-owner caller's check is re-run under the TM-13 tenant lock, which P-28 also takes when changing an admin role.

P-7 suspend calls `GetDelegateImpact` **best-effort**:
- Suspend **still commits** regardless of Workflow response (fail-open — never blocks a security-relevant suspend).
- Response includes `delegate_impact.active_workflows` (or `checked:false` if RP 5xx).
- No `409` ever returned.
- Delegation row **untouched** (frozen, not ended — M-1 suspension freezes state).
- `iam_org_membership_delegate_suspend_impact_total` metric + `delegate_suspend_impact` INFO log if `active_workflows > 0`.
- P-7 **reactivate** (`suspended → active`) never calls `GetDelegateImpact`.

## 8.10 Two-Step Invite → Accept (§16 A11)

```
Admin → POST /tenants/:id/members {email, full_name, initial_tenant_roles, initial_dept_mappings} (P-6)
  Owner gate: initial_tenant_roles ∋ tenant_owner/tenant_admin and caller ∌ tenant_owner → 403 insufficient_role (rev 2.58, HLD §6.4)
  Pre-flight:
    active member for this email? → 409 member_already_exists
    pending invite for this email? → 409 invitation_already_exists (PI-1)
    per-email cooldown active? → 429 reinvite_too_soon (PI-11, iam_org_membership_invite_throttled_total{cooldown})
    per-tenant hourly ceiling? → 429 invite_rate_limited (PI-12)

  RealmProvisioner.CreateInvitedUser(tenantID, {email, full_name, required_actions:[VERIFY_EMAIL, UPDATE_PASSWORD, CONFIGURE_TOTP?]})
    -- required_actions computed here from initial_tenant_roles/initial_dept_mappings, sent verbatim (RP-5, F5 resolved)
    -- Idempotency-Key header REQUIRED by RP-5 (RequireIdempotencyKey, 400 missing_idempotency_key otherwise) --
    -- derived deterministically as sha256(tenant_id:email), prefixed "invite-", so a network-level retry of the
    -- same invite reuses RP's stored result instead of risking a second Keycloak user create. Found missing
    -- (never sent at all) and fixed this pass -- every real invite failed once REALM_PROVISIONER_BASE_URL was set.
    5xx/timeout → 503 realm_provisioner_unavailable (retryable)
    → keycloak_user_id

  RunInTx: SELECT tenants.licensed_seats FOR UPDATE + count active + pending
    over-cap? → COMMIT a revoked row (keycloak_user_id, kc_cleanup_pending=true) for durability
                → 409 seat_limit_reached (SEAT-1), reconciler deletes KC user (PI-9)
    else → INSERT pending_invitations (status=pending, expires_at=now()+INVITATION_EXPIRY_DAYS, keycloak_user_id)
           + invitation.created audit entry → pending_audit_entries (same tx, after the SEAT-1 re-check;
             none on the over-cap branch)
  COMMIT → 202 {invitation_id, status, expires_at}

Keycloak: user clicks link → verify email, set password, enroll MFA
Keycloak → Event Consumer: REGISTER + VERIFY_EMAIL + UPDATE_PASSWORD webhook
Event Consumer → POST /internal/tenants/:id/members {user_id, email} (I-3)
  RunInTx: match pending row FOR UPDATE (idx_pi_keycloak_user)
    → UPDATE pending_invitations SET status=accepted, accepted_at=now()
    → INSERT tenant_memberships (active) — the member grant itself (TR-7, no member row)
    → INSERT initial_tenant_roles (elevated only — TenantRoleGranted per row)
    → INSERT initial_dept_mappings (DepartmentMembershipGranted per row)
  COMMIT → DEL om:memberships, om:members, om:seat_usage
  Outbox → SNS: TenantRoleGranted + DepartmentMembershipGranted → iam.membership.events
```

**Seat-hold coupling (T-8/SEAT-1):** `INVITATION_EXPIRY_DAYS = 7` must equal Keycloak invite action-token lifespan (HLD §8.2.2's 7-day link) — divergence would either strand a seat past a dead link or free a seat while the link still works.

**Revoke/expiry (PI-5/PI-6):** P-31 revoke → `status=revoked` AND `kc_cleanup_pending=true` AND the `invitation.revoked` audit entry in **one transaction**; `invitation-expiry` CronJob past `expires_at` → same, with one `invitation.expired` entry per invitation (`ExpireOverdue` `RETURNING id, tenant_id, expires_at`, `RecordBatch` in the same sysPool tx via `jobs.Context.SysTxRunner`). `ExpireOverdue` locks candidates `FOR UPDATE SKIP LOCKED` and re-checks `status = 'pending'` in the outer `WHERE`, so a revoke/accept committing mid-sweep is never overwritten or audited as expired. Both trigger the `invitation-kc-cleanup` reconciler (PI-9) which idempotently calls `RealmProvisioner.DeleteUser`. There is no monthly hard-delete job for terminal `pending_invitations` rows in this repo — no `invitation-cleanup` CronJob exists (see §15.7); terminal rows persist until tenant offboarding cascade or an explicit GDPR erasure-by-email (§15.8).

**Audit entries (AL-5, platform-audit outbox mode, LLD rev 2.50).** `port.AuditRecorder` is injected into the tx ctx by `postgres.TxRunner.WithAuditRecorder` (like `EventPublisher`), so each entry is written to `pending_audit_entries` in the business transaction — it exists iff the change committed (PA-INV-3) — and the `auditoutbox.Runner` in `cmd/server` (sysPool) delivers it at-least-once; an Audit Log outage never fails the request or the CronJob (AUDIT-CALLER-1). Types: `config.tenant_setting.changed` (P-2, key `config.tenant_setting.changed:<tenant>:<record_version after update>`, `OccurredAt` = row `updated_at`; a no-op PATCH — `record_version` unchanged, TRG-3 — is not audited; also O-4 feature-flag changes, same key format, metadata `feature_flags.<key>` = `{change: created|enabled|disabled|modified|removed, old, new}` for changed flags only, LLD rev 2.51), `invitation.created` (P-6), `invitation.revoked` (P-31), `invitation.expired` (`OccurredAt` = `expires_at`); invitation keys are `<type>:<tenant>:<invitation>`. Actor: the user's IdP sub, or `iam_system` with id `00000000-0000-0000-0000-0000000000a1` (CronJob, no caller). Entries carry ids only, never the invitee's email or name; P-2/O-4/P-6/P-31 entries also carry the client IP and user agent (§15.8).

## 8.11 MFA Reset (P-34, §16 OQ-8/F6)

RP confirmed (HLD §8.2.6) this is O&M-initiated — same class as invite (P-6) / remove (P-8):

```text
POST /tenants/:id/members/:user_id/reset-mfa (requireTenantAdmin: tenant_admin/tenant_owner)
  FindByUserID(tenant_id, user_id) → 404 member_not_found; 422 member_not_active if not active
  RealmProvisionerClient.ResetMFA(tenant_id, keycloak_user_id)  -- RP-9, synchronous, FAIL-CLOSED
    → error: 503 realm_provisioner_unavailable, nothing recorded, no reconciler (unlike RevokeUserSessions/AUTH-8's best-effort posture)
  RunInTx: outbox.Enqueue(MFAReset{tenant_id, user_id, actor_id})  -- sole audit record (Audit Log catch-all)
  → 204 No Content
```

Actor's-own-MFA-step-up (also part of RP's confirmed flow) is a gateway/AuthZ Enrichment routing concern, not enforced in this service's code — `pkg/requestctx` carries no actor-MFA-freshness claim (mirrors AUTH-7's "gateway enforces, O&M configures" split for other layers).

## 8.12 Subscription-Lapse Bulk Read (I-16, §16 OQ-9/RP-C3)

RP-C3 (RP's own lapse sweep) needs `cancelled_at` to know when a tenant's grace period elapses; O&M never pushes it, so RP polls instead:

```text
GET /internal/subscription-lapses  -- cross-tenant by design; RP sends a sentinel
                                    -- x-tenant-id: 00000000-0000-0000-0000-000000000000
                                    -- (never read by this handler) rather than omitting
                                    -- the header entirely -- platform-gincommon's shared
                                    -- RequireAuth middleware requires x-tenant-id on every
                                    -- /api/v1 route, unconditionally, with no per-route
                                    -- opt-out, so a genuinely absent header 401s before
                                    -- this handler ever runs (found + fixed on RP's side
                                    -- this pass -- every real poll 401'd until then)
  ListSubscriptionLapses(SUBSCRIPTION_GRACE_DAYS)  -- against sysPool (BYPASSRLS), NOT the RLS-scoped app pool
    SELECT ... FROM tenants WHERE status='cancelled' AND cancelled_at <= now() - grace_days
  → 200 {tenants: [{tenant_id, realm_id, realm_type, cancelled_at}, ...]}  -- [] is a normal response
```

Deliberately **pull, not push** — unlike RP-4's resolution for trial-expiry (§8.1b's sibling case), a cancellation is reversible (`TenantReactivated` before grace elapses), so a push/event model would force RP to also consume and reconcile an "un-cancel" signal against its own local state. Pull sidesteps that: O&M's `tenants` row is already the source of truth. Self-idempotent — once RP suspends a tenant (emitting `TenantSuspended`), it drops off the next poll on its own.

## 8.13 Internal Tenant Resolution (IAPI-6)

`/api/v1/internal/tenants/:id/*` (I-2..5, I-9..11, I-13..15, I-17..19):

```
RequireAuth → ContextMiddleware → GUCBridge (app.tenant_id = x-tenant-id)
  → RequireInternalCaller (iam-system all; commercial-system / llm-system / notification-system / ingestion-system / token-issuer-system per-route allow-lists)
  → BindPathTenant
       parse :id                         → 400 VALIDATION_ERROR (invalid_uuid)
       x-tenant-id ≠ path tenant?
         WARN tenant_header_path_mismatch + iam_org_membership_tenant_header_path_mismatch_total
         STRICT_TENANT_PATH_VALIDATION=true → 400 TENANT_MISMATCH, handler not run
       requestctx.WithTenant(ctx, path)  → app.tenant_id = RequestContext.TenantID = path tenant
                                           (user, roles, client IP, user agent unchanged)
  → handler (repositories filter on the path tenant; RLS now agrees)
```

Before IAPI-6, RLS used the header tenant while repositories used the path tenant, so a mismatched header produced a false 404 / `active:false` / `not_member` on reads and an RLS `WITH CHECK` failure (counted as an RLS violation) on writes. It failed closed; no cross-tenant data was returned. I-8 (`/internal/users/:id`, `:id` is a user) binds `?tenant_id=` in its handler; I-1 and I-16 have no path tenant and keep `x-tenant-id`. Tenant-facing `/api/v1/tenants/:id/*` routes are unchanged — the header stays authoritative there (API-2).

**Rollout of strict mode:** ship with `iam.strictTenantPathValidation: false`; watch `sum by (route) (rate(iam_org_membership_tenant_header_path_mismatch_total[1h]))` and the `tenant_header_path_mismatch` logs in each environment; fix any caller that appears; then enable per environment, dev → staging → prod, once the counter has stayed at zero there. Turning it off again is a config-only rollback.

## 9. Concurrency, Consistency, Failure

### 9.1 Optimistic Locking

```go
tag, err := tx.Exec(ctx,
    "UPDATE tenant_memberships SET status=$1 WHERE id=$2 AND tenant_id=$3 AND record_version=$4",
    newStatus, id, tenantID, expectedVersion,
)
if tag.RowsAffected() == 0 {
    return domain.ErrConflict  // → 409 optimistic_lock_conflict
}
```

Canonical vocabulary: `optimistic_lock_conflict` / `record_version` (API-3, TM-10, §5.5, §17).

### 9.2 Idempotency

- Outbound: UUID v7 `id` in envelope, outbox claim lease (`OUTBOX_CLAIM_LEASE_DURATION`) prevents two replicas publishing one record; delivery is at-least-once, deduplicated by each consumer.
- Outbound ordering: events with a subject are enqueued via `outbox.EnqueueOrdered` keyed `<tenant_id>/<subject>`, after `pg_advisory_xact_lock(hashtextextended('outbox-order:<key>', 0))` in the same transaction, so writers for one key never interleave and one user's events publish in commit order (an opposite-order lock deadlock is retried as 40P01). SNS/SQS delivery is not ordered end to end — consumers keep their recency guards (EVT-14 here).
- Inbound (IDEMP-2): `consumer/dedup.go`'s `processOnce` over `port.Inbox` (`postgres.InboxRepository` → platform-events `inbox.Store.Process`) claims `(event_id uuid, consumer)` in `processed_events` as the **first** statement of the transaction that then runs the projection, EVT-14 row lock and relay enqueues; a concurrent duplicate blocks on the claim and is skipped once the first commits (counted on `iam_org_membership_processed_events_duplicates_total` and the library's `platform_duplicate_messages_total`). EVT-15 / schema rejects go to the DLQ without a claim; unknown types are claimed and acked (`ackUnknown`).
- Internal: `ON CONFLICT DO NOTHING` (tenant) / `DO UPDATE` (memberships), Event Consumer sends stable `idempotency_key` from Keycloak event ID.
- JIT: `INSERT ... ON CONFLICT (tenant_id, user_id, department_id) DO UPDATE SET role_level=…, deleted_at=NULL`.

### 9.3 Failure Scenarios

| Scenario | Detection | Recovery |
|---|---|---|
| DB commit OK, Valkey DEL fails | logged | TTL self-heals (≤300 s) |
| Outbox crashes after publish, before mark | lease expires, re-claimed | Consumer `processed_events` dedups |
| Same event delivered twice (redelivery / concurrent replicas) | inbox claim `ON CONFLICT DO NOTHING` | Second waits on the claim, then is skipped |
| DELETE cascade invoked twice | `processed_events` claim / IDEMP-3 convergence | Second is no-op |
| Outbox record exhausts `OUTBOX_MAX_ATTEMPTS` | moved to `outbox_dead_letters`, `IAMOrgMembershipOutboxDeadLetters` | `outbox.Runner.ReprocessDeadLetters[With]` (`docs/runbook-outbox-dead-letter.md`); the record rejoins the back of its ordering key |
| RLS GUC unset | `rls_check_tenant` slow path → violation log | 0 rows, CloudWatch alarm |
| SNS throttle during outbox publish | platform-events retryable | Auto retry; DLQ on permanent failure |

**Failure invariants (FAIL-1..5):**
- **FAIL-1** — Dependency failures never leave partial business state (single `RunInTx` all-or-nothing).
- **FAIL-2** — Cache failures degrade latency only.
- **FAIL-3** — Outbox at-least-once; consumer dedup = exactly-once at consumer.
- **FAIL-4** — Scheduled jobs safe to restart/re-run.
- **FAIL-5** — Missing tenant context fails closed (RLS-2).

### 9.4 Consistency (CONS-1..4)

- **CONS-1** — Business write + integration event(s) committed together via transactional outbox (EVT-10). No event without state; no state without event.
- **CONS-2** — *(retired from Core, ADR-0008)* Availability-first delegation coordination (`delegations` updated only after User Profile's `200`) now lives entirely in the Delegation Service — Core has no `delegations` table, no `UserProfileClient`, and no write path to protect. See that service's own LLD for its consistency invariants.
- **CONS-3** — JIT membership per-request atomic. All resolved `(dept, role)` in one `RunInTx`; no partial assignment.
- **CONS-4** — Advisory display vs transactional hard limit. Seat cap enforced transactionally with `SELECT ... FOR UPDATE`, never from `om:seat_usage` cache.

## 15. GDPR & Data Lifecycle

### 15.1 Scenario → Workflow Reference

| Scenario | O&M subsection | Workflow doc |
|---|---|---|
| User deletion & role demotion | §15.2 | `IAM HLD/user-deletion-role-demotion-workflow.md` |
| Trial expiry & cleanup | §15.3 | `IAM HLD/trial-expiry-cleanup-workflow.md` |
| Trial reactivation | §15.4 | `IAM HLD/trial-reactivation-workflow.md` |
| Tenant offboarding (paid) | §15.5 | `IAM HLD/tenant-offboarding-workflow.md` |

### 15.2 User Deletion

**Cross-service pattern:** Keycloak hard-deletes; User Profile scrubs its per-user PII (`display_name`, `phone`, `job_title`, `credentials`, signature, availability); O&M sets membership `status='left'` + `deleted_at`; cascade soft-deletes `tenant_roles`/`dept_memberships` (the two tables Core still owns) and emits one `MembershipRevoked{tenant_id, user_id, actor_id}` (LLD §15.2.2). O&M no longer owns `delegations`/`tender_acl_entries` and does not touch them directly — the Delegation Service and Tender-ACL Service each run their own async cascade off that shared `MembershipRevoked` signal, ending delegation rows and soft-deleting ACL overlays respectively in their own databases; AuthZ Enrichment consumes the same signal to evict the departed user's `om:memberships` cache entry. (This used to be two separate emissions — `MembershipRevoked` plus a `TenantMembershipRemoved` aimed at Tender-ACL — now consolidated into the one shared event per the LLD.)

**P-8 vs I-5 (TM-4/TM-5, LLD rev 2.54):** an admin removal (P-8) sets only `status='left'` (row kept, `deleted_at` NULL; a later I-3 re-add reactivates it); the Keycloak-deletion path (I-5) sets `status='left'` + `deleted_at`.

**§16 A45 / TR-9:** removal soft-deletes ALL `tenant_roles` rows for the user (symmetric with dept_memberships); one `TenantRoleRevoked` emitted per revoked elevated grant. Suspend (P-7) leaves `tenant_roles` untouched (frozen, M-1).

**§16 A44 / TM-13 last-owner concurrency:** `SELECT ... FOR UPDATE` on tenants row serializes concurrent owner-drops. Two concurrent P-28 revokes of the last two owners: exactly one succeeds, the other gets `422 last_owner_removal`.

**§15.2.3 same user registers again:** old rows retained with `deleted_at`; new registration gets a **new** `user_id`. `uq_tm_active_user`'s `WHERE deleted_at IS NULL` allows rejoin. No DB-level link between old and new identities.

### 15.3 Trial Expiry & Cleanup

**Ownership split (do not conflate):** Realm Provisioner owns realm-side sweep (detects expiry, disables/deletes users in shared trial realm, emits `TrialExpired`). O&M owns DB-side transitions.

**Phase 1 (event-driven):** RP emits `TrialExpired` → O&M consumes (`tenant-orgm-q`) → `status='trial_expired'` (audit-logged). **No PII scrub yet** — reactivatable during 15-d grace.

**Phase 2 (after 15-d grace, `trial_ends_at < now() - 15d`):**
1. RP hard-deletes Keycloak users; each `USER_DELETE` flows through Event Consumer to O&M (I-5) and User Profile (UP scrubs per-user PII per UP LLD §8.7).
2. O&M's `trial-cleanup` CronJob (§13.1) soft-deletes `tenants` row + scrubs tenant-level PII + retains `id` for audit FK. `status` stays `trial_expired` (NOT `offboarded`).
3. Audit Log entries retained (§15.6 schedule).
4. `trial_signup_ledger` retained (email hash only, no PII; enforces one-lifetime-trial HLD Invariant TRIAL-2/TRIAL-6).

Retention boundary anchored to `trial_ends_at + 15 days` — deterministic. Sweeps idempotent.

### 15.4 Trial Reactivation (HLD TRIAL-5, T-14)

Within 15-d grace, `trial_expired` reactivatable **once** via signed link. RP validates single-use token, re-enables user, emits `TrialReactivated`. O&M consumes (`tenant-orgm-q`); `plan.trial_duration_days` is resolved via a pre-tx `CatalogService.PlanByCode` HTTP call (mirrors §8.1 TrialSignup — no outbound call runs inside an open tx), then the write transaction applies:
1. `status='trial'` (audit `TrialReactivated`).
2. **Trial end:** `trial_ends_at` = the event's `new_trial_ends_at` when present and valid (authoritative — the date RP's sweep enforces, LLD rev 2.63); only an absent or malformed value falls back to `now() + plan.trial_duration_days` (pre-tx Catalog call, skipped when the date is used).
3. Increment `trial_reactivation_count` (T-14 CHECK backstop caps at 1).

Layered one-time guarantee: (a) single-use token (RP redeems), (b) counter check + T-14 CHECK, (c) `processed_events` dedup.

**Conversion revert (RP-4, RP-14, LLD rev 2.60).** RP emits `TrialReactivated` after a revert too, once it has moved the users back to the shared trial realm and deleted the dedicated one. Before the steps above, the same transaction resets `realm_id` to `SHARED_TRIAL_REALM` (default `trial`, LLD rev 2.64), `realm_type='shared'`, `keycloak_shard='shard-0'`, whatever the T-14 cap, so PUB-1 never names the deleted realm. For an in-grace RP-10 reactivation this changes nothing.

**`reason` (LLD rev 2.61).** With `reason='conversion_revert'` the steps above are replaced by `LifecycleRevertConversion`: `status='trial'`, fresh `trial_ends_at`, `subscription_started_at` cleared, `trial_reactivation_count` neither checked nor incremented (a revert is not a TRIAL-5 reactivation). A missing, `trial_reactivation` or unknown reason keeps steps 1–3 under the cap.

**Paid values end with the revert (LLD rev 2.65).** In the same `LifecycleRevertConversion` UPDATE, `plan` goes back to `trial_plan` (recorded by `TenantConverted` when it converted a trial) and `licensed_seats` to the trial allowance (10, T-8), and `seats_last_event_at`/`plan_last_event_at` are raised to the revert's time so a late pre-reversal paid seat or plan event is skipped. Billing sends no events after a reversal. With no `trial_plan` recorded, the current plan is kept and a warning is logged (no synthetic fallback).

### 15.5 Tenant Offboarding (Paid)

Billing owns status transitions; O&M and RP react. Sequence `cancelled → suspended → offboarded`:
- **`cancelled`** (default 30 d): read-only grace, `cancelled_at` set (drives clock).
- **`suspended`** (grace elapsed): RP disables dedicated realm, no login, data retained.
- **`offboarded`** (retention elapsed, default 90 d from `cancelled_at`): RP exports realm to encrypted S3 then hard-deletes; O&M soft-deletes tenants row + scrubs PII + retains `id`. **Terminal (PAID-1).** Reactivation possible **only before offboarding**.

**Operator-sourced suspension is a separate, parallel path (new, T-16 — resolves RP-11).** RP-14 (§8.12 of the Realm Provisioner LLD) can emit `TenantSuspended{source=operator}` directly against an `active` or `trial` tenant, bypassing `cancelled` entirely. O&M records `suspension_source='operator'` and — unlike the billing-lapse branch — never stamps `cancelled_at`, so this tenant is **not** subject to the 90-day retention/auto-offboard clock above; it stays suspended until an explicit `TenantReactivated`, handled identically by the consumer whether it arrives via Billing (`billing-orgm-q`) or Realm Provisioner (`tenant-orgm-q`, reversing RP-14) — same switch case either way. `TenantReactivated` always clears `suspension_source` and `cancelled_at` together, but the **target status is derived, not hardcoded to `active`**: the consumer first tries an `UPDATE ... WHERE subscription_started_at IS NOT NULL` targeting `status='active'`; if that affects no row (the tenant never converted — an operator can suspend a trial tenant directly), it falls back to `UPDATE ... WHERE subscription_started_at IS NULL` targeting `status='trial'` instead, since resolving to `active` would violate `chk_subscription_started_required`. A `TenantReactivated` received while already `offboarded` is rejected as a no-op (PAID-1).

**§16 A54 / OFF1 fan-out contract:** RP publishes `TenantOffboarded` once (only after export+delete verified). Consumers: O&M (wipes tenant-scoped rows), User Profile (scrubs per-user PII UP LLD §8.7a), Audit Log (retains per §15.6).

O&M wipe on `TenantOffboarded`:
1. `UPDATE tenants SET status='offboarded', deleted_at=now(), <PII scrubbed>`.
2. `ON DELETE CASCADE` propagates to O&M's own retained tenant-scoped tables.
3. Emit `TenantMembershipsPurged{tenant_id, actor_id}` on `iam.membership.events` so the Delegation, Tender-ACL, and Group-Mapping services — whose tables live in separate databases, out of reach of O&M's own cascade — can run their own tenant-scoped cascade-deletes.
4. Invalidate `om:*:{tenant_id}:*` Valkey keys (CACHE-8).

**Naming note:** `TenantMembershipsPurged` was previously named `TenantOffboarded` and routed on `iam.tenant.events` — that was wrong, since `TenantOffboarded` is Realm Provisioner's own terminal event, which O&M only *consumes*; having O&M also emit an event of the same name would violate one-producer-per-event-name. This pass renamed O&M's own fan-out signal to `TenantMembershipsPurged` on `iam.membership.events`. O&M's *consumption* of RP's real `TenantOffboarded` (step 1 above) is unchanged.

Idempotent via `processed_events`. The whole wipe (steps 1–3) commits as one transactional-outbox unit; O&M never re-emits RP's `TenantOffboarded` verbatim, only its own distinctly-named `TenantMembershipsPurged` downstream signal.

### 15.7 Data Retention (Operational)

| Table | Retention | Mechanism |
|---|---|---|
| `processed_events` | 8 d | `processed-events-prune` CronJob — platform-events `inbox.Store.Prune` via `InboxRepository.Prune`, once per consumer name (IDEMP-4 window; > 7-d SQS lifetime) |
| `pending_tenant_events` | until replayed | Claimed (deleted) by the replay that applies it — I-1 right after creating the tenant, or the `parked-events-replay` CronJob. Events whose tenant never gets a row are not pruned automatically; `IAMParkedTenantEventsStale` surfaces them for a decision (EVT-18) |
| `rls_violation_log` | 30 d (intended) | **No pruning job exists today** — none of the 8 CronJobs touches it; rows accumulate until one is added |
| `outbox_events` (published) | 8 days | `outbox-prune` CronJob — `outbox.Runner.PrunePublished(ctx, retention, batchLimit)` (`platform-events`), called until a batch comes back short; the hand-rolled `ReconcilerStore.PruneOutbox` it replaced is deleted |
| `pending_audit_entries` | until delivered | platform-audit's `auditoutbox.Runner` deletes a row on Audit Log 200/201; a parked row (`failed`) stays until an operator disposes of it (`Requeue`/`Discard`/`Resolve`) |
| `pending_invitations` (terminal) | not hard-deleted by any job | No `invitation-cleanup` CronJob exists in this repo — terminal rows (`accepted`/`expired`/`revoked`) persist until tenant offboarding cascade (`ON DELETE CASCADE`) or an explicit GDPR erasure-by-email (§15.8) |

**Removed from this table (ADR-0008/ADR-0007):** `delegations` and `tender_acl_entries` retention rows — Core owns neither table any more; their soft-delete-then-hard-delete retention is now the Delegation Service's and Tender-ACL Service's own concern in their respective databases.

### 15.8 PII Boundary

O&M stores **no PII beyond opaque UUIDs for members** — `user_id` (Keycloak sub) and `tenant_id`. Member PII (name, email, credentials) owned by User Profile + Keycloak, scrubbed at those layers on deletion.

**One exception — `pending_invitations` (§16 A38):** invitee has no Keycloak/UP identity yet, so `pending_invitations` holds `email` (citext) + `full_name` until acceptance. Erasure handling:
- **Tenant offboarding** — `fk_pi_tenant ... ON DELETE CASCADE` scrubs.
- **Terminal rows** — no automated hard-delete CronJob exists for these in this repo (§15.7); they persist until tenant offboarding cascade or explicit person-level erasure below.
- **Person-level GDPR erasure** for an invited-but-never-accepted person — scrub `pending_invitations` **by email** (`citext` case-insensitive). Explicit erasure-runbook step; no `user_id` exists. Any not-yet-activated Keycloak shell via `kc_cleanup_pending` (PI-9).

**Only table whose GDPR treatment is keyed on email, not `user_id`.**

**Second, bounded exception — `pending_audit_entries` (platform-audit, LLD rev 2.50):** P-2/O-4/P-6/P-31 audit entries carry the actor's user UUID plus client IP and user agent until delivery (row deleted on Audit Log 200/201), or, for a row parked as `failed`/`skew`/`not_admitted`, until an operator disposes of it (`auditoutbox.Requeue`/`Discard`/`Resolve`; owner: the iam-org-membership on-call). A disposed row (`resolved`/`discarded`) is scrubbed at disposal and purged after `AUDIT_DISPOSED_RETENTION` (default 90 days; PA-OQ-5/PA-D28), so the retention ends there. The library excludes the table from the GDPR scrub.
