# API, Caching & Events

## 5.1 API Conventions

- All routes under `/api/v1`. Breaking changes ship under `/api/v2`. Endpoint catalogue below writes paths **in full** (`/api/v1/...`).
- Middleware (`router.go`): 1 MB body cap → `gincommon.ObservabilityMiddlewares` (`PanicRecovery → RequestID → Tracing → CorrelationHeaders → Metrics → Logging → Timeout`, 30s) → `NormalizeAuthErrors`; then on the `/api/v1` group `gincommon.ProtectedMiddlewares` (`RequireAuth → ContextMiddleware`) → `GUCBridgeMiddleware` → `RequireJSONContentType`, plus `RequireActiveTenant`/`RequireActiveMembership` on `/tenants/*`, `RequireOperatorRole` on `/operator/*`, `RequireInternalCaller` on `/internal/*` (iam-system all; commercial-system I-11/I-17/I-18; llm-system I-8; notification-system I-21/I-17/I-9/I-8, rev 2.74; ingestion-system I-17, rev 2.77). PUB-1 is registered on the engine, outside the protected group.
- **Four route prefixes with distinct auth models:**

| Prefix | Callers | Auth | Ingress |
|--------|---------|------|---------|
| `/api/v1/*` | Authenticated tenant users | Gateway-injected `x-user-id`, `x-tenant-id`, `x-tenant-roles` from validated JWT | Public Envoy |
| `/api/v1/internal/*` | In-mesh services (Realm Provisioner, Event Consumer, LLM, Signup BFF, Workflow, Billing, AuthZ) | Mesh mTLS + NetworkPolicy; **no JWT**; on `/internal/tenants/:id/*` the **path tenant** is the tenant (IAPI-6, `BindPathTenant`), elsewhere `x-tenant-id` (I-8: `?tenant_id=`) | Internal Envoy only; external blocked |
| `/api/v1/operator/*` | Human operators / operator tooling | Gateway validates JWT, asserts `platform_operator` Keycloak role | **Separate operator ingress** — unreachable from public tenant Envoy (§16 C1 defense-in-depth) |
| `/api/v1/public/*` (PUB-1 only) | Anonymous, pre-login browser | **None** — no JWT, no gateway headers; registered on the engine outside the protected group (no `RequireAuth`, no GUC-bridge, PUBRES-1) | Public Envoy, `ext_authz` bypass (platform config pending, LLD §16 OQ-10) |

- Content type `application/json` (success) / `application/problem+json` (errors — RFC 9457; see `docs/errors.md`). Timestamps RFC 3339 UTC.
- Mutation responses echo `record_version` + `updated_at` for optimistic-lock round-tripping.
- Input validation (`provisioning_service.go`): `slug` length 3–63 + `^[a-z0-9]([a-z0-9-]{1,61}[a-z0-9])?$`; `default_locale` structural BCP-47 check `^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`; enums; UUIDs at handler layer. No `keycloak_group_name` validation here any more — group names arrive read-only from Group Mapping Service (see `operations.md` §10.3).

**API invariants (API-1..3):**
- **API-1** — Never trust body-supplied `tenant_id`/`user_id`/roles. Identity from headers only.
- **API-2** — Path/body `tenant_id` never widens access — RLS returns 0 rows/`WITH CHECK` rejects on mismatch.
- **API-3** — Mutations round-trip `record_version`; DB-managed via `touch_row` (TRG-1); client cannot set.

## 5.2 Authorization Rules

**AUTH-1..AUTH-8:**
- **AUTH-1** — Tenant-level reads require **active** membership in target tenant.
- **API-2 guard** — every `/api/v1/tenants/:id/*` route sits in one `/tenants/:id` group behind `RequirePathTenantMatch` (`path_tenant.go`): a path tenant ≠ `x-tenant-id` → `403 INSUFFICIENT_ROLE` before the activity gates or any query. Never rebinds (header authoritative; contrast IAPI-6). Handlers keep their own check. CI guard `TestPublicTenantRoutes_AllRequirePathTenantMatch` — register new tenant-facing routes on the `tenants` group.
- **AUTH-2** — Tenant-admin mutations (add/remove users, change roles, dept activation) require `tenant_admin` OR `tenant_owner`. Exception (rev 2.58, HLD §6.4): granting/revoking `tenant_owner` or `tenant_admin` (P-28, P-6 `initial_tenant_roles`), and suspending/reactivating (P-7), removing (P-8), resolving removal for (P-26) or resetting MFA of (P-34) a member who holds either, requires `tenant_owner` — `403 insufficient_role`.
- **AUTH-3** — *Retired* — tender-ACL management authz moved to the Tender ACL Service (`iam-tender-acl`, ADR-0007 Wave 3) along with the ACL endpoints themselves (P-21/22/23, I-12).
- **AUTH-4** — *Retired* — delegation create/cancel authz moved to the standalone Delegation Service (`iam-delegation`, ADR-0008) along with the delegation endpoints themselves (P-18/19/20/32/33).
- **AUTH-5** — System principal (`iam-system`, `…00a1`) accepted only on `/api/v1/internal/*`.
- **AUTH-6** — Every operator route re-checks `platform_operator` from `rc.Roles` **before any DB access**. DB role stays `org_membership_app`.
- **AUTH-7** — `platform_operator` defended in depth: (1) network isolation (operator ingress only, §10.2); (2) handler re-check (AUTH-6); (3) gateway header hygiene (strips client-supplied `x-tenant-roles`, sources `platform_operator` claim only from operator IdP — the gateway/platform-security team's contract, not O&M's enforcement).
- **AUTH-8** — Privilege reduction (P-7 suspend, P-8 removal, P-28 de-privilege) commits O&M state first (authoritative for O&M's own authz), then makes a **best-effort, fail-open** `RevokeUserSessions` call to Realm Provisioner. Guaranteed cutoff falls back to TTL backstop (≤ access-token lifetime + 300 s `om:memberships` cache). I-5 hard-delete needs no call (Keycloak deletion already kills sessions). Metric: `iam_auth_session_revoke_failed_total` — sustained rate pages.
- **AUTH-9** (new, IB-3) — Service-account subjects are non-grantable, defense-in-depth on top of the structural composite-FK bar (`tenant_roles`/`dept_memberships` → `tenant_memberships`, TR-8/DM-4). Membership-create (P-6/I-3) and role-grant (P-10/P-28) reject a target that `port.TokenServiceClient.IsServiceAccount` (`GET {TOKEN_SERVICE_BASE_URL}/service-accounts?principal_sub=`, Token Service's TS-5) reports as a `service_account`-typed Keycloak principal, before any other check — `403 service_account_not_grantable`. **Fails open**: an empty/unreachable Token Service degrades to allowing the operation, since the FK bar remains the primary guarantee.

## 5.3 Endpoint Catalogue

### Public routes (`/api/v1/*`)

| # | Method & Path | Purpose | AuthZ | Cache |
|---|---|---|---|---|
| P-1 | `GET /tenants/:id` | Tenant details (name, plan, locale, mfa_freshness; `read_only_until` for a cancelled tenant, rev 2.58); `Cache-Control: no-store` | same-tenant member | yes |
| P-2 | `PATCH /tenants/:id` | Update name/locale/local_accounts_enabled/mfa_freshness_seconds | tenant_owner | invalidates |
| P-3 | `GET /tenants/:id/departments` | List active depts | member | yes |
| P-4 | `GET /tenants/:id/members` | List members (cursor-paginated, §16 A4) | member | yes (page 1, limit=50 only — CACHE-10) |
| P-5 | `GET /tenants/:id/members/:user_id` | Single member | member | yes |
| P-6 | `POST /tenants/:id/members` | **Invite** (two-step invite→accept, §16 A11); stages `pending_invitations` + RP CreateInvitedUser (`required_actions` computed from `initial_tenant_roles`/`initial_dept_mappings` — `CONFIGURE_TOTP` added for tenant_admin/owner or Approver-level grants, F5 resolved); returns 202; seat-cap gated (SEAT-1) — `409 seat_limit_reached` at/above cap | tenant_admin/owner; `initial_tenant_roles` with `tenant_owner`/`tenant_admin` is owner-only (`403 insufficient_role`, rev 2.58) | invalidates seat-usage |
| P-7 | `PATCH /tenants/:id/members/:user_id` | Suspend/reactivate (status only; roles → P-28) | tenant_admin/owner; suspending or reactivating a `tenant_owner`/`tenant_admin` is owner-only (rev 2.58) | invalidates |
| P-8 | `DELETE /tenants/:id/members/:user_id` | Remove user — **delegate-impact gated** (§8.8); `409 workflow_resolution_required` if delegate on active workflows | tenant_admin/owner; removing a `tenant_owner`/`tenant_admin` is owner-only (rev 2.58) | invalidates |
| P-9 | `GET /tenants/:id/departments/:dept_id/members` | Dept members by level | member | yes |
| P-10 | `PUT /tenants/:id/departments/:dept_id/members/:user_id` | Assign to dept at level. **Decrease is dept-scope delegate-impact gated** (§8.8.4) | tenant_admin/owner | invalidates |
| P-11 | `DELETE /tenants/:id/departments/:dept_id/members/:user_id` | Dept remove — dept-scope delegate-impact gated (§8.8.4) | tenant_admin/owner | invalidates |
| P-12 | `GET /tenants/:id/roles` | Role catalog (`dept_role_labels`) | member | yes |
| P-13 | `PATCH /tenants/:id/roles/:role_code` | Update `display_name` only | tenant_admin/owner | invalidates |
| P-14/P-15/P-16/P-17/P-29 | *retired* | — | Group→role/department mapping CRUD moved to Group Mapping Service (`group-mapping-jit-config`, ADR-0007 Wave 2), along with `group_dept_role_mappings`/`group_tenant_role_mappings`/`group_dept_mappings` themselves — see `database-schema.md`. IDs never reused. |
| P-18/P-19/P-20/P-32/P-33 | *retired* | — | List/create/cancel/extend/reassign delegation moved to the standalone Delegation Service (`iam-delegation`, ADR-0008) — DLG-1..5, along with the `delegations` table itself and `tenants.delegation_max_duration_days`/`delegation_review_window_days` — see `database-schema.md`. IDs never reused. |
| P-21/P-22/P-23 | *retired* | — | List/grant/revoke tender ACL moved to the Tender ACL Service (`iam-tender-acl`, ADR-0007 Wave 3) — TAC-1/2/3, along with `tender_acl_entries` (+ `tender_acl_level` ENUM) — see `database-schema.md`. IDs never reused. |
| P-24/P-25 | `POST`/`PATCH /tenants/:id/departments[/:dept_id]` | Activate/deactivate/reactivate tenant department | tenant_admin/owner | invalidates |
| P-26 | `POST /tenants/:id/users/:user_id/removal-resolution` | Resolve blocked removal/demotion — `replace_delegate` or `stop_workflows` (§8.8.3/§8.8.4) | tenant_admin/owner; owner-only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58) | invalidates |
| P-27 | `GET /tenants/:id/seat-usage` | `{active_users, pending_invitations, licensed_seats}` | tenant_admin/owner | yes (30 s TTL) |
| P-28 | `PUT /tenants/:id/members/:user_id/roles` | Full-replacement multi-role reconcile; `422 last_owner_removal` guard (TM-8) | tenant_admin/owner; a `tenant_owner`/`tenant_admin` delta is owner-only (`403 insufficient_role`, HLD §6.4, rev 2.58) | invalidates |
| P-30/P-31 | `GET`/`DELETE /tenants/:id/invitations[/:invitation_id]` | List/revoke pending invitations (P-31 sets `kc_cleanup_pending`, PI-6) | tenant_admin/owner | no/invalidates seat-usage |
| P-34 | `POST /tenants/:id/members/:user_id/reset-mfa` | **NEW (§16 OQ-8/F6)** — reset a member's MFA via Realm Provisioner (RP-9); `422 member_not_active`, `503 realm_provisioner_unavailable` (fail-closed, no reconciler). Emits `MFAReset` | tenant_admin/owner; owner-only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58) | no |
| P-35 | `GET /me/session-context` | **NEW (LLD rev 2.43, frontend FE-Q4)** — the caller's own `tenant_id`, `roles`, `departments` [`{id, level}`], `plan`, `feature_flags` (+ `read_only` when read-only, as AuthZ Enrichment's header), `read_only`, `mfa_freshness_seconds`, `locale`, `slug` (rev 2.45), `read_only_until` (cancelled tenants only, `cancelled_at + SUBSCRIPTION_GRACE_DAYS`, rev 2.58). No parameters (caller = `x-tenant-id`/`x-user-id`); `/me` group with `RequireActiveTenant` only. Composes the I-8 projection (`om:memberships`) and `om:tenant` — no new query. `404 member_not_found` with no membership, `403 member_suspended` for a suspended member (rev 2.58; `SessionContextService`, `me_handler.go`) |
| P-36/P-37 | `POST /tenants/:id/branding/logo/presign` · `POST /tenants/:id/branding/logo/confirm` | **NEW (LLD rev 2.73)** — tenant logo upload, presign then confirm. P-36 `{content_type, byte_size}` (png/jpeg only (webp/SVG refused), 1..1 MB; branding readers use I-17 `branding_enabled && logo_key != null`) returns a presigned PUT for a fresh `tenants/<tenant_id>/branding/logo-<uuid>`; P-37 `{object_key}` HEADs the object, writes `tenants.logo_key`, emits `TenantSettingChanged(setting=logo_key)` + the `config.tenant_setting.changed` audit entry in one tx, evicts `om:tenant:{tenant}`, deletes the replaced object. `403 feature_not_entitled` when effective `custom_branding` is `none` (plan ⊕ tenant flag); `400 invalid_content_type`/`invalid_byte_size`/`invalid_object_key`; `422 logo_object_not_found`/`invalid_logo_object`; `503` `catalog_unavailable`/`dependency_unavailable` | tenant_owner, tenant_admin | invalidates `om:tenant` |

### Internal routes (`/api/v1/internal/*`)

| # | Method & Path | Caller | Purpose |
|---|---|---|---|
| I-1 | `POST /tenants` | Realm Provisioner / Signup BFF | Provision tenant row |
| I-2 | `PATCH /tenants/:id` | internal (tenant-orgm-q consumer, via `TenantRealmReady` event) | Set `realm_id`, `realm_type='dedicated'`, `keycloak_shard` (all together) after dedicated realm provisioning. Response: `{tenant_id, realm_id, realm_type, record_version}` — `record_version` is the incremented post-update version (Gap 3 fix: DTO now matches wire). |
| I-3 | `POST /tenants/:id/members` | Event Consumer | Add membership from Keycloak `REGISTER` — **also invitation-acceptance path** (§8.10, PI-4): flips matching pending row to `accepted`, applies queued roles/depts |
| I-4 | `PATCH /tenants/:id/members/:user_id` | Event Consumer | Update status from Keycloak lifecycle |
| I-5 | `DELETE /tenants/:id/members/:user_id` | Event Consumer | Soft-delete on Keycloak `USER_DELETE` — **not** delegate-impact gated (DEC-1, TM-12); sets `ownerless_since` if last owner (TM-12/T-13) |
| I-6/I-7 | *retired (§16 A26)* | — | Quota moved to Usage & Metering |
| **I-8** | `GET /users/:id/memberships` | **AuthZ Enrichment (hot path)**; LLM Workers as `llm-system` (I-8 only, LLD rev 2.69) | Full membership context for header injection |
| I-9 | `GET /tenants/:id/locale` | LLM Service; Notification router (`notification-system`, rev 2.74) | Tenant default locale for prompt assembly |
| I-10 | `POST /tenants/:id/dept-memberships` | Event Consumer | SAML group assertion → dept memberships **+ additive tenant-role grants** (§8.5, GTRM-4) |
| I-11 | `GET /tenants/:id/seat-usage` | Billing | Same handler as P-27; pre-check before seat reduction |
| I-12 | *retired* | — | Tender-ACL check moved to the Tender ACL Service (`iam-tender-acl`, ADR-0007 Wave 3) — TAC-4. ID never reused. |
| I-13 | `POST /tenants/:id/tenders/:tender_id/assignee-override` | Workflow Service | Validate-and-emit for node reassignment. Body `{new_user_id, department_id, required_level, actor_id}`. **Actor must hold `tender_admin`, `tenant_admin`, or `tenant_owner`** (`403 insufficient_role` otherwise — plain member rejected). New assignee must be active member at `required_level` in `department_id` (`422 assignee_ineligible`). Emits `TenderAssigneeOverridden` on pass. **O&M persists nothing** (OVR-1). |
| I-14 | `GET /tenants/:id/mfa-freshness` | AuthZ Enrichment (primary, confirmed per-request — see note) | Returns `mfa_freshness_seconds` from the `om:tenant` cache — authoritative read path for the Approver step-up gate (§16 A72); modeled on I-9's same cache-through shape. **AuthZ Enrichment confirmed (AE-47, LLD v1.44):** called live on every approver-gated request via `checkMFAFreshness()`, no static fallback, fail-closed on outage (`DENY_MFA_STALE`). The `mfa_freshness_seconds` field in the I-8 response is deliberately dropped at AuthZ client.go:107 — it must never flow into any cached struct or the gate. **`x-auth-time` header now injected by AuthZ Enrichment (AE-46, LLD v1.44):** RFC 3339 UTC format (e.g. `"2026-10-29T08:15:30Z"`), sourced from JWT `auth_time` claim; **absent entirely** (not empty-string) when `auth_time == 0` — callers must check header presence as the signal that an assertion time is known. |
| I-15 | `GET /tenants/:id/members/:user_id/exists` | Tender ACL Service, Delegation Service | **NEW** — grant-time membership-existence check, replacing the composite membership FKs both services lost when their tables moved to separate databases; response `{active, tenant_membership_id}` (`tenant_membership_id` populated only when active); never 404s |
| I-16 | `GET /subscription-lapses` | Realm Provisioner (RP-C3 lapse sweep) | **NEW (§16 OQ-9)** — cross-tenant bulk read: every `status='cancelled'` tenant past `SUBSCRIPTION_GRACE_DAYS`; `{tenants: [{tenant_id, realm_id, realm_type, cancelled_at}]}`. RP polls this instead of tracking `cancelled_at` itself (deliberately pull, not push — see RP-4's opposite resolution for trial-expiry). Only internal route not scoped under `/tenants/:id`; served against the BYPASSRLS `sysPool`, never the RLS-scoped app pool. Self-idempotent — RP suspending a tenant removes it from the next poll |
| I-17 | `GET /tenants/:id/plan-context` | Entitlements Service; Notification router (rev 2.74); LLM Ingestion Service (rev 2.77 — I4, erasure check) | **NEW (CD-13)** — returns `{tenant_id, slug, display_name, logo_key, plan, status, licensed_seats, feature_flags, residency_mode, record_version}` (`slug`/`display_name`/`logo_key` added rev 2.72 for Notification, C-IAM-6; `logo_key` is the S3 key of the tenant logo, `null` when none, real since rev 2.73; `branding_enabled` (effective `custom_branding` is not none) is added, and readers must hide `logo_key` when it is false) + `trial_ends_at` (**only** when `status=trial` or `trial_expired`; omitted otherwise) from the `om:tenant` cache (same cache key P-2 evicts, 600 s TTL). `feature_flags[]` is the per-tenant operator override delta (O-4); `commercial-entitlements` merges it with the plan baseline to form the effective feature set (plan defaults ∪ tenant delta, sorted/deduped). Changes made via O-4 are propagated to `commercial-entitlements` via the `TenantSettingChanged` event on `iam.tenant.events` → `tenant-entitlements-q`, triggering a Recompute. No new cache key. |
| I-18 | `GET /tenants/:id/plan-change-check?target_plan=` | Billing Service | **NEW (CD-20)** — returns `{allowed, blockers[]}` where each blocker is `{code, message}`. Current blocker: `sso_configured` (≥1 IdP in Keycloak realm + target plan drops SSO). IDP count fetched from Realm Provisioner RP-11 via `port.RealmIDPReader.GetIDPCount` — fail-open (404/errors = 0 IDPs while RP-11 is being built). `target_plan` unknown → `422 invalid_plan`. |
| I-19 | `GET /tenants/:id/members/:user_id/eligibility?department_id=&required_level=` | Workflow Definition + Execution Services | **NEW (LLD rev 2.30)** — assignee eligibility read: `{eligible, reason, role_level, …}`; eligible iff active member, department active for the tenant, held level ≥ `required_level` (preparator < reviewer < approver, O&M-owned). `reason` ∈ `not_member`/`member_not_active`/`department_not_active`/`not_in_department`/`level_insufficient`. Never 404; uncached (Postgres, not `om:memberships`); path `:id` bound as the RLS tenant. `iam-system` only. |
| I-20 | `GET /tenants/:id/departments` | Tender Service | **NEW (TND-OM-P3)** — active department list for the Tender Service's department-name lookup and workflow node assignment dropdowns (Tender HLD §14.1). Returns `{items: [{department_id, code, name, is_system, is_active, record_version}]}` where `is_active=true` for every row (inactive departments are filtered server-side; `ListForTenant` returns all to P-3's UI but I-20 filters). Uncached (Postgres via app pool, RLS-scoped); path `:id` bound as the RLS tenant via `BindPathTenant` (tenantScoped group). `iam-system` only. Metric: `iam_org_membership_department_list_total{result=success\|error}`. Istio: `tenderCaller` namespace rule — `GET */departments` with `notPaths: [/api/v1/tenants/*]` (excludes the public P-3 route whose suffix also matches). NetworkPolicy: `tender-app` namespace admitted to API port. CD-19: access-matrix test (`test/helm/access_matrix_test.go`) pins `wantTenderOps`. |
| I-21 | `GET /tenants/:id/members?tenant_role=&department_id=&status=active&cursor=&limit=` | Notification Router | **NEW (rev 2.72, Notification C-IAM-5)** — `{items:[{user_id}], next_cursor?}`, active members only, ordered by `user_id`. At most one of `tenant_role` (`tenant_owner`\|`tenant_admin`\|`tender_admin`) / `department_id` (both → `400 conflicting_member_filters`). Cached as the whole roster under `om:roster:{tenant}` (60 s). `notification-system` principal (rev 2.74, not `iam-system`; `notificationSystemAllowedRoutes`); Istio `notificationCallers` (`GET */members`, notPaths `/api/v1/tenants/*`, `/api/v1/operator/*`) |
| CR-4 | `POST /trial-eligibility` | Signup BFF | **NEW (CR-4, 2026-10-26)** — pre-signup email-hash gate. Body `{"email_hash":"<HMAC-SHA256 hex of lower-cased email>"}`. Checks `trial_signup_ledger` — a cross-tenant, no-RLS append-only table. `200 {"eligible":true}` when no ledger row; `409 TRIAL_ALREADY_USED` when row exists. No path tenant (pre-tenant); sits directly on the `internal` group, NOT under `/tenants/:id` — never subject to `BindPathTenant` or `TestInternalTenantRoutes_AllBindPathTenant`. `iam-system` only. Metric: `iam_org_membership_trial_eligibility_check_total{result=eligible\|already_used}`. The matching ledger write happens inside the I-1 TrialSignup transaction when `email_hash` is present in the provisioning request (new optional field). **LLD rev 2.44:** `email_hash` lower-cased and must be 64 hex characters (else `400`); I-1 claims the hash for its tenant (`409 TRIAL_ALREADY_USED` when another tenant holds it, even on a replay); rows pruned after `TRIAL_LEDGER_RETENTION_DAYS` (730) by `trial-ledger-prune`; Istio admits the BFF on this route. |

**Internal API invariants (IAPI-1..6):**
- **IAPI-1** — Internal routes callable only by mTLS-authenticated in-mesh services; external ingress blocked.
- **IAPI-2** — System principal (`…00a1`) accepted only on internal routes.
- **IAPI-3** — Internal provisioning executes under target tenant's context; still subject to RLS `WITH CHECK` (RLS-5).
- **IAPI-5** — I-8 is the authoritative membership projection; changes are versioned, not breaking.
- **IAPI-6** — On every `/internal/tenants/:id/*` route the path tenant is authoritative: `BindPathTenant` (route group only) validates `:id` and binds it as `app.tenant_id` + `RequestContext.TenantID`, caller identity unchanged. A differing `x-tenant-id` is overridden, logged (WARN `tenant_header_path_mismatch`) and counted (`iam_org_membership_tenant_header_path_mismatch_total`); with `STRICT_TENANT_PATH_VALIDATION=true` it is rejected `400 TENANT_MISMATCH` before the handler. I-8 binds `?tenant_id=`; I-1/I-16 keep `x-tenant-id`. Public routes are unchanged (API-2: header authoritative). CI guard: `TestInternalTenantRoutes_AllBindPathTenant`.

**SubscriptionStatus → EntitlementState canonical mapping (GAP-2):**

`iam-org-membership`'s `subscription_status` ENUM is the authoritative source; `commercial-entitlements` maps it to its own `EntitlementState` via `mapSubscriptionState`. Any rename of a Core status value MUST update this mapping in sync:

| Core `subscription_status` | `EntitlementState` in `commercial-entitlements` | Notes |
|---|---|---|
| `active` | `EntitlementStateActive` | — |
| `trial` | `EntitlementStateTrial` | — |
| `suspended` | `EntitlementStateSuspended` | — |
| `offboarded` | `EntitlementStateOffboarded` | — |
| `past_due` | `EntitlementStateGracePeriod` | Billing delinquency within the grace window; access unchanged (HLD §8.10.7) |
| `cancelled` | `EntitlementStateGracePeriod` | Cancellation within `SUBSCRIPTION_GRACE_DAYS` (default 30); read-only after `cancelled_at + grace` |
| `trial_expired` | `EntitlementStateSuspended` | Trial lapsed; reactivatable during 15-day window; PII not yet scrubbed |

### Operator routes (`/api/v1/operator/*`)

**O-1/O-2/O-3 (department CRUD) and O-5/O-6 (plan read/edit) moved to the standalone Catalog / Admin Config Service** (`iam-catalog-admin`, migration-runbook Phase 4) along with the `departments`/`plans` tables themselves — see `database-schema.md`. Only O-4 and O-7 remain in O&M's `/operator` group:

| # | Method & Path | Purpose |
|---|---|---|
| O-4 | `PATCH /tenants/:id/feature-flags` | Full-replacement of override delta (§16 A18). Allow-list validated; scalars only. Publishes `TenantSettingChanged` on `iam.tenant.events` atomically in the write tx (OP-6/EVT-10); `commercial-entitlements`'s `tenant-entitlements-q` consumer receives this and triggers a Recompute to pick up the updated effective feature set via I-17 `feature_flags[]`. |
| O-7 | `POST /tenants/:id/reassign-owner` | Recover ownerless tenant — grant `tenant_owner` to existing active member; clear `ownerless_since` (§16 A39, TM-12/T-13). Only path to resolve TM-12 escalation |
| O-8 | `GET /operator/tenants` | Operator-console list/search of tenants (`status`, `plan`, `ownerless=true`, `q`, `limit`, `cursor`); `{items:[{id,slug,name,plan,status,ownerless_since,created_at}], next_cursor}`. Cross-tenant: read via the BYPASSRLS sysPool (`port.OperatorTenantReader`); no path tenant, so the gateway sends the nil-UUID `x-tenant-id`. Read-only (rev 2.71). |
| O-9 | `GET /operator/tenants/:id/feature-flags` | Read the override delta O-4 replaces: `{tenant_id, feature_flags, record_version, updated_at}`. Path tenant bound as RLS tenant. Read-only (rev 2.71). |
| O-10 | `GET /operator/tenants/:id/members` | Active members only, `{items:[{user_id, roles}], next_cursor}` (P-4 keyset cursor); no display data (User Profile's batch lookup is tenant-scoped). Read-only (rev 2.71). |

### Public, unauthenticated routes (`/api/v1/public/*`)

| # | Method & Path | Purpose |
|---|---|---|
| PUB-1 | `GET /public/tenants/resolve?identifier=` | Pre-login tenant/realm resolution (IAM HLD §8.2.7, LLD §5.4/§8.11). `identifier` is a company slug or a still-pending, unexpired invitation's email; an active member's email isn't resolvable (§16 OQ-11, option A). Returns `{found, realm, strategy}`, plus `tenant_id` for a shared/trial tenant only (PUBRES-4), or exactly `{found:false}`. Always `200`, never `404` (PUBRES-2). One `UNION ALL` statement on the BYPASSRLS `sysPool`. **No cache key** (§6.1), no event, no write. Metric `iam_org_membership_public_tenant_resolve_total{result}` |

**PUBRES-1..4:** query-string `identifier` only, nothing client-supplied trusted (1); constant shape and one statement for hit/miss, pinned by `TestContract_PUB1_AntiEnumeration_ShapeAndTiming` (2); rate-limit/CAPTCHA at the gateway, not here (3); `tenant_id` only for a shared-realm match (4).

**Operator invariants (OP-1..7):** Only `platform_operator` writes feature_flags/reassign-owner in O&M (catalog/plans writes now live in the Catalog Service). Departments never physically deleted (OP-3, enforced by the Catalog Service now). Retirement affects future assignments only, existing rows untouched (OP-5).

## 5.5 Status Codes

RFC 9457 `application/problem+json` (`{type, title, status, detail, code, traceId, tenantId, instance, ...}`). Error codes constant-backed in `internal/adapter/inbound/http/apierrors/codes.go`; full catalogue in `docs/errors.md`. Service-specific triggers noted:

| Code | Meaning | Triggers |
|---|---|---|
| 200 / 201 / 202 / 204 | Success | 202 = P-6 invite staged |
| 400 | Validation | `invalid_uuid`, `invalid_locale`, `invalid_slug`, `invalid_role_level`, `invalid_role` (incl. `member`, TR-7), `invalid_limit`, `invalid_cursor`, `invalid_status_filter`/`invalid_plan_filter`/`invalid_ownerless_filter`/`invalid_query` (O-8), `invalid_identifier` (PUB-1 — empty or > 254 chars), `unknown_feature_flag` (O-4 allow-list), `invalid_feature_value` (non-scalar, PLAN-6(d)), `invalid_mfa_freshness_seconds` (T-10) |
| 400 | `invalid_request_context` (gincommon's ContextMiddleware rejected the identity context; added by `NormalizeAuthErrors`) |
| 401 | `missing_identity_headers`, `ambiguous_identity_headers` (an identity header sent more than once) |
| 403 | `insufficient_role`, `member_suspended` (caller's membership suspended — `RequireActiveMembership` + P-35, rev 2.58), `cannot_remove_owner`, `service_account_not_grantable` (AUTH-9 — P-6/I-3 invite/register, P-10/P-28 role-grant target resolves to a service-account principal) |
| 404 | `tenant_not_found`, `member_not_found`, `department_not_found`, `invitation_not_found` (revoke on non-pending), `route_not_found` (unregistered path — `r.NoRoute` handler, RFC 9457) |
| 405 | `method_not_allowed` — registered path, wrong HTTP method (`r.NoMethod` handler, RFC 9457; `Allow` header present) |
| 409 | Conflict/optimistic-lock/race | `slug_already_taken`, `member_already_exists`, `dept_membership_already_exists`, `optimistic_lock_conflict` (echoes current `record_version`), **`workflow_resolution_required`** (§8.8/§8.8.4 — body has `active_workflows`, `workflow_ids`, `allowed_actions: [replace_delegate, stop_workflows]`, WFI-3), **`seat_limit_reached`** (SEAT-1 — body has `licensed_seats`, `active_users`, `pending_invitations`), `invitation_already_exists` (PI-1), `tenant_offboarded` (O-7 on terminal), `conflict` with `details.code = "concurrent_update"` (a deadlock/serialization failure that outlived pgcommon's retries — safe to retry) |
| 499 | Client closed the request | Recorded when the caller disconnected before a response (no body is read) |
| 422 | Domain rule | `cannot_delete_system_department`, `department_not_active_for_tenant`, `invalid_replacement` (§8.8 WFI-5), `invalid_owner_candidate` (O-7 not active member), `assignee_ineligible` (I-13 — `422`, not `409`, per §16 A62), `field_immutable`, `system_name_immutable`, `system_department_cannot_be_retired`, `last_owner_removal` (TM-8 — actor path P-8/P-28) |
| 429 | Invite abuse only (§16 A41) | `reinvite_too_soon` (PI-11, `INVITE_REINVITE_COOLDOWN_MINUTES`), `invite_rate_limited` (PI-12, `INVITE_MAX_PER_TENANT_PER_HOUR`; also the SECURITY-5 per-actor ceiling, `INVITE_MAX_PER_ACTOR_PER_HOUR`). Body includes `retry_after_seconds`. **Quota/API-rate 429 remains gateway + Usage & Metering** (HLD §10.6) |
| 503 | Dependency | `request_timeout` (request deadline, `statement_timeout` or `lock_timeout` during a DB operation — on the request deadline itself the body is gincommon's timeout response), `db_unavailable`, `cache_unavailable` (degraded — cache advisory), `workflow_service_unavailable` (delegate-impact/resolution, WFI-8), `realm_provisioner_unavailable` (P-6 invite, §8.10; also P-34 reset-mfa, §16 OQ-8/F6 — fail-closed, no reconciler), `catalog_unavailable` (Catalog Service departments/plans read-through — `om:plans`/`om:departments` cache empty and the live call also failed; not fail-open), `group_mapping_unavailable` (declared per LLD §17, but `GroupMappingService.resolveMappings` deliberately fails **open** on a cold-cache-plus-live-call-failure per ADR-0007 Action Item 4 — returns an empty resolution, HTTP 200 — so this code is declared but not currently returned by I-10 in practice) |

## 6. Caching

AWS ElastiCache Valkey via `go-redis/v9`. **Advisory only** — Postgres is source of truth; miss/timeout falls through (CACHE-2/CACHE-9). 50 ms operation timeout = miss. All keys tenant-prefixed (CACHE-1). Invalidation post-commit `DEL` (CACHE-6).

### 6.1 Keys

| Key | Value | TTL | Invalidated by |
|---|---|---|---|
| `om:memberships:{tenant}:{user}` | JSON of full I-8 response + `plan_gen` (not returned) | 300 s ±30 s jitter (CACHE-4) | any membership/role/dept write for this user; §8.9 user-deletion cascade; a `PlanCatalogChanged` for the tenant's plan, by generation mismatch (CACHE-11) |
| `om:plans:gen:{plan}` | Event id of the plan's last `PlanCatalogChanged` — read in the same `MGET` as `om:memberships`; an entry stamped with another value is a miss (CACHE-11, LLD rev 2.39) | 24 h | Set by `CatalogConsumer`; never deleted |
| `om:tenant:{tenant}` | JSON tenant (plan, locale, flags, logo_key, branding_enabled) | 600 s | `PATCH /tenants/:id` (P-2); I-2; P-37 logo confirm (evicts after TenantSettingChanged commit, CACHE-6); every committed `tenant-orgm-q`/`billing-orgm-q` projection (post-commit, with `om:locale` + `om:seat_usage`, LLD rev 2.53) |
| `om:roster:{tenant}` | I-21 whole active roster: `[{user_id, roles, department_ids}]`; filters and cursor applied in memory (one DEL retires every filter/page) | 60 s | every membership add/remove/status change, tenant-role grant/revoke/cascade, dept-membership write, owner reassign, JIT assign, GDPR wipe (evicted beside `om:members`) |
| `om:members:{tenant}:{limit}` | P-4 page-1 only (cursorless), `limit=50` only (CACHE-10) | 120 s | any membership add/remove/update for tenant (CACHE-7) |
| `om:dept_members:{tenant}:{dept}` | JSON dept member list | 120 s | any dept_memberships write for tenant+dept |
| `om:locale:{tenant}` | BCP-47 string | 600 s | P-2 with locale change |
| `om:roles:{tenant}` | Role catalog | 600 s | P-13 |
| `om:grm:{tenant}` | Group→dept-role mappings, read through `GroupMappingClient` from Group Mapping Service's GM-I1 (ADR-0007 Wave 2 — `group_dept_role_mappings` table dropped from O&M) | 600 s | Passive expiry only — O&M no longer writes these tables, so nothing evicts this key on write; a stale read can live up to the TTL |
| `om:grm:stale:{tenant}` | Same payload as `om:grm:{tenant}`, second-tier stale-if-error fallback — served when Group Mapping Service is unreachable and the primary key has expired | 24 h | Refreshed on every successful primary-key populate; never explicitly evicted |
| `om:gdm:{tenant}` | Group→department mappings, same read-through/GM-I1 sourcing as `om:grm` | 600 s | Passive expiry only, same rationale as `om:grm` |
| `om:gdm:stale:{tenant}` | Same payload as `om:gdm:{tenant}`, second-tier stale-if-error fallback | 24 h | Refreshed on every successful primary-key populate; never explicitly evicted |
| `om:gtrm:{tenant}` | Group→tenant-role mappings, same read-through/GM-I1 sourcing as `om:grm` — closes a pre-existing gap (this dimension previously had no cache at all) | 600 s | Passive expiry only, same rationale as `om:grm` |
| `om:gtrm:stale:{tenant}` | Same payload as `om:gtrm:{tenant}`, second-tier stale-if-error fallback | 24 h | Refreshed on every successful primary-key populate; never explicitly evicted |
| `om:seat_usage:{tenant}` | `{active, pending, licensed_seats}` | 30 s (CACHE-5) | membership add/remove; invite create/revoke/expire/accept; `TenantSeatsChanged` |
| `om:plans` | Whole plan catalog, read through `CatalogService`/`CatalogAdminClient` from the Catalog Service (Phase 2 read-cutover; `plans` table dropped from O&M in Phase 4) | 600 s | `PlanCatalogChanged` on `catalog-orgm-q` deletes it and `om:plans:stale` (LLD rev 2.39); TTL backstops a lost event (Catalog publishes fire-and-forget). |
| `om:plans:stale` | Same payload as `om:plans`, second-tier stale-if-error fallback (CAT-D4) — served when the Catalog Service is unreachable and the primary key has expired | 24 h | Refreshed on every successful primary-key populate; never explicitly evicted |
| `om:departments` | Whole department catalog, read through `CatalogService`/`CatalogAdminClient` from the Catalog Service (Phase 2 read-cutover; `departments` table dropped from O&M in Phase 4) | 600 s | Passive expiry only, same rationale as `om:plans`. **GAP-G (known, accepted):** `iam-catalog-admin` caches `cat:departments` at **60 s** TTL; this key is **600 s**. Without the Gap-12 SNS active-invalidation path (GAP-021 infra pending), worst-case propagation of a department write is 60 + 600 = **660 s (~11 min)**. Under stale-if-error fallback this extends to **24 h** during a Catalog Admin outage. |
| `om:departments:stale` | Same payload as `om:departments`, second-tier stale-if-error fallback (CAT-D4) | 24 h | Refreshed on every successful primary-key populate; never explicitly evicted |

### 6.2 I-8 Hot-Path Query

`AuthZService.GetMembership` (`internal/core/service/authz_service.go`) no longer touches Postgres directly — it depends only on `port.AuthZRepository`, never `*pgcommon.Pool` (a Clean-Architecture fix landed alongside I-16). The join itself lives in `internal/adapter/outbound/postgres/authz_repository.go`'s `AuthZRepository.FindMembershipProjection`, which runs **one transaction over the same four tables** (`tenant_memberships` ⋈ `tenants` — one fewer table than pre-decomposition, `delegations` dropped, response no longer carries `active_delegations[]`) but as **three scoped queries, not a single `array_agg`/`JOIN` statement**: (1) `tenant_memberships JOIN tenants` for status/plan/locale/mfa/feature-flags, (2) `tenant_roles` filtered to the same `(tenant_id, user_id)`, (3) `dept_memberships` filtered the same way — all `WHERE tenant_id=$1 AND user_id=$2 AND deleted_at IS NULL`. `AuthZService.readFromDB` then composes the response: TR-7's derived `member` role is prepended to the raw `tenant_roles` set (`append([]domain.TenantRoleCode{domain.RoleMember}, row.Roles...)`), department codes are filled in from the `om:departments` catalog cache, and PLAN-6's effective feature-flag set is merged in. `departments` stays **always an array, never null** (I8-4) because the repository initializes it as an empty (non-nil) slice literal, not via SQL `COALESCE` — there is no `array_agg`/`FILTER`/`DISTINCT` in this query at all.

**I8 invariants (I8-1..5):**
- **I8-1** — Authoritative membership projection for AuthZ Enrichment.
- **I8-2** — Cache miss/timeout/outage always resolves from Postgres (CACHE-2).
- **I8-3** — Only active membership returns a result; else `404` (AuthZ treats as "no context → deny").
- **I8-4** — `departments` normalized to `[]`.
- **I8-5** — Successful lookup cached 300 s ± 30 s; invalidated on any membership/role/dept write for that user.

### 6.5 Cache Invariants

- **CACHE-1** — All keys tenant-scoped (mirrors RLS boundary).
- **CACHE-2** — Cache is advisory; Postgres is source of truth.
- **CACHE-3** — Mutations invalidate synchronously (post-commit `DEL`); TTL provides self-healing.
- **CACHE-4** — Membership entries use TTL jitter to prevent stampede.
- **CACHE-5** — Seat-usage short TTL (30 s); SEAT-1 always re-reads Postgres under `FOR UPDATE`.
- **CACHE-6** — Post-commit invalidation only.
- **CACHE-7** — Membership mutations evict **both** per-user (`om:memberships`) and list (`om:members`) projections.
- **CACHE-8** — User-deletion cascade evicts `om:memberships:{tenant}:{user}` for every tenant the user was in (read set from `tenant_memberships` before soft-delete).
- **CACHE-9** — Cache is a performance, not correctness, dependency. Miss/timeout/outage = degraded latency only. `/readyz` reports degraded, stays ready while Postgres is healthy.
- **CACHE-10** — Only P-4 cursorless first page cached, only at default `limit=50`. Other limits/pages bypass cache (avoids `SCAN` for enumerating limit values on invalidation).

## 7. Event Architecture

### 7.1 Inbound (SQS)

**`tenant-orgm-q` ← `iam.tenant.events`** (produced by Realm Provisioner): `TenantIdentityProvisioned` (**signup provisioning backstop**, LLD rev 2.33 — no tenant row → run I-1 from `{tenant_id, owner_user_id, slug, name, plan}`; row exists → no-op; unacceptable payload → DLQ `provisioning_rejected`), `TenantRealmReady` (sets `realm_id`/`realm_type='dedicated'`/`keycloak_shard` together — the payload itself only carries `realm`/`keycloak_shard`, per RP's frozen `TenantRealmReadyPayload`; `realm_type` is hardcoded `'dedicated'` on this handler's side rather than read from a payload field RP never sends, since this event is only ever emitted by RP-2/RP-3, never for a trial. A prior version of the consumer read nonexistent `realm_id`/`realm_type` fields and silently blanked both columns on every real event — fixed), `TenantConverted` (sets `status='active'`, `subscription_started_at=now()`, `plan`; **`feature_flags` untouched** — override survives plan change, T-9), `DirectPaidSignup`, `TrialExpired` (sets `status='trial_expired'`; **no PII scrub yet** — reactivatable during 15-d grace), `TrialReactivated`, `TenantSuspended` (payload `{source}` selects `LifecycleSuspendBillingLapse` vs `LifecycleSuspendOperator`, T-16; defaults to billing_lapse if ever absent, defensive only — RP confirmed the field is always present), `TenantOffboarded`, `TenantReactivated{source=operator}` (new, resolves F1 of the RP↔O&M alignment review — RP-10 reversing RP-14; same handler case as `billing-orgm-q`'s `TenantReactivated`, T-16).

**EVT-18 (missing tenant, LLD rev 2.41 — supersedes the EVT-17 retry):** an event whose tenant has **no row at all** is parked in `pending_tenant_events` and acknowledged — delivery is unordered, so RP's events (e.g. a direct-paid `TenantConverted` from RP-2) can beat the tenant's creation (CD-50). Parking holds the tenant's provisioning advisory lock and re-checks the row, so if I-1 committed meanwhile the event applies at once. I-1 holds the same lock and, after commit, replays the tenant's parked events in `occurred_at` order through the normal projection (EVT-14/16 included); the `parked-events-replay` CronJob (`*/5`) backstops it. A soft-deleted (offboarded) row still drops, as does `TenantOffboarded`. Metrics `iam_org_membership_tenant_events_parked_total` / `_replayed_total`, gauge `iam_org_membership_parked_tenant_events_stale` (alert `IAMParkedTenantEventsStale`). (`TrialTenantProvisioned` is retired — RP replaced it with `TenantIdentityProvisioned`; an in-flight one is acked as an unknown type.)

**`billing-orgm-q` ← `billing.events`** (produced by Billing): `TenantPlanChanged` (`feature_flags` untouched, T-9), `TenantPaymentPastDue` (sets `status='past_due'`; **access unchanged** per HLD §8.10.7), `TenantSubscriptionCancelled` (sets `status='cancelled'` AND `cancelled_at=now()` together, T-11), `TenantReactivated` (rejected as a no-op if already `offboarded`, PAID-1; otherwise clears `cancelled_at` AND `suspension_source` together and resolves the **target status by two conditioned `UPDATE`s, not a hardcoded `'active'`**: `LifecycleReactivatePaid` (`WHERE subscription_started_at IS NOT NULL` → `status='active'`) tried first, falling back to `LifecycleReactivateTrial` (`WHERE subscription_started_at IS NULL` → `status='trial'`) — an operator-suspended tenant that never converted must reactivate to `trial`, not `active`, or it would violate `chk_subscription_started_required`; only valid pre-offboard), `TenantSeatsChanged` (unconditional `licensed_seats` update, SEAT-2). `TenantPaymentPastDue` and `TenantSubscriptionCancelled` for a tenant whose conversion was reverted (`subscription_started_at IS NULL AND trial_plan IS NOT NULL`) are acked as no-ops with a warning (no status, watermark or relay change) rather than failing `chk_subscription_started_required` into the DLQ. For a never-converted trial they still fail and are retried, because they may have overtaken RP's `TenantConverted` (LLD rev 2.67, Billing check C-3).

**`catalog-orgm-q` ← `DepartmentCatalogChanged` / `PlanCatalogChanged`** (produced by Catalog / Admin Config Service on `iam-catalog-events`; filter lists both; LLD §7.1, rev 2.39): `DepartmentCatalogChanged` clears `om:departments`/`om:departments:stale` (no dedup — a repeat `DEL` is harmless). `PlanCatalogChanged` is `processed_events`-deduped (consumer `catalog`), clears `om:plans`/`om:plans:stale`, then sets `om:plans:gen:{code}` to the event id (unknown code → every plan), retiring every cached I-8 projection of the plan's tenants (CACHE-11) — seconds instead of the 600 s + 330 s TTLs. Only `code` is read; `feature_set` is ignored and `tenants.feature_flags` is never written (T-9). Rev 2.39 deleted the former `catalog-orgm-plans-q`, whose consumer merged `feature_set` into `feature_flags`, and fixed the consumed schema (`code`, not `plan_code`). `SQS_CATALOG_ORGM_QUEUE_URL` is required in staging/prod; the queue and subscription are SRE/platform Terraform.

All three queues run the same `internal/adapter/inbound/sqspipeline` pipeline, built in `cmd/server/main.go` via `sqspipeline.NewConsumer(sqspipeline.EnvForQueue(...))`: platform-events' SQS consumer with `events.GlueDecodeCodec` and `events.WithDLQForwarding`, `sqspipeline.RequireDLQ` at startup (a queue with no usable RedrivePolicy is fatal), DLQ (platform-events forwards at `SQS_MAX_RECEIVE_COUNT` 4; the RedrivePolicy's `maxReceiveCount=5` is the backstop), `processed_events` dedup through platform-events' inbox (`consumer/dedup.go`'s `processOnce` over `port.Inbox`; claim first, then the projection, in one transaction), PgBouncer-safe RLS binding, `SQS_HANDLER_TIMEOUT` 20s per handler call, `SQS_DRAIN_TIMEOUT` 15s on shutdown. The pipeline is exercised against floci by `test/integration/pipeline_dlq_test.go`.

**EVT-14 recency guard (§16 A33, tenants projection last-writer-wins):** Every handler compares `event.time` vs `tenants.last_event_at` **under the tenant row lock**. If `event.time <= last_event_at`, skip state change but still record `processed_events` (event stale/reordered — `iam_lifecycle_event_skipped_total`++). Otherwise apply + set `last_event_at = event.time` in the same `UPDATE`. Makes projection commutative under reordering. `last_event_at` **never advanced by API writes** — only consumed events. Tie (`==`) treated as stale.

**EVT-15 future-time clamp (§16 A40, poison-pill guard):** If `event.time > now() + MAX_LIFECYCLE_EVENT_SKEW_SECONDS` (default 300 s), event is **rejected to DLQ** (not applied, `last_event_at` not advanced, **not** recorded in `processed_events`). The library counts the forward on `platform_dlq_messages_total{operation="consume",reason="explicit"}`; `IAMFutureLifecycleEventRejected` pages on any nonzero rate of the reject counter below (a producer's clock is skewed). Mechanism: the handler returns `ErrPoisonPill` and increments `iam_org_membership_consumed_event_rejected_total{reason="future_time_clamp"}`; `internal/adapter/inbound/sqspipeline/dlq.go`'s `routeRejectsToDLQ` forwards the **original** SQS message (`events.SourceMessageFromContext`, body + attributes untouched) through platform-events' `DLQPublisher.SendToDLQ`, then acks. platform-events treats every handler error as retryable, so without this the clamp would be re-evaluated on each redelivery. If the send fails the error is returned and the message stays on the queue; the library then forwards it itself at `SQS_MAX_RECEIVE_COUNT` (4). Inbound consumers also carry platform-events' `events.GlueDecodeCodec` (`events.WithConsumerCodec`), so Glue-encoded upstream envelopes (non-empty `dataschema`) are header-stripped before the handler runs.

**Consumed-event schema validation:** every inbound queue runs `internal/adapter/inbound/sqspipeline/inbound_schema.go`'s `validateConsumed` before `Handle` — the decoded payload is checked against the **embedded** consumed schema for `env.Type` (the same compiled `schemas/*.json` `ValidatingCodec` uses for produced events; no Glue call, works through a Glue outage). It validates this service's own contract (what `asyncapi.yaml` says it relies on), not the producer's Glue schema. Schemas are OPEN, so new producer fields pass. A violation increments `iam_org_membership_consumed_event_rejected_total{reason="schema_violation"}` and goes straight to the DLQ via the same router as EVT-15, without reaching the projection or `processed_events`. An event type with no embedded schema passes through to the consumer, which acks it via `dedup.go`'s `ackUnknown`: logged, recorded in `processed_events`, and counted on `iam_org_membership_unknown_event_acknowledged_total{event_type}` (the old `topic` label was dropped; `IAMUnknownEventType` tickets on a sustained rate). Pipeline order per queue (`inboundHandler`): DLQ routing (`routeRejectsToDLQ`) → consumer span + queue context (`instrumentedHandler`) → schema validation (`validateConsumed`) → `Handle`. `platform_messages_*` is counted by platform-events' consumer around the whole chain.

**EVT-16 tenant-state relay (§16 A61):** Whenever a consumed handler **actually changes `tenants.status` or `tenants.plan`** (post-EVT-14 check), enqueue a **`TenantStateChanged`** event on `iam.membership.events` **in the same `RunInTx`** as the projection UPDATE. Carries `{status, previous_status, plan, previous_plan, changed_at, cause}`. Lets Workflow Service pause/resume/terminate/route without a direct `iam.tenant.events`/`billing.events` subscription. Never fires on stale-skip or no-op.

### 7.3 Outbound (SNS, via `RoutingPublisher`)

Every event is enqueued to `outbox_events` in the business transaction (`eventbus.Publisher.Enqueue`). Events with a subject use `outbox.EnqueueOrdered` keyed `<tenant_id>/<subject>`, after a `pg_advisory_xact_lock(hashtextextended('outbox-order:<key>', 0))` so writers for one key never interleave — one user's events publish in commit order. SNS/SQS delivery is still not ordered end to end, so consumers keep their recency guards. `RoutingPublisher.PublishBatch` always publishes both topic lanes and merges their failures into one `*events.BatchError`; records the outbox runner cannot publish after `OUTBOX_MAX_ATTEMPTS` (5) move to `outbox_dead_letters`.

**`iam.membership.events`:**

| Event | Trigger | Key payload |
|---|---|---|
| `DepartmentMembershipGranted` | User added to dept | `user_id`, `tenant_id`, `department_id`, `level`, `actor_id` |
| `DepartmentMembershipRevoked` | User removed from dept | `user_id`, `tenant_id`, `department_id`, `actor_id` |
| `DepartmentMembershipLevelChanged` | Level changed | `user_id`, `tenant_id`, `department_id`, `previous_level`, `new_level`, `actor_id` |
| `TenantRoleGranted` | Elevated tenant role granted (init, P-28, or JIT GTRM-4). **One event per role_code**, not bulk | `user_id`, `tenant_id`, `role_code`, `actor_id` |
| `TenantRoleRevoked` (§16 A14) | Elevated tenant role revoked (P-28 or removal cascade TR-9). One event per revoked role | `user_id`, `tenant_id`, `role_code`, `actor_id` |
| `MembershipRevoked` (§15.2.2) | User removed from tenant — emitted unconditionally by `MembershipService.RemoveUser` (P-8) and by `ProvisioningService.DeleteMember` (I-5). **Consolidated in this pass**: a second, separate `TenantMembershipRemoved` event previously existed for the Tender-ACL Service alone — that's gone. This one shared event is now consumed by **both** the Delegation Service's cascade queue (ends the departed user's delegation rows) and the Tender-ACL Service's cascade queue (soft-deletes the departed user's ACL overlays) | `tenant_id`, `user_id`, `actor_id` |
| `TenderAssigneeOverridden` | I-13 validate-and-emit — Workflow Service call | `tender_id`, `tenant_id`, `user_id`, `actor_id` |
| `MFAReset` (§16 OQ-8/F6) | P-34 — emitted after `RealmProvisionerClient.ResetMFA` (RP-9) succeeds; sole audit record for the reset (O&M persists no MFA state itself); consumed only by `membership-audit-q`'s catch-all filter | `tenant_id`, `user_id`, `actor_id` |
| `TenantStateChanged` (§16 A61) | Post-EVT-14 status/plan change | `tenant_id`, `status`, `previous_status`, `plan`, `previous_plan`, `changed_at`, `cause` |
| `TenantMembershipsPurged` | Core's tenant-level cascade signal — emitted in **two paths**: (1) paid offboarding: `membership_event_consumer.go` when a consumed `TenantOffboarded` genuinely transitions `tenants.status` to `offboarded` (post-EVT-14), atomically with `WipeTenantChildren`; (2) trial hard-delete: `trial-cleanup` CronJob when a `trial_expired` tenant is past the 15-day grace, atomically with `HardDeleteTenant` via `TxRunner.RunInTx`. Delegation, Tender-ACL, and Group-Mapping consume this on their cascade queues to async-delete their own tenant-scoped rows (ADR-0008 §6.4). **Renamed** from an earlier `TenantOffboarded` relay that violated "one producer per event name". | `tenant_id`, `actor_id` |

**Removed from this topic in this pass** (moved to the standalone Delegation Service's own topic `iam.delegation.events`): `DelegationStarted`, `DelegationEnded`, `DelegationReviewRequested`. Their JSON schemas are deleted from `internal/adapter/outbound/eventbus/schemas/`.

**`iam.tenant.events`:**

| Event | Trigger | Key payload |
|---|---|---|
| `TenantCreated` | New tenant row | `tenant_id`, `slug`, `plan`, `status` |
| `TrialStarted` | Trial signup | `tenant_id`, `plan`, `trial_ends_at` |

O&M publishes **only these two** on `iam.tenant.events`. Lifecycle events O&M consumes on this topic are all Realm-Provisioner-produced.

### 7.3.2 SNS→SQS Fan-out (§16 A60)

`iam.membership.events` consumers: `membership-audit-q` (Audit — no filter, catch-all); `membership-authz-q` (AuthZ — dept/tenant role events + `MembershipRevoked` for cache eviction); `membership-realm-q` (RP — approver make/unmake + admin/owner for `requires-mfa` realm role); `membership-notification-q` (Notification — `DepartmentMembership*`, `TenantRole*`, `MFAReset`, `MembershipRevoked`, `TenantMembershipsPurged` — emails, push/chat cleanup; queue created and filtered by Notification; `iam.tenant.events` → `tenant-notification-q` takes `TenantCreated`, `TrialStarted`, `TenantSettingChanged`, acted on only for `setting=residency_mode`); `membership-workflow-q` (Workflow — `DepartmentMembershipRevoked`/`TenantStateChanged` + `MembershipRevoked` (removed-user cleanup) + `TenantMembershipsPurged` (tenant purge; the only signal for a trial hard-delete), LLD rev 2.34; no longer carries delegation events; `TenderAssigneeOverridden`, `DepartmentMembershipGranted`, `DepartmentMembershipLevelChanged` are NOT in this queue's filter — neither Workflow service handles them, and `TenderAssigneeOverridden` would create a circular echo since it is emitted by O&M in response to a Workflow I-13 call); `membership-entitlements-q` (Entitlements Service — `TenantMembershipsPurged` only, CD-25 — documented in `api/asyncapi.yaml`, queue creation owned by the Commercial team); `membership-usage-q` (Usage & Metering — `TenantMembershipsPurged` only, CD-25 — same ownership). **CD-54 (LLD rev 2.49): `membership-billing-q` retired** — `TenantSeatOverageStarted`/`TenantSeatOverageResolved` events removed; Billing no longer subscribes to membership events for overage enforcement (prepaid seat model — overage cannot occur).

Three sibling-service cascade queues live in the *other* services: `delegation-cascade-q` (Delegation Service — filters `MembershipRevoked` + `TenantMembershipsPurged`), the Tender-ACL Service's equivalent queue (same two event types), and the Group-Mapping Service's equivalent queue (filters `TenantMembershipsPurged` only). One proposed LLM service queue (owned by the LLM team, pending queue creation): `membership-rag-q` (LLM Retrieval & Generation — `TenantMembershipsPurged` + `TenantStateChanged` + `MembershipRevoked`; CD-44 TL decision, LLD rev 2.42 — replaces the earlier `iam-rag-purge-q` / `iam-rag-membership-q` pair; `MembershipRevoked` added rev 2.70, AI team confirmed IAM-1 2026-12-01); LLM Ingestion Service also plans to subscribe to `TenantMembershipsPurged` (queue name TBD — OI-82).

`iam.tenant.events` consumers: `tenant-audit-q`, `tenant-notification-q` (welcome/trial-start emails), `tenant-realm-q` (Realm Provisioner — `TrialStarted` only, seeds its own local trial-expiry sweep; resolves RP-4, no batch "expired trials" endpoint exists or is planned). O&M's own `tenant-orgm-q` is separate — produce/consume disjoint.

Every subscribing queue: `-dlq`, `maxReceiveCount=5`, `processed_events` dedup.

### 7.4 CloudEvents Envelope

`{id (UUID v7), source, tenant_id, trace_id, specversion, time, subject, actor, dataschema, data}`. Governed by `platform-schemagov` — `api/asyncapi.yaml` is design-time source of truth; `schema-gov extract` writes the Draft-07 files directly into `internal/adapter/outbound/eventbus/schemas/*.json` (there is no separate `internal/eventschema/` workspace — this one directory is both the schema-gov output and the `//go:embed`-ed runtime copy); Glue Schema Registry runtime enforcement (ap-south-1). CI: `schema-gov` pip-installed from source (v0.4.0; the GHCR image pull is denied for this repo) for extract → validate → enforce-lifecycle → diff (PR) / register (main).

### 7.5 Event Invariants

- **EVT-4** — `processed_events` PK `(event_id uuid, consumer)` = canonical dedup, claimed through platform-events' `inbox.Store.Process`.
- **EVT-5** — platform-events forwards to the DLQ at receive count 4 (`SQS_MAX_RECEIVE_COUNT`), the RedrivePolicy's `maxReceiveCount=5` backstops it; permanent rejects go on first delivery; never silent drop.
- **EVT-6** — Illegal state transitions rejected (e.g. any move off `offboarded`, PAID-1).
- **EVT-10** — Transactional outbox: business write + event share one `RunInTx`.
- **EVT-11** — Invitation lifecycle is audit-only; acceptance rides existing `TenantRoleGranted`/`DepartmentMembershipGranted` (PI-7).
- **EVT-14** — Recency guard on `tenants` projection (above).
- **EVT-15** — Future-time clamp (above).
- **EVT-16** — Tenant-state relay in same tx as projection UPDATE (above).
