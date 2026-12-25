# Org & Membership (Core) Service — Low-Level Design

## Tender Management SaaS Platform — IAM Subsystem

| Field | Value |
|---|---|
| Document type | Low-Level Design (LLD) |
| Service | `iam-org-membership` (Org & Membership — "Core") |
| Go module | `github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership` |
| Status | Post-decomposition end-state (all four extractions complete) |
| Derived from | `org_membership_lld_5.md` (pre-split monolith, rev ~1.71) |
| Governing deltas | ADR-0007 (`01-hld-delta-decomposition.md`), ADR-0008 (`02-hld-delta-delegation.md`) |
| Base HLD | `IAM HLD v1.41` |
| Sibling LLDs | `iam-lld-catalog-admin-config-service.md`, `iam-lld-group-mapping-jit-config-service.md`, `iam-lld-tender-acl-service.md`, `iam-lld-delegation-service.md`, `iam-lld-realm-provisioner-service.md` (mints the `platform-automation` principal), `iam-lld-token-service.md` (custodies its credential; the AUTH-9 non-member guarantee here is their companion) |
| Deployment stage | In development — nothing deployed to any environment (see §19) |

### Revision history

| Rev | Date | Change |
|---|---|---|
| 2.77 | 2026-12-11 | **LLM Ingestion Service admitted on I-17 as `ingestion-system` principal (I4, pre-purge erasure check).** (1) **New principal** `ingestion-system` (`pkg/requestctx.IngestionSystemPrincipal`, sentinel UUID `00000000-0000-0000-0000-0000000000f1`; `parseBridgedIdentity` maps `x-user-id: ingestion-system` to `IngestionSystemUUID`; `IsIngestionSystem()` added to `RequestContext`; `RejectSystemPrincipal` refuses it on tenant-facing and operator routes). (2) **`ingestionSystemAllowedRoutes`** in `RequireInternalCaller`: exactly `GET /api/v1/internal/tenants/:id/plan-context` (I-17), 403 `insufficient_role` on everything else. Ingestion calls I-17 before purging a corpus to verify tenant status — Option A: `404 tenant_not_found` (offboarded, deleted, or unknown) is treated as "gone" with a 3-day soak window; a stale `200` (cache TTL ≤ 600 s) means retry after cache expiry. (3) **Helm `ingestionCaller`**: `namespace: llm-ingestion-workers`, `serviceAccountName: llm-ingestion-workers-erase`, pod label `app.kubernetes.io/name: llm-ingestion-workers-erase`; enabled in staging and prod; chart fails on empty `podSelector`. Caller is the erase-worker pods only — NOT the ingestion API service or ingest-worker pods (Ingestion reply 2026-12-11 §2). (4) **NetworkPolicy**: pods with `app.kubernetes.io/name: llm-ingestion-workers-erase` in `llm-ingestion-workers`, API port only. (5) **Istio AuthorizationPolicy**: principal `cluster.local/ns/llm-ingestion-workers/sa/llm-ingestion-workers-erase`, GET `*/plan-context`. (6) **Tests**: `TestParseBridgedIdentity_IngestionSystem_MapsToSentinelUUID`, `TestRequireInternalCaller_IngestionSystem_I17_Allowed`, `TestRequireInternalCaller_IngestionSystem_OtherRoutes_Forbidden`, `TestIngestionSystemAllowedRoutes_StableKeys` (pins the allow-list); CD-19 access-matrix test extended (`wantPrincipals`, `podScopedNamespaces`). I-17 caller column updated. §10.2 updated. |
| 2.78 | 2026-12-22 | **ADR-0009 Option C — Company Defined Roles.** `tenant_roles.role_code` (the `tenant_role` Postgres enum) replaced by `role_id uuid NOT NULL` (FK to Catalog roles table, validated app-side via `om:roles:{tenant_id}` cache, CAT-I3). Migration `000015_tenant_roles_role_id` drops `role_code`, drops the `tenant_role` ENUM, adds `role_id` with `uq_tenant_roles_user_role (tenant_id, user_id, role_id) WHERE deleted_at IS NULL`, `idx_tenant_roles_role_id`, and `chk_tr_role_id_not_nil`; also changes `pending_invitations.initial_tenant_roles` from `tenant_role[]` to `uuid[]`. `TenantRoleGranted` and `TenantRoleRevoked` event payloads: `role_code string` → `role_id uuid` + `role_name string`. I-8 `roles` field: `[]TenantRoleCode` → `[]TenantRoleView{role_id, role_name, role_display_name, requires_mfa}`. P-28 ReconcileRoles now accepts `[]uuid` (Catalog role IDs). I-21 filter param: `tenant_role=<name>` → `role_id=<uuid>`. New endpoint: `GET /api/v1/internal/tenants/:id/roles/:role_id/members` (Notification router, Tender Service — list members holding a role UUID). New cache: `om:roles:{tenant_id}` (600 s primary, 24 h stale-if-error); consumer: `RoleCatalogChanged` on `catalog-orgm-q` (inbox-deduped). `RoleCatalogReader` port added. Active endpoint total 49 → **50**. |
| 2.79 | 2026-12-25 | **Platform Token Issuer support: fresh reads on I-17 and I-8, and a principal of its own.** (1) **Fresh reads** — a request with `Cache-Control: no-cache` on I-17 or I-8 reads the database and no cache (not `om:tenant`, not `om:memberships`, not the catalog caches behind role names, department codes, plan defaults and `branding_enabled`), writes none, and the answer carries `X-Read-Consistency: fresh`, on `404 tenant_not_found` / `member_not_found` too. No other answer carries the header. The live Catalog calls of a fresh read are bounded to 500 ms and degrade as in §6.4, with no stale fallback. Without the request header nothing changes (CACHE-12). (2) **New principal** `token-issuer-system` (`x-user-id` `00000000-0000-0000-0000-0000000000b2`), I-17 and I-8 only, `403` elsewhere (`tokenIssuerSystemAllowedRoutes`), reserved against membership and tenant-facing routes. (3) **Mesh** — Helm `tokenIssuerCaller` (`ns/platform-token-issuer/sa/platform-token-issuer`, pod label `platform-token-issuer`), **disabled in every environment**: the issuer is not deployed. No schema, event or error-code change. |
| 2.76 | 2026-12-10 | **Automation principal gap closed (Option A, §6.2.3.10).** (1) **New column** `tenants.automation_principal_id uuid NULL` (migration `000014_automation_principal_id`) stores the Keycloak service-account user UUID (sub) of the tenant's `platform-automation` principal — the UUID that appears as `x-user-id` on every automated call. A partial index `idx_tenants_automation_principal_id` covers non-null, non-deleted rows. (2) **I-8 synthetic projection:** when `FindMembershipProjection` returns no row (AUTH-9: the automation principal has no `tenant_memberships` row by design), `AuthZService.GetMembership` now calls `AuthZRepository.IsAutomationPrincipal` — a single `EXISTS` query on `tenants.automation_principal_id`. On match it returns a synthetic `MembershipProjection` with `is_automation_principal: true` and empty `roles`/`departments`/`feature_flags` instead of `404 member_not_found`. LLM and Workflow can branch on this field to authorise W-4, W-7 and automatic outline release. (3) **New route I-23** `PUT /api/v1/internal/tenants/:id/automation-principal` body `{keycloak_sub: uuid}` — Realm Provisioner calls this after every `mintPlatformAutomation` succeeds (RP-1/RP-2/RP-3/RP-4). Idempotent — a re-mint with a new sub just overwrites. `204` on success; `404 tenant_not_found` when the row does not exist or is soft-deleted. `iam-system` principal; admitted via the existing same-namespace NetworkPolicy rule (Realm Provisioner shares the `iam` namespace). `TenantService.SetAutomationPrincipalID` delegates to `TenantRepository.SetAutomationPrincipalID`. (4) **Realm Provisioner wiring (cross-service):** `port.OrgMembershipClient` gains `SetAutomationPrincipalID`; `orgmembership.Client` implements it; `ProvisioningService.WithOrgMembership` wires it; all four mint paths (ProvisionTrial, ProvisionDirect, Convert, RevertConversion) call `setAutomationPrincipal` after commit — **fail-open** (a failure logs a warning, never blocks provisioning; for ProvisionTrial/ProvisionDirect the O&M tenant row may not yet exist since it is created by the async `TenantIdentityProvisioned` consumer, so a 404 is expected and silently ignored; the registration is retried at Convert time when the row is guaranteed live). Active endpoint total 49 → **50**. |
| 2.75 | 2026-12-05 | **Tenant logo uploads accept png and jpeg only (Notification reply to IAM §3, option (c)).** `image/webp` is dropped from P-36 validation and presign content-type binding and from the P-37 HEAD check (webp now answers `400 validation_error` / `invalid_content_type` at presign and `invalid_logo_object` at confirm, the object is deleted); Outlook desktop cannot render webp in email. 1 MB limit unchanged; SVG still refused. Branding readers use I-17 `branding_enabled && logo_key != null`. Supersedes the webp mention in rev 2.73. |
| 2.74 | 2026-12-05 | **Notification presents its own `notification-system` principal instead of `iam-system` (Notification reply to IAM §5, accepted).** (1) **New principal** `notification-system` (`pkg/requestctx.NotificationSystemPrincipal`, sentinel UUID `00000000-0000-0000-0000-0000000000e1`; `parseBridgedIdentity` maps `x-user-id: notification-system` to it; `IsReservedSystemPrincipal` blocks it from ever being enrolled). (2) **`notificationSystemAllowedRoutes`** in `RequireInternalCaller`, built the same way as `commercialSystemAllowedRoutes` and `llmSystemAllowedRoutes`: exactly `GET` I-21 (`*/members`), I-17 (`*/plan-context`), I-9 (`*/locale`) and I-8 (`/users/:id/memberships`), 403 `insufficient_role` on everything else. `RejectSystemPrincipal` refuses it on tenant-facing and operator routes like the other three reserved principals. Other non-IAM principals gain nothing: `commercial-system` still reaches I-11/I-17/I-18, `llm-system` I-8 only. (3) **I-11 is no longer a Notification route (CD-54):** Notification reads `slug`, `display_name`, `logo_key`, status, plan and `residency_mode` from I-17, so the I-11 description no longer says its router reads it as `iam-system`; the allow-list omits I-11. (4) **Supersedes** the rev 2.72 statement that I-21 is `iam-system` only ("no new system principal"). No mesh change: the Istio `notificationCallers` rule and NetworkPolicy already admit only the `notification-router` principal/pods on these four routes. No metric or log label carries the role value, so metrics-lint is unaffected. Tests: `TestNotificationSystemAllowedRoutes_StableKeys`, `TestRequireInternalCaller_NotificationSystem_*`, `TestRejectSystemPrincipal_Notification*`, and the CD-19 matrix in `test/helm` (comment only). |
| 2.73 | 2026-12-05 | **Tenant branding: Org & Membership owns the tenant logo and display name (decision 2026-12-05).** (1) **Storage:** migration `000013_tenant_logo_key` adds `tenants.logo_key text` (NULL = none) with `tenants_logo_key_scoped` (`logo_key LIKE 'tenants/<id>/branding/logo-%'`, length ≤ 512). The display name needs no new column: it is `tenants.name`, served as `display_name` (P-1, I-17). (2) **Upload, presign then confirm, like User Profile's signature:** new **P-36** `POST /api/v1/tenants/:id/branding/logo/presign` (`{content_type, byte_size}`; `image/png`/`image/jpeg` only (rev 2.75: WebP dropped), 1..1 048 576 bytes; SVG refused because it can carry script) returns a short-lived presigned PUT for a fresh `tenants/<tenant_id>/branding/logo-<uuid>`, with content-type and length bound into the signature; new **P-37** `POST …/branding/logo/confirm` (`{object_key}`) HEADs the object (exists, allowed type, ≤ 1 MB; a wrong object is deleted), writes `logo_key`, and returns the tenant. Both are `tenant_owner` or `tenant_admin` only (`403 insufficient_role` otherwise), behind the usual tenant-lifecycle gates (read-only/suspended tenants refused). `object_key` must be a key of this tenant (`400 invalid_object_key`). Replaying a confirm for the current logo is a no-op; replacing a logo deletes the previous object after commit, best effort. New adapter `internal/adapter/outbound/s3` (`port.TenantLogoStore`), env `BRANDING_S3_BUCKET` (required in production, 503 `dependency_unavailable` on P-36/P-37 when unset) and `BRANDING_PRESIGN_EXPIRY_SECONDS` (30..900, default 300); IAM grant `TenantLogoObjects` scoped to the branding prefix. (3) **Plan check:** both routes refuse with `403 feature_not_entitled` when the effective `custom_branding` is `none`: the plan's `custom_branding` (Catalog, `om:plans`) overridden by the tenant's `feature_flags.custom_branding` (O-4), the same per-key replacement as PLAN-6. Fail-closed: no plan row and no override is `503 catalog_unavailable`. (4) **Downgrade:** the stored `logo_key` is kept; P-1, P-2, P-37 and I-17 add `branding_enabled` (effective `custom_branding` is not `none`) and readers MUST NOT show `logo_key` when it is `false`. On a Catalog outage the reads report `false` (logo hidden) rather than fail. (5) **Reads:** I-17 returns the real `logo_key` (was always `null`) and `branding_enabled`; P-1 gains `display_name` (same value as `name`), `logo_key` and `branding_enabled`. (6) **Event and audit:** a confirm that changes the logo emits `TenantSettingChanged` (`setting=logo_key`, `old_value`/`new_value` the S3 keys, `""` when none) on `iam.tenant.events` and a `config.tenant_setting.changed` audit entry (`metadata.logo_key={old,new}`), in the confirm's transaction. Consumers act only on named settings (Notification and AuthZ Enrichment on `residency_mode`, Entitlements on `feature_flags`), so the new value is ignored by all of them; no schema change (`setting` is a free string). (7) **Cache:** `om:tenant:{tenant}` is evicted after commit (feeds P-1, P-35, I-17). Live endpoint total 46 → 48 (P-36, P-37). |
| 2.72 | 2026-12-05 | **Notification hand-off (5 Dec 2026) — new I-21 member list, I-17 gains `slug`/`display_name`/`logo_key`, `notification-router` admitted, fan-out rows recorded.** (1) **New I-21** `GET /api/v1/internal/tenants/:id/members?tenant_role=&department_id=&status=active&cursor=&limit=` (Notification C-IAM-5): the active members' `user_id`s for the Notification router, filtered by `tenant_role` (`tenant_owner`\|`tenant_admin`\|`tender_admin`), by `department_id`, or neither; **one route, at most one filter** (both → `400 conflicting_member_filters`; other role → `400 invalid_tenant_role`; `status` only `active`). Response `{items:[{user_id}], next_cursor?}`, ordered by `user_id`, opaque keyset cursor, `limit` 1..100 default 50, `404 tenant_not_found`. User ids only: contact data is User Profile's. Path tenant bound as the RLS tenant (`tenantScoped`); `iam-system` principal only (no new system principal) — superseded in rev 2.74: Notification now calls as `notification-system`. **Cache `om:roster:{tenant}` (60 s)**: the cached unit is the tenant's whole active roster (user, elevated roles, department ids), filters and cursor are applied in memory, so one `DEL` retires every filter/page and no `SCAN` is needed; evicted post-commit with `om:members` on every membership add/remove/status change, tenant-role grant/revoke/cascade, dept-membership assign/level-change/remove, owner reassignment, JIT assignment and GDPR wipe (these writes are the `TenantRole*`, `DepartmentMembership*`, `MembershipRevoked` events Notification consumes). (2) **I-17 adds `slug`, `display_name` (the tenant `name`) and `logo_key`** (Notification C-IAM-6, decision: extend I-17 rather than a summary route). **`logo_key` is always `null`**: this service stores no tenant logo, so the field is reserved until its owner and write path are decided. (3) **Helm `notificationCallers`** (base off; on in dev, staging, prod): ServiceAccount `notification-router`, pod label `app.kubernetes.io/name: notification-router`, namespace `notification`; admitted by principal and pod, never by namespace, so `notification-api` and `notification-dispatcher` get nothing; Istio GET `*/members`, `*/plan-context`, `*/locale` (`notPaths` `/api/v1/tenants/*`, `/api/v1/operator/*`) and GET `*/memberships` (`notPaths` `/api/v1/tenants/*`) = I-21, I-17, I-9, I-8; CD-19 access-matrix test extended. (4) **Fan-out registry (docs only):** `iam-membership-events` → `membership-notification-q`: `DepartmentMembershipGranted`/`Revoked`/`LevelChanged`, `TenantRoleGranted`/`Revoked`, `MFAReset`, `MembershipRevoked`, `TenantMembershipsPurged`; `iam-tenant-events` → `tenant-notification-q`: `TenantCreated`, `TrialStarted`, `TenantSettingChanged` (Notification acts only on `setting=residency_mode`). Notification creates both queues and the `aws:SourceArn` restriction. |
| 2.71 | 2026-12-04 | **Operator console reads O-8, O-9, O-10 (frontend handoff `iam-operator-handoff.md`, OP-FE-Q7/Q8/Q9; Q10/Q11 answered, no change).** The platform operator console (spec screens O1-O4) has no tenant token, so P-1 and P-4 are unreachable to it. Three read-only routes under `/api/v1/operator/*`, `platform_operator` only, same gate as O-4/O-7 (`RequireOperatorRole` + `requireOperator`): **O-8** `GET /operator/tenants` (list/search: `status`, `plan`, `ownerless=true`, `q`, `limit`, `cursor`; cross-tenant, read through the BYPASSRLS sysPool like I-16/PUB-1, no path tenant, so the gateway sends the nil-UUID `x-tenant-id`); **O-9** `GET /operator/tenants/:id/feature-flags` (the override delta plus the `record_version` O-4 requires; the path tenant is the RLS tenant); **O-10** `GET /operator/tenants/:id/members` (active members, `user_id` and `roles` only, no names: User Profile's batch lookup is tenant-scoped; keyset cursor as P-4). New `OperatorQueryService`, `port.OperatorTenantReader`, `OperatorQueryHandler`; the P-4 limit/cursor parsing moved to a shared helper, behaviour unchanged. New 400 codes `invalid_status_filter`, `invalid_plan_filter`, `invalid_ownerless_filter`, `invalid_query`. **Not changed, decided:** O-7 takes no `record_version` (it is idempotent by design, step 3 `ON CONFLICT DO NOTHING` and step 4 an unconditional clear, so a double-submit converges and there is no lost update to guard); O-4 already requires it. O-4 is audited as `config.tenant_setting.changed` (actor `user`); O-7 reaches Audit Log through the existing `TenantRoleGranted` bus event as `membership.role.granted` (actor `user`, the operator's platform-realm `sub`). Endpoint count 42 to 45 (3 operator reads); no schema change, no new event, no new audit entry type. |
| 2.70 | 2026-12-01 | **LLM API (Retrieval & Generation Service) admitted on I-8 as `llm-system`; `membership-rag-q` subscriber table corrected.** New Helm `llmApiCaller` block (base off; on in dev, staging and prod): NetworkPolicy ingress peer — namespace `tender-app` AND pod label `app.kubernetes.io/name: llm-retrieval-generation` — API port only; the chart fails on an empty `podSelector`. Admitted by ServiceAccount principal and pod label, never by namespace alone: `tender-app` is shared with the Tender Service (IAM-1). Istio AuthorizationPolicy (staging/prod): principal `cluster.local/ns/tender-app/sa/llm-retrieval-generation`, GET `*/memberships`, `notPaths /api/v1/tenants/*` — same path restriction as `llmWorkersCaller`. AuthorizationPolicy render guard updated to count `llmApiCaller.enabled`. Access-matrix test `wantPrincipals` gains the new principal. App layer unchanged: `llmSystemAllowedRoutes` already limits the `llm-system` principal to I-8 (both Workers and API send the same headers). AsyncAPI `api/asyncapi.yaml` fan-out table corrected: `membership-rag-q` row now lists all three event types the AI team will subscribe to — `TenantMembershipsPurged`, `TenantStateChanged` and `MembershipRevoked` (AI team confirmed, IAM-1 2026-12-01; the row named only the first two since rev 2.42). No endpoint, schema, event or middleware change. |
| 2.69 | 2026-11-29 | **LLM Workers admitted on I-8 as a new `llm-system` principal (LLM Workers gap IA-3; IA-4 answered).** The `llm-workers` Temporal workers have no user request, so they re-read a principal's memberships through I-8 before each section. No rule admitted them: the NetworkPolicy and Istio policy had no `llm-workers` peer, and `RequireInternalCaller` accepted only `iam-system` (every internal route, writes included) and `commercial-system` (I-11/I-17/I-18). Handing the workers `iam-system` would have opened every internal write. **New principal** `llm-system` (`requestctx.LlmSystemPrincipal`, sentinel UUID `…00d1`, reserved in `domain.IsReservedSystemPrincipal` so it can never be enrolled): sent as `x-user-id: llm-system` and `x-tenant-roles: llm-system`, with `x-tenant-id` and `?tenant_id=` set to the target tenant. `llmSystemAllowedRoutes` admits it on **I-8 only** (pinned by `TestLlmSystemAllowedRoutes_StableKeys`); `RejectSystemPrincipal` refuses it on tenant-facing and operator routes like `iam-system`. **`commercial-system` is now refused there too** (role or `…00c1` sentinel): AUTH-5 previously covered `iam-system` only, so all three reserved principals are now internal-only. **Helm:** new `llmWorkersCaller` (base off; on in dev, staging and prod), admitted **per ServiceAccount and per pod, never per namespace** (like the Signup BFF), so nothing else placed in `llm-workers` gets anything. The names are ours, for the LLM team to implement: every worker Deployment runs as ServiceAccount **`llm-workers`** and carries the pod label **`app.kubernetes.io/name: llm-workers`**. NetworkPolicy: pods with that label in `llm-workers`, API port only; the chart fails on an empty `podSelector` (dev has no Istio, so this is its only network gate). Istio: the principal `cluster.local/ns/llm-workers/sa/llm-workers`, GET `*/memberships` with `notPaths` `/api/v1/tenants/*` (§10.2). The access-matrix test pins both. The AuthorizationPolicy render guard now also counts `tenderCaller` and `llmWorkersCaller`. **IA-4 (no change):** `x-plan` is I-8's `plan`, one of `starter`/`pro`/`enterprise` (`tenant_plan` enum); AuthZ Enrichment sources it from I-8, not I-17. Endpoint count unchanged. |
| 2.68 | 2026-11-29 | **Entitlements reconciler admitted on I-17 at L4 (Entitlements hand-off 2026-11-29, their PR #14 / LLD 1.29).** Entitlements' reconciler CronJobs (`catalog-refresh`, `override-expiry`, `addon-expiry`) now recompute tenants and read I-17. They run in namespace `commercial` under the same SA, `commercial-entitlements`, but carry the pod label `app.kubernetes.io/name: commercial-entitlements-reconciler`: the server's label is its Service selector, so Job pods cannot reuse it. The NetworkPolicy admitted only the server label, so their I-17 calls were dropped at L4. New Helm `commercialCallers.entitlements.reconcilerPodSelector` (default that label) renders a second peer in the Entitlements ingress rule: same namespace, API port only. An empty selector does not render, so the namespace is never admitted by itself. The Istio principal rule is unchanged: it already admits the shared SA, on GET `*/plan-context` only. `test/helm/access_matrix_test.go` now requires `commercial` to be admitted for exactly the two labels, both present. §10.2 updated. No code or API change. |
| 2.67 | 2026-11-28 | **Billing compatibility check C-1 to C-3 (Billing hand-off 2026-11-28, against `b7a2410`).** (1) **C-1 — `om:seat_usage` is documented as the 30 s read-through cache it is.** §6.1 and CACHE-5 said `SeatUsage` (P-27/I-11) never read the key; the code has read and filled it (30 s TTL, PERF-4) all along. The docs now say so, and that if an eviction fails P-27 and I-11 can be up to 30 s stale (Billing accepts this for `BIL-SEAT-3`; SEAT-1 re-reads Postgres `FOR UPDATE` and is unaffected). New unit test `TestMembership_SeatUsage_CacheMissHitAndEvictionOnMembershipWrite`. No code change. (2) **C-2 — AsyncAPI no longer names Billing as a producer on `iam-tenant-events`.** `TenantSuspended` comes from Realm Provisioner (`source: billing_lapse | operator`); Billing publishes only on `billing.events`. Fixed in the `iamTenantEvents` channel, the `sqsTenantAudit` server and the tenant-audit operation descriptions. (3) **C-3 — a cancel or past-due event for a reverted conversion is acked as a no-op.** `TenantSubscriptionCancelled`/`TenantPaymentPastDue` for a tenant reset by an RP-4 conversion revert used to fail `chk_subscription_started_required`, be retried and land in `billing-orgm-q-dlq`. The projection lock now also reads `subscription_started_at IS NULL AND trial_plan IS NOT NULL` (`TenantProjectionLock.RevertedConversion`; `trial_plan` is recorded only at conversion and survives the revert), and the consumer acks such an event (recorded in `processed_events`) with a warning: no status, `cancelled_at` or watermark change, no EVT-16 relay. **A trial that never converted is deliberately excluded:** there the event may have overtaken RP's `TenantConverted` on `tenant-orgm-q` (unordered across queues, CD-50), so it still fails and is retried (or stays parked, EVT-18) until the conversion lands; acking it would leave a cancelled tenant `active`. Billing no longer sends these around a revert; this hardens Core against a future producer slip. Postgres tests `TestConsumer_BillingEventForRevertedConversion_AckedAsNoOp` and `TestConsumer_CancelBeforeTenantConverted_RetriedThenApplies`. Also C-1 doc precision: the `invitation-expiry` sweep does not evict `om:seat_usage`, so expiries show in P-27/I-11 within the 30 s TTL. |
| 2.66 | 2026-11-26 | **Entitlement-service compatibility fixes: `trial_ends_at` added to I-17; `SubscriptionStatus → EntitlementState` mapping documented; O-4 `TenantSettingChanged` integration confirmed and documented (commercial-entitlements compatibility check GAP-1/2/3).** (1) **GAP-1 — `trial_ends_at` on I-17:** `GetPlanContext` now conditionally includes `trial_ends_at` in the response when `tenants.trial_ends_at IS NOT NULL` (i.e. `status ∈ {trial, trial_expired}`); the key is omitted entirely for non-trial tenants (no `null` in JSON). The I-17 response field set is now `{tenant_id, plan, status, licensed_seats, feature_flags, residency_mode, record_version, trial_ends_at?}`. Two handler tests added: `TestGetPlanContext_TrialTenant_IncludesTrialEndsAt`, `TestGetPlanContext_ActiveTenant_OmitsTrialEndsAt`. Swagger, docs.go, swagger.json, AsyncAPI, README, ARCHITECTURE, and this table updated. `trial_profile` is **not** added here — it does not exist in this service's domain/DB; `commercial-entitlements` already owns trial profiles via its own `tenant_trial_assignments` table (ENT-O3 / `TrialRepository.GetAssignment`); the `TrialProfile *string` field on `TenantSubscription` was dead code and has been removed on the entitlements side. (2) **GAP-2 — `SubscriptionStatus → EntitlementState` canonical mapping:** documented in `.claude/api-caching-events.md`: `past_due → EntitlementStateGracePeriod` (billing delinquency, within grace window); `cancelled → EntitlementStateGracePeriod` (cancellation, within `SUBSCRIPTION_GRACE_DAYS`); `trial_expired → EntitlementStateSuspended` (trial lapsed). Any future rename of a Core status value must update `mapSubscriptionState` in `commercial-entitlements` in sync. (3) **GAP-3 — `feature_flags[]` / O-4 / `TenantSettingChanged` integration confirmed:** `SetFeatureFlags` (O-4) already publishes `TenantSettingChanged` on `iam.tenant.events` atomically in the write tx (confirmed in `operator_service.go`). `commercial-entitlements`'s `tenant-entitlements-q` consumer receives this and triggers a Recompute to pick up the updated effective feature set via I-17 `feature_flags[]`. AsyncAPI updated: `sqsTenantEntitlements` server, `tenantEntitlementsQueue` channel, and `receiveTenantEntitlements` operation added; `iamTenantEvents` fan-out table updated. I-17 and O-4 entries in `.claude/api-caching-events.md` updated to document the full integration contract. |
| 2.65 | 2026-11-25 | **A conversion revert restores the trial plan and seats (Billing's answer to the revert plan/seats question, 2026-11-25; decisions 2026-11-25).** Billing keeps its §8.2 step 3: it sends no `billing.events` after a reversal, and `TenantPlanChanged` couldn't carry a trial plan anyway (Billing never knew it; the schema needs `previous_plan` and a change-request `billing_ref`). So Org & Membership resets both in the same update path as the rest of the revert. New column `tenants.trial_plan` (migration `000012_trial_plan`): the `TenantConverted`/`DirectPaidSignup` projection (`LifecycleActivatePaid`) saves the old `plan` there when it converts a `trial`/`trial_expired` tenant. `TrialReactivated(reason=conversion_revert)` now, in its single `LifecycleRevertConversion` UPDATE, also sets `plan` to `trial_plan` and `licensed_seats` to the trial allowance (`domain.DefaultTrialSeats` = 10, T-8; members over it are kept, the cap only blocks invites), and raises `seats_last_event_at` and `plan_last_event_at` to the event's `time` (`GREATEST`), so a paid `TenantSeatsChanged`/`TenantPlanChanged` committed before the reversal and delivered after it is skipped (Billing's request). **No trial plan recorded:** the current plan is kept and a warning is logged — the original can't be determined reliably, so no synthetic fallback (such as `starter`) is assigned; expected only for tenants converted before this change, of which there are none in production. `TenantProjectionLock.TrialPlan` (read under the same `FOR UPDATE`); the EVT-16 relay carries the restored plan. Billing's floor `BIL-SEAT-3` ("never below seats in use") does not apply: the tenant is no longer paying. Entitlements resets its own trial profile and allocations on the same `TrialReactivated(conversion_revert)` (Billing is raising it with them). `trial_signup_ledger_test` now rolls back every migration by count. |
| 2.64 | 2026-11-25 | **Shared trial realm name is configured: `SHARED_TRIAL_REALM` (default `trial`), used consistently by producers and consumers (decision 2026-11-25, on Realm Provisioner's note in their RP-14 reply).** I-1 (both paths: the HTTP handler and the `TenantIdentityProvisioned` backstop) recorded a hard-coded `realm_id='trial'`, and the rev 2.60 `TrialReactivated` reset did the same, while Realm Provisioner reads `SHARED_TRIAL_REALM`. An environment that set RP's value to anything else would have had PUB-1 name the wrong realm, and RP-4's welcome emails waiting the full 5 minutes. Both now resolve the name from `SHARED_TRIAL_REALM` (`domain.SharedTrialRealm`: trimmed, empty → `domain.DefaultSharedTrialRealm` = `trial`) via `ProvisioningService.WithSharedTrialRealm` and `MembershipEventConsumer.WithSharedTrialRealm`, wired in `cmd/server` and in `cmd/reconciler` (parked-event replay). Helm `env.SHARED_TRIAL_REALM: "trial"` reaches the Deployment and the CronJobs. No behaviour change at the default. `keycloak_shard` stays the constant `shard-0`: there is no shared shard configuration. The column default (`realm_id DEFAULT 'trial'`) is unchanged; I-1 always sets the value explicitly. |
| 2.63 | 2026-11-25 | **`TrialReactivated.new_trial_ends_at` is the authoritative trial end (decision 2026-11-25, on Realm Provisioner's recommendation, their reply to RP-14 Q3).** It is the date RP's trial-expiry sweep (RP-C1) enforces; computing our own from the plan let the two services end the trial on different days (RP-4 sends revert + 14 days, RP-10 the caller's date or +30 days), so the web shell's trial banner could disagree with the actual lock-out. Consumers now store `new_trial_ends_at` as `trial_ends_at` when it is present and a valid RFC 3339 instant (non-zero; normalised to UTC), for both `conversion_revert` and `trial_reactivation`. Only an absent or malformed value (unparsable, date-only, zero, not a string) falls back to `now() + trial_duration_days` of the current plan; a malformed one is logged. When the date is used there is no pre-tx plan peek and no Catalog call, so a Catalog outage no longer blocks such an event, and the rev 2.62 plan-changed retry does not apply. `TenantLifecyclePatch.TrialEndsAt`; both trial UPDATEs use `COALESCE($3::timestamptz, now() + make_interval(days => $2))`. Consumed schema `TrialReactivatedPayload` declares `new_trial_ends_at` as a plain string (no `format`, so a malformed value falls back rather than being dead-lettered). The date is taken as sent, so it is no longer guaranteed to extend the previous window (HLD TRIAL-7's "monotonic" wording is superseded for this event: RP is authoritative). |
| 2.62 | 2026-11-25 | **EVT-14: plan changes get their own recency watermark, `tenants.plan_last_event_at` (migration `000011_plan_last_event_at`).** `TenantPlanChanged` shared `last_event_at` with every other lifecycle event. If Billing sends a plan change after a conversion reversal (proposed to Billing 2026-11-25), it is stamped later than Realm Provisioner's `TrialReactivated`; delivered first, it made the revert stale, so the rev 2.60/2.61 handling (realm reset, back to trial) was skipped and the tenant stayed `active` on the deleted realm — RP-14 again, with the event recorded as processed. Now `TenantPlanChanged` is guarded by, and advances, `plan_last_event_at` only, as `TenantSeatsChanged` does with `seats_last_event_at` (BL-OQ-2). `TenantConverted` and `DirectPaidSignup` stay on `last_event_at` but also set `plan`: they apply their plan only when newer than `plan_last_event_at` (otherwise keep the current plan and still apply the status change) and advance it when they do, so an older conversion can't overwrite a newer plan change. New port method `SetPlanLastEventAt`; `TenantProjectionLock.PlanLastEventAt`. Three consequences handled in the same change (invariant review): (a) **EVT-16 `changed_at` stays monotonic** — it is the newest of the event `time`, `last_event_at` and `plan_last_event_at`, so a relay never goes backwards behind one on the other clock; (b) **a plan-less `TenantConverted`/`DirectPaidSignup`** (older RP versions) keeps the current plan and no longer advances `plan_last_event_at`, so it cannot make an earlier real `TenantPlanChanged` stale; (c) **`TrialReactivated` retries when the plan changed since its pre-tx peek** — its trial length is resolved for the peeked plan, and if the locked row's plan differs (a `TenantPlanChanged` committed in between) the event is redelivered and resolved again (`errPlanChangedSincePeek`, live and parked replay alike). The migration is numbered `000011`, not `000001`: `000001`–`000010` were used before the #66 squash, and a database still stamped with one of those versions would otherwise skip it silently instead of failing loudly. It only adds a nullable column (no grant change, table-level grants cover it). |
| 2.61 | 2026-11-25 | **`TrialReactivated.reason`: an RP-4 conversion revert undoes the conversion.** `TrialReactivated` is sent both by RP-10 (in-grace trial reactivation) and by RP-4 (conversion revert), and carried nothing to tell them apart. The consumer now reads an optional `reason` (`trial_reactivation` \| `conversion_revert`, proposed to Realm Provisioner 2026-11-25). On `conversion_revert`, after the rev 2.60 realm reset, the new `LifecycleRevertConversion` sets `status='trial'`, a fresh `trial_ends_at` (plan `trial_duration_days`, as before), and clears `subscription_started_at` (and `cancelled_at`/`suspension_source`); `trial_reactivation_count` is neither checked nor incremented, because a revert is not a second trial (TRIAL-5/T-14 apply to RP-10 only). This fixes three revert leftovers: a tenant that had used its one reactivation stayed `active`; the tenant still read as converted (OM-4 `trial_ends_at` + `subscription_started_at`); and a later `TenantReactivated` derived `active` instead of `trial`. A missing reason (what RP sends today), `trial_reactivation`, or an unknown value keeps the capped rev 2.60 behaviour; an unknown value is logged. `plan` is unchanged by the revert (Billing's to reset). Consumed schema `TrialReactivatedPayload` gains optional `reason` (string, no enum, so a new value is never dead-lettered). No migration, route or produced-event change. |
| 2.60 | 2026-11-25 | **RP-14 (Realm Provisioner open item): PUB-1 follows a tenant back to the shared trial realm after an RP-4 conversion revert.** RP-4 deletes the dedicated realm and emits `TrialReactivated`, but the projection only restored the trial status and window and left `realm_id`/`realm_type` on `tenant-<slug>`/`dedicated`, so PUB-1 kept sending the workspace's users, and RP-4's welcome links, to a realm that no longer exists. The `TrialReactivated` projection now first resets `realm_id='trial'`, `realm_type='shared'`, `keycloak_shard='shard-0'` (the I-1 defaults, `domain.SharedTrialRealmID`/`SharedTrialKeycloakShard`) in the same transaction, then applies the trial reactivation. The reset does not depend on the TRIAL-5 cap (T-14): a tenant that already used its one reactivation is still in the shared realm on RP's side after a revert. For RP-10's in-grace reactivation the tenant is already on the shared realm, so nothing changes. EVT-14 already orders it against `TenantRealmReady` (same `last_event_at` watermark). `om:tenant` is evicted after commit as for every projection; PUB-1 reads Postgres directly. No schema, event or route change. |
| 2.59 | 2026-11-24 | **`delegationcheck` wire-format aligned with iam-delegation rename.** `deptDelegateResponse.DelegateID`'s JSON tag changed from `delegate_id` to `delegate_user_id` to match iam-delegation's renamed HTTP response field (cross-service HLD compatibility audit). The Go field name, the `DelegationCheckClient` port contract, and all business logic are unchanged — struct tag only. Unit test mock response key (`http_client_test.go`) updated to match. No LLD rule or invariant changed. |
| 2.58 | 2026-11-24 | **Web-shell IAM-screens asks (OM-1, OM-2, OM-6, OM-7).** (1) **OM-1:** new `403 member_suspended` for a caller whose membership is suspended — P-35 (was `insufficient_role`) and `RequireActiveMembership` on every `/tenants/:id/*` route (was the generic `403 FORBIDDEN`). A non-active, non-suspended row keeps `insufficient_role` on P-35 and `FORBIDDEN` on the gate; no row keeps `404 member_not_found` on P-35. (2) **OM-2:** P-1 sends `Cache-Control: no-store`, and P-1 and P-35 return `read_only_until` (RFC 3339) for a `cancelled` tenant — `cancelled_at + SUBSCRIPTION_GRACE_DAYS` (CD-23, T-11), when Core suspends the tenant; omitted in every other state. Computed server-side from the same setting I-16 uses (`TenantService`/`SessionContextService.WithSubscriptionGraceDays`). No schema change. (3) **OM-6 (HLD §6.4):** granting or revoking `tenant_owner` or `tenant_admin` is `tenant_owner`-only — P-28 refuses the delta and P-6 refuses `initial_tenant_roles` containing either role with `403 insufficient_role` when the caller is not `tenant_owner`; a `tenant_admin` may still reconcile `tender_admin`. AUTH-2 amended. (4) **OM-7:** PUB-1's 254 limit counts Unicode code points, not bytes. (5) **HLD §6.4 extended to membership lifecycle (TL decision 2026-11-24):** when the target currently holds `tenant_owner` or `tenant_admin`, P-7 **suspend and reactivate**, P-8 **remove**, P-26 **removal resolution** (including one that unblocks a P-10/P-11 department demotion) and P-34 **MFA reset** require `tenant_owner` — `403 insufficient_role` otherwise — so a privileged member cannot be stripped, frozen, unfrozen or have MFA wiped by a non-owner. P-7 with a non-owner caller re-reads the target's roles under the TM-13 tenant lock, and P-28 now takes the same lock whenever it changes `tenant_owner`/`tenant_admin`, so the check serialises with a concurrent P-28 grant (JIT I-10 and invite-accept grants do not take that lock); P-8 checks before the delegate-impact call and again under the lock. TM-8 still applies. (6) `read_only_until` is computed in UTC (`cancelled_at.UTC() + N×24h`), and I-16's lapse cutoff now uses `interval '24 hours'` rather than `interval '1 day'` (which Postgres applies in the session time zone), so both are absolute instants and agree across DST. |
| 2.57 | 2026-11-19 | **BL-OQ-2, D-3, D-4, SRE-6 — Billing open-items closure.** (1) **BL-OQ-2 (blocking):** `TenantSeatsChanged` now uses a separate EVT-14 recency watermark (`seats_last_event_at timestamptz`) instead of the shared `last_event_at`, so a seat-change event cannot advance the lifecycle watermark and cause a subsequent `TenantConverted` (or any other lifecycle event) to be skipped. Migration `000010_seats_last_event_at` adds the column. New port method `SetSeatsLastEventAt`; consumer `project()` routes by event type. Tie rule confirmed: `time ==` → skip. Regression test `TestConsumerEVT14_SeatsChangedDoesNotBlockLifecycle` added. (2) **D-3:** I-18 auth description updated — `RequireInternalCaller()` replaces the stale `CD-19 TODO: admit billing namespace` note; Billing (commercial-system) was admitted in rev 2.24. (3) **D-4:** `over_cap` removed from the I-11/P-27 seat-usage response description and JSON example; the field was retired in CD-54 (rev 2.49) and was never in the actual code (`SeatUsage` domain struct). (4) **SRE-6:** `notify_billing: "true"` label added to `IAMParkedTenantEventsStale` in `app-alerts.yml` and `prometheusrule.yaml` so Billing on-call is paged alongside IAM. |
| 2.56 | 2026-11-18 | **Operator tool for parked and waiting audit rows.** `iam-org-membership audit-admin` (`cmd/server/auditadmin.go`, dispatched before anything else in `main`; it never starts the service) wraps platform-audit's audited operator helpers: `list` (parked `failed` rows), `list-waiting` (rows waiting on `skew`/`not_admitted`), `requeue`, `discard` and `resolve` (`-waiting` for waiting rows on the last two). Writes need `-operator` (user UUID), `-reason` (1..512 bytes, no personal data: the `config.audit_delivery.*` entry is never redacted) and a selector; each writes its own audit entry in the same transaction. It connects with `SYSTEM_DATABASE_URL` (the runner's BYPASSRLS pool, `SystemPoolConfig`, PgBouncer mode, one connection) and refuses to run when it is unset or equals the app DSN, since the app role would see no rows; it builds the Enqueuer from the server's `auditrecorder.LoadConfig`. §15.8 and §20.7 name it instead of the library's Go helpers. |
| 2.55 | 2026-11-19 | **Documentation aligned with the code after the 18-Nov retest (no behaviour change; needs LLD owner review).** (1) **DEC-1:** I-5 is not gated by the delegate-impact pre-check (`ProvisioningService.DeleteMember` makes no Workflow call) — I-5 row, the Core delegation-touchpoint paragraph, §8.8 text, WFI-1, the `409 workflow_resolution_required` row, the latency, interface and dependency-matrix rows. (2) **DEC-2:** I-4 suspending the last active owner is completed and escalated like I-5 — TM-12, T-13, `iam_org_membership_tenant_ownerless_escalated_total` reason `user_suspended`. (3) **BUG-14:** `TenantSuspended.source` is required; no `billing_lapse` default — T-16, §7.1, OQ-7. (4) **I-8:** a `left` membership is not returned (§5.4 example comment, as rev 2.54 item 2). (5) **P-4:** not cached — the CACHE-10 page-1 read side was never built (endpoint table, §20). (6) **O-4:** evicts `om:tenant` and every active member's `om:memberships` after commit and emits `TenantSettingChanged` on `iam.tenant.events` (EVT-11) — §5.4 O-4 effect (LLD owner to confirm: eviction wording and DEC-3 direction). (7) **Notes:** a schema-invalid `TenantIdentityProvisioned` is rejected as `schema_violation` before `provisioning_rejected` can apply; `ackUnknown` records the event in `processed_events`; after offboarding an I-8 projection can still be served from `om:memberships` until its TTL (§15.5). |
| 2.54 | 2026-11-11 | **Code aligned with this LLD for the QA-workbook gaps (no LLD rule changed except where noted).** (1) **PgBouncer simple protocol:** `Park()` binds the envelope as text + `::jsonb` (BUG-3, EVT-18 parking failed with 22P02 and dead-lettered); P-4's batch lookups bind the user ids as `text[]` + `::uuid[]` (BUG-4: pgx cannot encode `[]uuid.UUID` without a server-described parameter type, so P-4 answered 500 on every call in PgBouncer mode). (2) **TM-1/TM-4/TM-5 (GAP-16):** P-8 removal sets `status='left'` and keeps `deleted_at` NULL; `deleted_at` is set only by the identity-deletion path (I-5, §15.2.2). Every membership read that answers "is a member" (FindByUserID, P-4, I-8, lock probes) excludes `left` (TM-9); an I-3 re-add reactivates the same row. (3) **I-3 plain add (GAP-24, PI-10 / §17):** an existing active or suspended membership → `409 member_already_exists` (checked under the tenant row lock, so a concurrent duplicate add also bounces). (4) **SEAT-5 (GAP-7, GAP-18):** not applied — seat overage was retired by CD-54 (rev 2.49) before this branch was merged, so no overage re-evaluation is added. (5) **PI-6 (GAP-17):** P-31 commits the status flip and `kc_cleanup_pending` in one transaction, then attempts the Realm-Provisioner `DeleteUser` inline (best-effort) and clears the marker on success. (6) **T-15 (GAP-23):** a Realm-Provisioner answer `applied=false` (queued) is `port.ErrRealmConfigQueued`; `realm-config-sync` keeps `realm_sync_pending` until the change is applied. (7) **DM-3 (GAP-22):** a P-10 level change updates the existing `dept_memberships` row. (8) **TD-6 (GAP-21):** I-10 skips a mapped department that is not active for the tenant and lists it in `skipped_depts` (LLD decision recorded here: skip, not fail the call). (9) **TD-4 (GAP-11):** P-3 lists active departments only. **P-30 (GAP-4, GAP-8):** items carry `initial_tenant_roles`, `invited_by`, `created_at`; `?include_terminal=true` returns terminal invitations. (10) **§17 codes:** P-2 / P-7 / P-13 / P-25 with no mutable field → `400 no_mutable_field` (GAP-1, GAP-25); a repeated identity header → `401 ambiguous_identity_headers` (GAP-25); `invalid_role` / `invalid_role_level` → 400 (OBS-2, OBS-8); P-4 `limit` outside [1, 100] → `400 invalid_limit` (GAP-3); O-4 without `record_version` → 400 (OBS-7); O-7 on an offboarded tenant → `409 tenant_offboarded` (OBS-11); I-2 with a `realm_id` already used → 409 (OBS-13); P-8 / P-10 / P-11 / I-5 `409 workflow_resolution_required` carries `delegate_user_id` (GAP-10). (11) **AUTH-5 (BUG-7):** the system principal is refused (403) on `/api/v1/tenants/*`, `/api/v1/me/*` and `/api/v1/operator/*`. (12) **TM-12/TM-13 (BUG-6):** I-5 takes the tenant row lock before counting owners, so concurrent removals of the last two owners set `ownerless_since`. (13) BUG-5: P-6 `full_name` limit counts characters, not bytes. Local `scripts/init-floci.sh` filters follow §7.3.2 (ENV-1/2/3). (14) **Follow-ups from the invariant review:** I-4 now refuses `status=left` with `400` (it carries Keycloak enable/disable only; a removal goes through I-5 / P-8, which cascade role grants — otherwise an I-3 re-add would restore them); an I-5 after a P-8 removal stamps `deleted_at` on the `left` row (§15.2.2); an I-5 for an already offboarded / deleted tenant is an idempotent no-op (TM-12); `om:tenant` is evicted when a removal or revoke moves `overage_since`. |
| 2.53 | 2026-11-05 | **Four code-vs-LLD defects fixed (QA workbook review).** (1) **P-10 demotion and P-11 removal follow WFI-8/WFI-9/§20.5.** Both run the §8.8.4 dept-scope pre-filter, which now tells the three Delegation outcomes apart: *no dept delegation found* → zero Workflow calls and the write proceeds (WFI-9); *dept delegation found* → dept-scoped `GetDelegateImpact` with its `delegation_id`; *lookup failed* (or no Delegation client) → tenant-wide `GetDelegateImpact` (§20.5 "degrade", WFI-11). Active workflows → `409 workflow_resolution_required`, no write (WFI-3). A Workflow failure on either check → `503 workflow_service_unavailable`, no DB write (fail-closed, WFI-8, §20.5). Before: P-11 proceeded on a Workflow error and ran a tenant-wide check even when no dept delegation was found; the P-10 gate let a demotion through on a Workflow error and skipped the check entirely when the Delegation lookup failed. (2) **I-5 delegate-impact gate implemented** (I-5 row, §8.8 WFI-1): `ProvisioningService.DeleteMember` now runs the same pre-check as P-8 — `409 workflow_resolution_required` / `503 workflow_service_unavailable`, no write; a member already gone skips the gate so Keycloak webhook retries stay no-ops (TM-12). (3) **PI-11 cooldown survives a revoke:** P-31 erased the invite email at once (best-effort PII erase), so the cooldown — which looks the most recent row up by email — never matched after a revoke and invite→revoke→re-invite churn was unbounded. While the cooldown is enabled, revoke now keeps the email; the `invitation-expiry` CronJob erases a revoked row's PII once it is older than `INVITE_REINVITE_COOLDOWN_MINUTES` (counted from `created_at`). (The cooldown cannot be set to 0 — §12 ignores values ≤ 0 — so the immediate-erase branch kept in code is defensive only.) Well inside the 90-day terminal-row retention (§15.8). (4) **Consumer cache eviction:** every committed `tenant-orgm-q` / `billing-orgm-q` projection now deletes `om:tenant`, `om:locale` and `om:seat_usage` after commit (§6 post-commit DEL, §8.2); before, only the offboarding wipe evicted, so P-1 / I-9 / I-14 / I-17 could serve a pre-event plan/status/seat count for up to 600 s. |
| 2.52 | 2026-11-05 | **Two real-database defects found in local testing of `main` @ 9cf761e.** (1) **P-6 invite always answered `500`:** the SECURITY-5 per-actor rate query (`CountCreatedInWindowByActor`) filtered `deleted_at IS NULL`, but `pending_invitations` has no `deleted_at` (§4, "No soft-delete column"), so Postgres rejected every invite before the Realm Provisioner call. The predicate is removed; the count still includes every status (a revoked invite consumed its slot). Unit tests mocked the repository, so the query never ran against the schema; a postgres test now covers it. (2) **Keyed outbox enqueues failed with `permission denied for sequence outbox_events_ordering_seq`:** platform-events migration 010 added the sequence that `outbox.EnqueueOrdered` draws from, but `000000` granted the outbox tables only and `000000`/`000007` stated no sequence grants were needed. Every non-owner runtime role failed I-1 signup and every keyed event path. New migration `000009_outbox_sequence_grants` (numbered `000008` until main's `000008_audit_outbox` was merged) grants `USAGE, SELECT` (no `UPDATE`/`setval`) on the sequence to `org_membership_app` and `org_membership_migrator` where they do not own it, plus default privileges for sequences created later; a grant that cannot be made fails the migration, and only an absent sequence (an out-of-order dev bootstrap) is skipped with a NOTICE (**MIG-11**). The postgres test harness no longer grants `ALL SEQUENCES` to the app role, so the migrations alone must grant what the runtime uses. |
| 2.51 | 2026-11-17 | **O-4 feature-flag changes are audited; disposed-row retention and go-live dependency recorded.** (1) **O-4 audit (decision 2026-11-17):** feature flags are tenant configuration that can materially alter application behaviour, so `OperatorService.SetFeatureFlags` now enqueues AL-5 `config.tenant_setting.changed` (`source_event_type` `TenantSettingChanged`) in the same transaction as the `feature_flags` write, aligning the code with the existing O-4 "Effect" statement and closing OP-6 gap (iv). Key `config.tenant_setting.changed:<tenant>:<record_version after update>` (shared with P-2, so the two paths never collide; the new version is re-read inside the tx), `OccurredAt` = row `updated_at`, actor the operator's IdP sub (or `iam_system` …00a1), `action` `update`. Metadata `{"feature_flags": {<key>: {"change": created\|enabled\|disabled\|modified\|removed, "old", "new"}}}` lists only the flags that changed (allow-listed scalars; no personal data). A replace that changes nothing is not audited. (2) **Disposed audit rows (§15.8):** per platform-audit PA-OQ-5/PA-D28, a parked row disposed as `resolved`/`discarded` is scrubbed and purged after `AUDIT_DISPOSED_RETENTION` (default 90 days), so the `pending_audit_entries` personal-data exception is bounded. (3) **Go-live dependency (§19):** Audit Log's owners must admit `iam-org-membership` as an AL-5 producer (`internalCallerPrincipals` + `networkPolicy.internalCallers`) in dev, test, staging and production; rollout of any environment is blocked until that admission is applied and verified (`Client.Probe` returns `ProbeAdmitted`). |
| 2.50 | 2026-11-17 | **Audit Log writes adopt `platform-audit` v0.1.0 in outbox mode (platform-audit `docs/guides/iam-adopters.md` §5.3).** (1) **Atomic, at-least-once:** the four AL-5 entry types — `config.tenant_setting.changed` (P-2), `invitation.created` (P-6), `invitation.revoked` (P-31), `invitation.expired` (`invitation-expiry` CronJob) — are written to the library-owned `pending_audit_entries` in the business transaction (an entry exists iff the change committed, PA-INV-3) and delivered by `auditoutbox.Runner`; an Audit Log outage never fails the request or the CronJob (AUDIT-CALLER-1). Replaces the fail-open fire-and-forget goroutines, whose failed writes were lost. New `port.AuditRecorder` (injected into the tx ctx by `postgres.TxRunner.WithAuditRecorder`, like `EventPublisher`) and adapter `internal/adapter/outbound/auditrecorder` (`auditoutbox.Enqueuer`; `LoadConfig()` defaults `AUDIT_SOURCE_SERVICE` to `iam-org-membership`). (2) **Entries:** P-2 key `config.tenant_setting.changed:<tenant>:<record_version after update>`, `OccurredAt` = row `updated_at`, and a no-op PATCH (`record_version` unchanged, TRG-3) is not audited; P-6 enqueues inside the `pending_invitations` insert tx after the SEAT-1 re-check (not on the orphan/seat-limit branch); P-31 now runs `SetStatus` + `SetKCCleanupPending` + audit in one tx; the CronJob enqueues one entry per invitation (`RecordBatch`, same sysPool tx via `jobs.Context.SysTxRunner`, `OccurredAt` = `expires_at`) — previously one batch entry with tenant `uuid.Nil`, which Audit Log rejected. Invitation keys `<type>:<tenant>:<invitation>`. Actor: the user's IdP sub, or `iam_system` with id `…00a1` (never empty). Ids only — no invitee email or name. (3) **`ExpireOverdue`** returns `[]domain.ExpiredInvitation` (`RETURNING id, tenant_id, expires_at`), locks candidates `FOR UPDATE SKIP LOCKED` and re-checks `status = 'pending'` in the outer `WHERE`, so a revoke/accept committing mid-sweep is never overwritten or audited as expired. (4) **Schema:** `MigrateSchema` runs `outbox.ApplySchema` → `auditoutbox.ApplySchema` (`pending_audit_entries`, versioned in `platform_audit_schema_migrations`) → domain migrations; new `000008_audit_outbox` adds ENABLE + FORCE RLS, `REVOKE ALL FROM PUBLIC`, `tenant_isolation`, grants (app `SELECT, INSERT`; `admin_readonly` `SELECT`; migrator `SELECT, INSERT, UPDATE, DELETE`) and fails if the table is missing (§4.3, §4.4, MIG-2, MIG-10). (5) **Personal data:** `pending_audit_entries` is a second, bounded exception (§15.8). (6) **Runtime:** `audit.InitMetrics` (`platform_audit_*`); startup `auditoutbox.CheckEnqueueAccess(appPool)` panics if the app role cannot INSERT; runner on the BYPASSRLS sysPool (not started, with a WARN, without `SYSTEM_DATABASE_URL`; client nil = delivery disabled when `AUDIT_LOG_BASE_URL` is empty); runner in `/healthz` liveness (`RouterConfig.Liveness`, `503` when stalled), not `/readyz`; its `Stop` (10 s) runs alongside the outbox `Stop`, so the 75 s budget is unchanged. `cmd/reconciler` builds an Enqueuer + sysPool `TxRunner`; `--job=invitation-expiry` checks `CheckEnqueueAccess(sysPool)`. (7) **Config (§12):** `AUDIT_LOG_TIMEOUT` (Go duration, `5s`) replaces `AUDIT_LOG_TIMEOUT_MS`; `AUDIT_SOURCE_SERVICE`, `AUDIT_CALLER_DOMAIN=iam`. (8) **Observability (§11.2):** removed `iam_org_membership_audit_delivery_failed_total` and `IAMAuditDeliveryFailed`; added the vendored `deploy/monitoring/platform-audit-rules.yml` and `dashboards/platform-audit.json`. |
| 2.49 | 2026-11-04 | **Post-production-review fixes and documentation alignment.** (1) **I-20 `GET /api/v1/internal/tenants/:id/departments` added** (TND-OM-P3): Tender Service department-name lookup; active-only filter via `ListActiveForTenant`; `tenderCaller` Helm section with Istio `notPaths` restriction; CD-19 access-matrix test updated. (2) **Lifecycle metrics reclassified Tier 2 → Tier 3** (2026-11-04): `iam_lifecycle_event_skipped_total` → `iam_org_membership_lifecycle_event_skipped_total`; `iam_lifecycle_event_lag_seconds` → `iam_org_membership_lifecycle_event_lag_seconds`. Registry confirmed both emitted only by this service (not domain-shared). (3) **`SetFeatureFlags` (O-4) emits `TenantSettingChanged`** atomically with the write, with the authenticated operator's `actor_id` (resolved via `requestctx`). (4) **`invalidateMember` uses `context.WithoutCancel`** so a client-timeout-cancelled ctx cannot silently skip cache eviction. (5) **`DepartmentService.ListActiveForTenant`** added to avoid N+1 catalog lookups on inactive rows in I-20's hot path. (6) **I-16 `ListSubscriptionLapses` capped at LIMIT 1000** (safety cap). (7) **`port/trace.go`** added with `SpanContext`, `ConsumerSpanFunc` abstractions keeping OTel API out of `internal/` adapters. §11.2 metric table updated. |
| 2.48 | 2026-11-04 | **TND-Q4 — I-13 actor role gate widened to include `tenant_admin` (Tender HLD v0.10 §10.3, confirmed 2026-11-04).** `MembershipService.ValidateAndEmitAssigneeOverride` previously admitted only `tender_admin` and `tenant_owner`; `tenant_admin` now admitted on the same basis as the other elevated roles. Code change: `membership_service.go` role-check loop adds `RoleTenantAdmin`. Doc changes in this LLD: §5.4 I-13 endpoint table (actor role column), §5.5 I-13 detail section step 1 (already correct since rev 2.46 — no change needed). Swagger updated (`docs/swagger/docs.go`, `swagger.yaml`, `swagger.json`). CHANGELOG entry added. *(Previously: I-13 admitted `tender_admin` + `tenant_owner` only, matching Tender HLD v0.9 — that version is withdrawn by the Tender team's priority note of 2026-11-04.)* |
| 2.47 | 2026-11-03 | **P-35 role vocabulary pinned for frontend role maps (frontend ask: user-management permission ownership).** No behaviour change. §5.4 P-35 states that `roles` is the closed tenant-level set `member` (derived, TR-7), `tenant_owner`, `tenant_admin`, `tender_admin`; department levels are only in `departments[].level`. It adds a UI-capability table for member management drawn from §10.4: view (P-4/P-5/P-9/P-12) = any active member (AUTH-1); manage (P-6/7/8/10/11/26/27/28/30/31/34) = `tenant_admin` or `tenant_owner` (AUTH-2); `tender_admin` gets neither. §10.4 stays the source of truth. The `roles` field in `SessionContextResponse` gets a Swagger `enum`; Swagger regenerated. |
| 2.46 | 2026-11-01 | **The sysPool role can read and write the tables: migration `000007_migrator_grants` (frontend integrated-deployment Issue 17).** PUB-1, I-16, the reconciler CronJobs and the metric exporters run on the BYPASSRLS sysPool as `org_membership_migrator`. The migrations granted `org_membership_app` and `admin_readonly`, never the migrator, assuming it owns the tables because it migrates. When another role runs the migrations, the migrator owns nothing; BYPASSRLS skips policies, not privileges. That happened in the local compose (migrated as `org_membership_app`), and an RDS master user would cause it too. PUB-1 then answered `500` (`permission denied for table tenants`), so identifier-first login failed, and every cross-tenant sweep failed with it. `000007` grants the migrator, per table and only where it is not the owner, `SELECT, INSERT, UPDATE, DELETE`. On `rls_violation_log` it gets `SELECT` only, and nothing on `schema_migrations` or sequences. Default privileges give later tables the same DML. A grant the running role cannot make fails the migration instead of being skipped. New invariant **MIG-10**. **Local compose:** the Postgres superuser is now `postgres`. `init-db.sql` creates `org_membership_app` (`NOSUPERUSER NOBYPASSRLS`) and the migrator, with `CREATE` on schema `public`. Before this, the app role was the superuser, so RLS was never enforced locally. Migrations and `SYSTEM_DATABASE_URL` use the migrator, and `CATALOG_ADMIN_BASE_URL` is set; without it the server does not start. Re-create the dev volume (`docker compose down -v`). |
| 2.45 | 2026-10-30 | **P-35 returns the tenant `slug` (frontend round-2 ask A).** `SessionContextResponse` gains `slug`, the caller's own tenant workspace slug (`tenants.slug`, immutable T-1), read from the same `om:tenant` row as `mfa_freshness_seconds`/`locale` — no new query. The SDK needs it to cache a trial user's workspace and move the URL to `/t/<slug>/`: trial tokens carry no slug, and PUB-1 deliberately returns none for an email. It is the caller's own tenant, so it discloses nothing beyond what P-1 already returns. Additive response field; Swagger regenerated. Tests: service, handler, e2e (P13-FLOW-008). |
| 2.44 | 2026-10-30 | **CR-4 trial ledger hardening (code review of #41).** (1) **Grants** — migration `000005` granted nothing on `trial_signup_ledger`, so with a distinct `org_membership_app` role (staging/prod) CR-4 and every BFF I-1 carrying `email_hash` failed `permission denied`. New `000006_cr4_trial_ledger_hardening`: `SELECT, INSERT, UPDATE, DELETE` to the app role, `REVOKE ALL FROM PUBLIC`, `SELECT` to `admin_readonly`; a Postgres test re-applies it alone and checks the privileges. (2) **One trial per email is enforced at I-1, not only at CR-4** — new `tenant_id` column; I-1 claims the hash for its tenant (`ClaimEmailHash`: `INSERT … ON CONFLICT (email_hash) DO UPDATE … RETURNING tenant_id`), a hash held by another tenant (or a pre-2.44 row with no `tenant_id`) fails I-1 with `409 TRIAL_ALREADY_USED` and rolls the tenant back. This closes the CR-4 → I-1 check-then-act race (two racing signups: exactly one commits). (3) **The claim runs before I-1's replay short-circuit**, so a tenant first created without the hash (RP, the `TenantIdentityProvisioned` backstop) records it when the BFF's I-1 retry arrives. (4) **`email_hash` validated** on CR-4 and I-1: lower-cased, then exactly 64 hex characters, else `400` (was: non-empty only, so an oversized hash became a CHECK-violation `500` inside I-1 and an upper-case spelling bypassed the ledger); DB `CHECK (email_hash ~ '^[0-9a-f]{64}$') NOT VALID`. (5) **Retention** — new CronJob `trial-ledger-prune` (`30 4 * * *`) deletes rows older than `TRIAL_LEDGER_RETENTION_DAYS` (default **730**), so the pseudonymous hash is not held forever; the retention period is a policy value for the DPO to confirm. 9 CronJobs. (6) **I-1 `licensed_seats` honoured** — it was bound and silently dropped (hardcoded 10); now `0`/absent = the trial allowance 10, a positive value is used (the BFF's direct-paid path), negative → `400`. (7) **Signup BFF Istio rule** admits `POST /api/v1/internal/trial-eligibility` (it was denied `403 RBAC` to its only caller); the CD-19 access-matrix test pins it. (8) CR-4 metric labels are constants (`metrics.TrialEligibilityEligible/AlreadyUsed`). |
| 2.43 | 2026-10-29 | **Frontend IAM items: P-35 session context, PUB-1 at the edge, RP-5 `tenant_slug`.** (1) **New P-35 `GET /api/v1/me/session-context`** (§5.3/§5.4): the signed-in user's own `tenant_id`, `roles`, `departments` [`{id, level}`], `plan`, `feature_flags`, `read_only`, `mfa_freshness_seconds`, `locale`, so the React SDK can render by role/plan/flag. No parameters — the caller is the gateway-injected `x-tenant-id`/`x-user-id` (API-1). New route prefix `/api/v1/me/*` (caller-self reads; §5.1): not `/tenants/:id`, because there is no path tenant to compare and a browser that knew its tenant id would not need the call. No new query: it composes the I-8 projection (`om:memberships`, the exact source of AuthZ Enrichment's `x-tenant-roles`/`x-departments`/`x-plan`/`x-feature-flags`, with `read_only` appended to `feature_flags` as the header does) and the `om:tenant` row (I-14/I-9's source for `mfa_freshness_seconds`/`locale`). `RequireActiveTenant` applies; `RequireActiveMembership` does not — no row is I-8's own `404 member_not_found`, a suspended row `403` (AUTH-1), read from the projection instead of a second uncached lookup. Needs no AuthZ Enrichment or gateway route change: `/api/v1` is already routed (PathPrefix) and AuthZ Enrichment's base policy allows a route with no `policy_action` (generic). Endpoint count **40 → 41**. (2) **PUB-1's `ext_authz` carve-out lands in the chart** (§10.2, §16 OQ-10 item 1): `ingress.publicResolve` renders an Exact, GET-only HTTPRoute for `/api/v1/public/tenants/resolve`, a route-level SecurityPolicy without `mergeType` (replaces the gateway JWT + `ext_authz` on that route only) and a BackendTrafficPolicy with the PUBRES-3 per-client-IP global limit (`sourceCIDR` `Distinct`, 20/hour default). Off by default (fail-closed: PUB-1 then still demands a JWT at the gateway). CAPTCHA escalation cannot be done in Envoy — recorded as a WAF infra item. OQ-10's disclosure review (item 2) stays open. (3) **P-6 sends `tenant_slug` to RP-5** (§5.4 P-6, §18.3): RP-5 builds the invitation email's `https://app.bcbpsolutions.com/t/<slug>/` link from it (a required RP-5 field); sourced from the tenant row the P-6 seat pre-check already reads — no extra query. (4) **Main-route gateway rate limit moved off SecurityPolicy** (§10.2): Envoy Gateway has no `rateLimit` on SecurityPolicy, so `ingress.securityPolicy.rateLimit` would have been rejected. It is now `ingress.rateLimit` (off by default, one shared 1000/s bucket), rendered as a route-level BackendTrafficPolicy (`templates/backendtrafficpolicy.yaml`, `mergeType: StrategicMerge`); the main SecurityPolicy carries CORS only. Pinned by `TestMainRoute_RateLimit_OnBackendTrafficPolicy`. |
| 2.42 | 2026-10-28 | **CD-44: one AI-facing queue, `membership-rag-q` (TL decision).** LLM Retrieval & Generation's two proposed queues on `iam.membership.events`, `iam-rag-purge-q` (`TenantMembershipsPurged`) and `iam-rag-membership-q` (`TenantStateChanged`), become one queue, **`membership-rag-q`**, with an SNS filter carrying **both** event types. The name follows the §7.3 `<topic-short>-<consumer>-q` convention. Updated: §7.3.2 fan-out table, the `api/asyncapi.yaml` topology comment, `.claude/api-caching-events.md` and the README. Nothing changes in Core: it only publishes to the topic, and the queue and its subscription are owned and created by the LLM team. LLM Ingestion's planned `TenantMembershipsPurged` queue (OI-82) is unaffected. |
| 2.41 | 2026-10-27 | **CD-50: events for a tenant with no row yet are parked and replayed, not retried until the DLQ (new EVT-18; Commercial open item A).** Direct-paid signup calls RP-2 before I-1, and RP-2 emits `TenantRealmReady` / `DirectPaidSignup` / `TenantConverted(direct_signup=true)` on the unordered `iam.tenant.events`, so they routinely reached `tenant-orgm-q` before the tenant row existed. EVT-17 retried them, but only for `SQS_MAX_RECEIVE_COUNT` (4) deliveries — about 2 minutes — before the DLQ, after which the tenant stayed `trial` in Core while Billing treated it as paid until someone replayed the DLQ by hand. (1) **Park.** When `LockForProjection` finds no row at all, the consumer takes the tenant's **provisioning lock** (`pg_advisory_xact_lock` on the tenant id), re-checks the row, and — still absent — stores the envelope in the new **`pending_tenant_events`** table (§4.2) and acknowledges it (`processed_events` recorded). If I-1 committed while it waited for the lock, it applies the event at once instead. A parked `TrialReactivated` that finds the row under the lock is redelivered, because its trial duration was looked up while the row was missing. (2) **Replay.** I-1 (`ProvisioningService.TrialSignup`, both the BFF's HTTP call and the `TenantIdentityProvisioned` backstop) takes the same lock inside its transaction and, after commit, replays the tenant's parked events in `occurred_at` order — one transaction per event: claim (DELETE) the parked row, lock the tenant row, run the same projection, EVT-14 recency guard and EVT-16 / purge relays as live delivery. The lock means an event is never parked after I-1's replay has run. A replay failure never fails I-1. (3) **Backstop.** New CronJob **`parked-events-replay`** (`*/5 * * * *`, 8 CronJobs now) replays parked events for any tenant whose row exists — a crash between I-1's commit and its replay, or a replay that failed. Events for a tenant that never gets a row stay parked. (4) **Observability.** `iam_org_membership_tenant_events_parked_total{event_type}`, `iam_org_membership_tenant_events_replayed_total{event_type,trigger}`, and the gauge `iam_org_membership_parked_tenant_events_stale` (events parked > 10 min, a sixth exporter goroutine), alerted by `IAMParkedTenantEventsStale` (> 0 for 15 min; runbook). (5) Migration **`000004_cd50_pending_tenant_events`** (additive; RLS + FORCE, `REVOKE ALL FROM PUBLIC`, app role SELECT/INSERT/DELETE). 9 tables, 8 tenant-scoped. EVT-17's retry remains only as the fallback when no parked-event store is wired (tests). No API, event or schema change; RP and the Signup BFF are unchanged. |
| 2.40 | 2026-10-26 | **CD-19: Istio on in staging + CI test of the access matrix (Commercial reply 26 Oct, item 1).** Staging rendered no Istio AuthorizationPolicy (`commercialCallers.istio.enabled: false` in `values-staging.yaml`, pending confirmation that the staging cluster runs Istio), so in staging the path limits on Billing, Entitlements, the Signup BFF and `workflow-app` came only from the app-layer allow-list, not the mesh, and the first staging access test would not have exercised the prod mesh rules. Staging now sets `istio.enabled: true` with the prod `existingCallerNamespaces` (`[iam, gateway, observability]`); prerequisite as for prod: Istio and PeerAuthentication STRICT in `iam`. Nothing in CI checked the policy contents (helm-check only renders and schema-validates), so a new test, `test/helm/access_matrix_test.go` (build tag `helm`, `make helm-access-check`, CI step after `helm-check.sh` in `validate-quality.yml`), renders the chart with the staging and prod values and pins the matrix in §10.2 by parsing the YAML. App layer unchanged and already pinned by `TestCommercialSystemAllowedRoutes_StableKeys` (I-11, I-17, I-18). §10.2 amended. (Rev 2.39 is the `PlanCatalogChanged` / T-9 fix, a separate change.) |
| 2.39 | 2026-10-26 | **`PlanCatalogChanged` respects T-9; one catalog queue (closes Commercial item 4, IAM→Commercial reply 2026-10-26).** The dedicated `catalog-orgm-plans-q` consumer merged each `PlanCatalogChanged`'s `feature_set` into every tenant's `feature_flags` (`SET feature_flags = $feature_set \|\| feature_flags`), copying plan defaults into the per-tenant override delta — so a later catalog change that *removed* a grant would never have removed it from any tenant. That write, `TenantRepository.MergeFeatureFlagsForPlan` and the consumer are deleted. **Now:** `catalog-orgm-q` is the one queue on Catalog's `iam-catalog-events` (filter `DepartmentCatalogChanged`, `PlanCatalogChanged`); `PlanCatalogChanged` (processed_events-deduped, consumer `catalog`) clears `om:plans`/`om:plans:stale` and sets **`om:plans:gen:{code}`** to the event id. I-8 reads that key in the same `MGET` as `om:memberships:{tenant}:{user}` and treats an entry stamped with another generation as a miss (**CACHE-11**, §6.2/§6.3) — one `SET` retires the cached projections of every tenant on the plan, with no tenant or member enumeration, so the effective flags follow the catalog within SNS→SQS delivery time (seconds), not the 600 s + 330 s TTLs. `feature_set` is not read; `tenants.feature_flags` is never written (T-9). **Also fixed:** the consumed `PlanCatalogChanged` schema required `plan_code`, a field Catalog never sends (it sends `code`), so every real event would have been rejected to the DLQ — the extract is now Catalog's registered schema verbatim. **Switched on:** `SQS_CATALOG_ORGM_QUEUE_URL` is required in staging and production (startup check), the local floci stack creates `iam-catalog-events` + `catalog-orgm-q` with the two-type filter, and a wire test pins it. Production queue + subscription are SRE/platform Terraform — Catalog's `deploy/messaging` example still filters `catalog-orgm-q` to `DepartmentCatalogChanged` only and must be widened. §3.3.3, §6.1–§6.5, §7.1, EVT-1, T-9, §12, §16 OQ-12, Appendix Fix 5. |
| 2.38 | 2026-10-22 | **Abandoned slug-conflict signups (Signup BFF open gap A-3).** A signup whose I-1 got `409 slug_already_taken`, abandoned without SB-4, left a Keycloak user with no tenant — the backstop dead-letters its `TenantIdentityProvisioned` (`provisioning_rejected`) — and nothing ever removed it (RP's trial jobs key on `trial_ends_at`, which only O&M's `TrialStarted` sets), so the email was locked out of signing up again. Three parts: (1) **slug pre-check** — the Signup BFF calls PUB-1 server-side before RP-1; its mesh rule now admits exact `GET /api/v1/public/tenants/resolve` besides I-1 (§5.4 PUB-1 documents the race and the offboarded-slug (T-6) gap: a pre-check, not a reservation); (2) **orphan removal** is Realm Provisioner's new `orphaned-signup-reap` job (RP LLD); (3) **alerting** — new `IAMSignupProvisioningRejected` (warning, never a page) on `iam_org_membership_consumed_event_rejected_total{event_type="TenantIdentityProvisioned", reason="provisioning_rejected"}`, with a runbook; `provisioning_rejected` DLQ messages may be discarded without further sign-off. No code change. |
| 2.37 | 2026-10-22 | **Signup BFF admitted per pod, I-1 only (Signup BFF BFF-1 / C-5; BFF open gap A-1, option B).** BFF-1 decided pod-level admission for the Signup BFF (ServiceAccount `bff-signup` in namespace `bff`, SPIFFE `ns/bff/sa/bff-signup`) and C-5 required §10.2 to be amended in step, but neither landed here: the chart admitted no `bff` traffic at all, so the BFF's I-1 call would have been denied (and §10.2 still said IAM-namespace only). New Helm `signupBffCaller` (default enabled): a NetworkPolicy rule for `bff`-namespace pods matching `podSelector` (default `app.kubernetes.io/name: bff-signup`; an empty selector fails the render, so the whole namespace can never be admitted) and an Istio AuthorizationPolicy rule for the `bff-signup` principal limited to exact `POST /api/v1/internal/tenants`. §10.2 and IAPI-1 updated. No code change. |
| 2.36 | 2026-10-22 | **Workflow services admitted to I-13 / I-15 / I-19; Istio path rules fixed (Workflow open questions I1 and I6).** The Workflow services (Definition, Execution) run in `workflow-app` — the platform namespace list (`docs/HLD/aws-dev-environment-ap-south-1.md`) and the Workflow LLDs §11.1 — but the NetworkPolicy admitted only the gateway namespace, the commercial callers and **same-namespace** pods (`podSelector: {}` with no `namespaceSelector`), whose comment wrongly listed Workflow; so Workflow's I-19 (I1), I-13 and I-15 calls were dropped. New Helm `workflowCallers` (default enabled, `workflow-app`): a NetworkPolicy rule on the API port and, when `commercialCallers.istio.enabled`, an AuthorizationPolicy rule for source namespace `workflow-app` limited to `POST */assignee-override` and `GET */exists`, `*/eligibility`. Without the mesh, the only gate on other internal routes is the `iam-system` header — the posture same-namespace callers already have. **Istio path fix:** Istio matches paths only exactly or by prefix/suffix/presence, so the CD-19 rules' mid-path `"/api/v1/internal/tenants/*/…"` never matched and denied Billing and Entitlements wherever the policy rendered (prod values enable it). Rules now use suffix matches (each unique to its internal route; `/seat-usage` also exists publicly, so Billing excludes `/api/v1/tenants/*` via `notPaths`); Istio drops the query string before matching. The policy now renders when Istio is on and either caller group is enabled, and fails the render if `existingCallerNamespaces` is empty (an ALLOW policy would otherwise deny every other caller). No code or API change. |
| 2.35 | 2026-10-21 | **Problem extension members owned by platform-gincommon (RFC 9457 adoption, phase 2).** `DomainError.Details` (`record_version`, `active_workflows`/`workflow_ids`/`allowed_actions`, `licensed_seats`/`active_users`/`pending_invitations`, `retry_after_seconds`, `received`, `code`, `key`) were sent as RFC 9457 extension members by a hand-written serialiser, `abortWithDetailedProblem`: it built the problem, marshalled it to a map, `maps.Copy`'d the details over it and wrote the bytes with `c.Data` — bypassing `gincommon.AbortWithProblem`'s logging and verified `tenantId`, deriving `traceId` from headers only, and letting a detail named like a standard member (`status`, `errorCode`) overwrite it. platform-gincommon v2.1.0 added extension members, so `toDomainProblem` now attaches the details with `WithExtensions` and every error goes through `AbortWithProblem`; the serialiser is deleted. Wire contract unchanged for clients (same top-level members; `iam-event-consumer`'s I-4 CAS loop still reads `record_version`), plus `tenantId` and the span-derived `traceId` the library adds. Library rules now apply: a colliding or invalid detail name is dropped, an internal-error 500 carries no extensions. New test P11-MW-023. |
| 2.34 | 2026-10-21 | **Workflow queue filter: `MembershipRevoked` and `TenantMembershipsPurged` added to `membership-workflow-q` (Workflow Services open question I2).** Rev 2.26 removed `MembershipRevoked` from the Workflow row as not consumed; the Workflow Services now need both. (1) **`MembershipRevoked`** — a removed user's templates and default assignees. It has two emitters: P-8 `RemoveUser` (after the §8.8 delegate-impact gate, so normally no live work remains) and I-5 Keycloak user delete (**not** gated, so live assignments are possible). `DepartmentMembershipRevoked` per department already reached Workflow; `MembershipRevoked` adds the tenant-level signal, including for a user with no department. (2) **`TenantMembershipsPurged`** — the tenant purge. A paid offboard also yields `TenantStateChanged`→`offboarded`, but the §8.10.3 `trial-cleanup` hard-delete emits **only** `TenantMembershipsPurged`, so without it Workflow never purges an expired trial. Both events and their payloads already exist; no producer change. §7.3.2 Workflow row, `api/asyncapi.yaml` (server + channel filter, channel messages, fan-out registry), `scripts/init-floci.sh` and the P12-FILTER-002 wire test updated. The production SNS subscription filter is managed outside this repo. The `iam.delegation.events` → `delegation-workflow-q` subscription and the Execution Service's schema-registry read in the same question are Delegation Service / SRE items, not Core's. |
| 2.33 | 2026-10-21 | **Signup provisioning backstop (Signup BFF BFF-2, option B as amended) + missing-tenant retry (new EVT-17).** Signup is RP-1/RP-2 (Keycloak user) then the BFF's I-1 (tenant); if I-1 failed and the stateless BFF lost track, the user existed with no tenant and nothing finished the signup. (1) **New consumed event `TenantIdentityProvisioned`** (RP-D16, RP LLD v1.32; emitted by RP-1 and RP-2 from RP's outbox in the same transaction as its `tenant_realms` write; payload `{tenant_id, owner_user_id, slug, name, plan, signup_type, realm, realm_type}`, no PII). If the tenant has no row at all, the consumer runs I-1 (`ProvisioningService.TrialSignup`) from the payload; if it exists — created by the BFF's I-1, or soft-deleted/offboarded — nothing happens. I-1 is idempotent on `tenant_id`, so the backstop and the BFF's own retries race safely; first writer decides slug/name/plan. I-1's Catalog call runs before the processed_events claim (no HTTP inside the claim tx). A payload I-1 can never accept (validation failure, slug held by another tenant) goes straight to the DLQ (`ErrProvisioningRejected`, reason `provisioning_rejected`); transient failures (Catalog outage, DB) retry. `realm`/`realm_type` are not read: I-1 creates the tenant on the shared trial realm and RP's `TenantRealmReady` sets the dedicated realm. New metric `iam_org_membership_tenant_provisioning_backstop_total{result=created|already_exists}`. (2) **EVT-17:** a lifecycle/billing event whose tenant has **no row at all** is now **retried** (not recorded, redelivered until the tenant exists or the message reaches the DLQ) instead of recorded and dropped — `iam.tenant.events` is unordered (RP confirmed: standard SNS, no ordering key), so e.g. a direct-paid `TenantRealmReady` could arrive before the tenant and was silently lost. A soft-deleted (offboarded) row still drops, as does `TenantOffboarded`. (3) **`TrialTenantProvisioned` removed.** RP retired it (nothing is deployed) and emits `TenantIdentityProvisioned`, a strict superset, from RP-1 and RP-2 instead; O&M's no-op case, consumed schema, AsyncAPI message and filter entry are removed, and an in-flight one is acked as an unknown type. `tenant-orgm-q`'s declared SNS filter gains `TenantIdentityProvisioned` — **the production subscription filter must be updated to match** (managed outside this repo). |
| 2.32 | 2026-10-21 | **API-2 enforced centrally on tenant-facing routes.** All 21 `/api/v1/tenants/:id/*` routes now sit in one `/tenants/:id` route group behind **`RequirePathTenantMatch`**, which rejects a path tenant that differs from the header tenant with `403 INSUFFICIENT_ROLE` — the status and code every public handler's own same-tenant check already returned — **before** the `RequireActiveTenant`/`RequireActiveMembership` gates, so a mismatch costs no query. It never rebinds the tenant (the header stays authoritative, API-2; contrast IAPI-6 on internal routes). No principal is exempt, matching the handlers. The handlers keep their own check as defence in depth; only the problem `detail` text of a mismatch changes (`"tenant in path does not match the caller's tenant"`). Previously the check lived only in each handler, so a new handler that forgot it would have failed closed under RLS with a confusing `404`. `TestPublicTenantRoutes_AllRequirePathTenantMatch` fails CI for a tenant-facing route outside the group; `TestPublicTenantRoutes_PathsUnchanged` pins the 21 URLs. |
| 2.31 | 2026-10-21 | **Path tenant is authoritative on `/api/v1/internal/tenants/:id/*` (new IAPI-6; API-2, IAPI-3, RLS-5 amended).** Repositories filter on the path tenant while RLS filtered on `app.tenant_id`, which `GUCBridgeMiddleware` took from `x-tenant-id`; when a caller's header and path disagreed, reads found no rows (false `404`/`active:false`/`not_member`, and a cache hit vs. miss could disagree on I-9/I-11/I-14/I-17) and writes (I-3, I-10, I-13) failed RLS `WITH CHECK`, counting as RLS violations. It failed closed — no cross-tenant data was ever returned. (1) **`BindPathTenant` middleware** on the `/internal/tenants/:id` route group (I-2, I-3, I-4, I-5, I-9, I-10, I-11, I-13, I-14, I-15, I-17, I-18, I-19): validates `:id` (400 `invalid_uuid`), rebinds `app.tenant_id` and `RequestContext.TenantID` to the path tenant with `requestctx.WithTenant`, and leaves the caller's user, roles, client IP and user agent as they were. Not applied to the whole `/internal` group: I-8's `:id` is a user — I-8 now binds its `?tenant_id=` in the handler; I-1 and I-16 have no path tenant and keep `x-tenant-id`. Per-handler binding added earlier for I-13/I-15/I-19 removed. (2) **Mismatch detection:** a differing `x-tenant-id` logs WARN `tenant_header_path_mismatch` (route, method, request_id, caller user and roles, path and header tenant, action) and counts `iam_org_membership_tenant_header_path_mismatch_total{route,method,action}`; new `info` alert `IAMOrgMembershipTenantHeaderPathMismatch`. The requested name `iam_tenant_header_path_mismatch_total` is a domain-shared Tier-2 name that needs a platform-gincommon registry entry (`NewSharedCounterVec` refuses unregistered names), so it ships as Tier 3 until that lands. (3) **Strict mode** `STRICT_TENANT_PATH_VALIDATION` (Helm `iam.strictTenantPathValidation`, default `false`): when true a mismatch is rejected with `400 TENANT_MISMATCH`, type `{base}/iam/tenant-mismatch`, before the handler runs. Rollout: leave off, watch the counter per route, fix callers, then enable dev → staging → prod. (4) **Tests:** middleware unit tests; a route-registration guard that calls every registered `/internal/tenants/:id/*` route in strict mode and fails CI for one outside the group; Postgres regression through the real router for I-3, I-8, I-9, I-10, I-11, I-13, I-14, I-15, I-17, I-18, I-19 with a mismatched header (each fails without the binding). No URL or response-shape change; public routes unchanged. |
| 2.30 | 2026-10-21 | **Workflow Services assignee-eligibility request (note of 2026-10-14) answered — new I-19, plus the I-8 cache-eviction gap it exposed.** (1) **CACHE-7/CACHE-8 eviction fixed:** only P-28, I-4 and O-7 evicted `om:memberships:{tenant}:{user}`; P-10/P-11 (dept assign/level change/remove), P-7 (suspend/reactivate), P-8 (removal), I-5 (Keycloak delete), I-10 (SAML JIT) and I-3 (accept/rejoin) left I-8 serving the previous projection for up to the 300 s ± 30 s TTL, so a demoted, removed or suspended user kept their old standing for AuthZ Enrichment. All now evict post-commit (CACHE-6). (2) **I-19 `GET /api/v1/internal/tenants/:id/members/:user_id/eligibility?department_id=&required_level=`** (new, §5.4) — the Workflow Definition Service (default assignees at template publish) and Execution Service (instance start with overrides, admin override, reassignment, delegation reroute) ask whether a user may hold a task needing `required_level` in `department_id`. Returns `{tenant_id, user_id, department_id, required_level, eligible, reason, role_level}`; `eligible` iff the tenant membership is `active`, the department is active for the tenant (`tenant_departments.is_active` — deactivation leaves `dept_memberships` rows in place and I-8 still lists them), and the held level satisfies `required_level` under this service's order **preparator < reviewer < approver** (`DeptRole.Satisfies`, the same rule as I-13), so Workflow keeps no copy of the order. `reason` ∈ `not_member`/`member_not_active`/`department_not_active`/`not_in_department`/`level_insufficient`. Never 404 (I-15 pattern); 400 on a malformed id or level; DB outage → 503, never `eligible:false`. **Uncached** — reads Postgres directly, not `om:memberships`. The path `:id` is bound as the RLS tenant (`requestctx.WithSystemTenant`), authoritative over the caller's `x-tenant-id`. `iam-system` only (not on the CD-19 commercial-system allow-list); Workflow is an existing IAM-internal caller, so no NetworkPolicy/AuthorizationPolicy change. New metric `iam_org_membership_assignee_eligibility_check_total{result}`. Workflow's proposed alternative (read I-8 and decide locally) is not recommended: I-8 is cached and does not reflect department deactivation. Endpoint count 39 → 40. |
| 2.29 | 2026-10-18 | **RFC 9457 Problem Details adoption (CD-31 resolved).** All HTTP error responses now use RFC 9457 `application/problem+json` via `platform-gincommon v2`. (1) `domainErrorToProblem` in `middleware.go` maps every domain sentinel to the platform type and adds a domain-specific UPPER_SNAKE `errorCode` via `.WithCode(strings.ToUpper(de.Code))` — e.g. `"TENANT_NOT_FOUND"` instead of `"NOT_FOUND"`, `"SEAT_LIMIT_REACHED"` instead of `"CONFLICT"`. All 50+ domain codes have stable specific errorCodes. (2) `HandleError` routes domain errors with a non-empty `Details` map through new `abortWithDetailedProblem`, which merges those fields as RFC 9457 §3.1 extension members into the `application/problem+json` body (preserving `active_workflows`, `licensed_seats`, `record_version`, `retry_after_seconds` etc. as machine-readable API contract fields). (3) `AsyncAPIHandler` uses `gincommon.AbortWithProblem(c, problem.NewInternalError(err))` — removes the last service-owned custom error JSON. (4) Swagger regenerated: `http.ErrorResponse` / `http.ValidationError` replaced by `http.ProblemResponse` (`= problem.Problem`) reflecting the RFC 9457 structure (`type`, `title`, `status`, `detail`, `errorCode`, `traceId`, `validationErrors`). (5) 58 unit tests updated to `body["errorCode"]` / UPPER_SNAKE codes / `body["detail"]`. `TestCD31_SeatLimitReached_CodeStringPinned` corrected — sentinel `.Error()` stays `"seat_limit_reached"`, wire `errorCode` is `"SEAT_LIMIT_REACHED"`. `govulncheck` → 0 vulnerabilities; all 28 direct deps at latest; all 21 packages pass. |
| 2.28 | 2026-10-15 | **Dependency maintenance — minor/patch upgrades, govulncheck clean, swagger+asyncapi verified aligned.** (1) **Dependency updates:** `github.com/aws/aws-sdk-go-v2/service/glue` v1.157.0→v1.171.0 (Glue Schema Registry SDK — minor; no API surface change for this service's startup schema-resolution use), `github.com/aws/aws-sdk-go-v2/service/sqs` v1.52.1→v1.52.4 (SQS consumer SDK — patch; includes long-polling reliability fix), `github.com/jackc/puddle/v2` v2.2.2→v2.2.3 (pgx connection-pool library — patch; idle-connection eviction fix), `github.com/alicebob/miniredis/v2` v2.39.0→v2.40.0 (test-only Valkey stub — minor). All updates are minor or patch within their current major version; no API surface changes; no migration required. `go.sum` updated; `go mod tidy` clean. (2) **govulncheck:** `govulncheck ./internal/... ./pkg/...` reports **0 vulnerabilities** (1 vulnerability in a required module does not affect any reachable call site). (3) **Swagger verified aligned:** all 39 active endpoints present in `docs/swagger/swagger.yaml`; `residency_mode` in `TenantResponse` and `TenantPatchRequest` ✓; I-17/I-18 routes ✓; `suspension_source` correctly absent (internal-only field, not in the `TenantResponse` DTO). (4) **AsyncAPI verified aligned:** all 14 produced events (`iam.membership.events` ×12, `iam.tenant.events` ×2) and 15 consumed event types documented; `TenantSettingChanged` (CD-37 residency_mode mutation signal) ✓; `PlanCatalogChanged` (catalog-orgm-q) ✓. No spec changes required. (5) **Docs aligned:** CLAUDE.md updated — LLD revision v2.21→v2.28, platform library versions corrected (v1.5.0/v2.0.0/v2.0.0→v1.6.0/v2.1.0/v2.0.1), migration list extended to include `000003_cd37_residency_mode`, tenant invariant range updated (T-1..T-16→T-1..T-17). CHANGELOG and ARCHITECTURE.md updated. No endpoint, schema, invariant, or behaviour change in this revision. |
| 2.27 | 2026-10-15 | **Commercial HLD gap closure batch (TL decisions 2026-10-15) — CD-37, CD-23, CD-2, CD-22, CD-31, CD-18.** **(CD-37 BUILD — data residency)** Added `tenants.residency_mode TEXT NOT NULL DEFAULT 'standard' CHECK IN ('standard','strict')` (new migration `000003_cd37_residency_mode`; path: new migration file, not in-place edit of 000000, to stay consistent with 000001/000002 additive pattern). New domain type `ResidencyMode` + `TenantPatch.ResidencyMode *ResidencyMode`. P-2 (`TenantPatch`) extended: tenant_owner-only, invalid value → 400 `invalid_residency_mode`, validated before any DB write. Old+new values included in the `TenantSettingChanged` audit entry (`config.tenant_setting.changed`, D-6) as `{"residency_mode":{"old":..., "new":...}}`. Cache: `om:tenant:{id}` evicted on change. Available on ALL plans — no plan/catalog gating. `MembershipProjectionRow.ResidencyMode` added so I-8 includes the field on cache miss. `MembershipProjection.ResidencyMode` added so I-8 returns it and AuthZ can inject `x-residency-mode`. I-17 plan-context response extended with `residency_mode`. New tenant invariant T-17. New error code `invalid_residency_mode` (§17). 9 new CD-37 tests (`test/unit/cd37_residency_mode_test.go`). **(CD-23 CONFIG CHECK — offboarding timeline confirmed)** `SUBSCRIPTION_GRACE_DAYS=30` confirmed in code default (`cmd/server/main.go`), `.env-example`, and now in `deploy/helm/values.yaml` (was missing; added with a CD-23 comment). Confirmed must equal RP CANCELLED_GRACE_DAYS. Timeline clarified in T-11: Core suspends at `cancelled_at + 30 days` (Core's leg); RP offboards at `suspended_at + 60 days` (RP-owned RETENTION_DAYS); 90 days total from cancellation. No timeline value changed. **(CD-2 DOCS — override split confirmed; audit-trail gaps reported)** TL decision: boolean overrides stay in Core (`tenants.feature_flags`, O-4); numeric overrides in Entitlements; NULL plan limit = unlimited per Catalog CAT-D6. No move. Audit-trail gaps reported (not implemented): no `reason`, no `actor` on DB write, no `expiry`, no audit log entry on O-4. See OP-6 for the full findings. **(CD-22 DOCS — seat overage after grace confirmed)** `TenantSeatOverageStarted`/`TenantSeatOverageResolved` events and `SEAT_OVERAGE_GRACE_DAYS=30` confirmed correct and unchanged. `membership-billing-q` (filter: TenantSeatOverage*) already documented in `api/asyncapi.yaml` as Billing's queue. SEAT-3 updated: after grace, Billing bills extra seats at renewal; Core never removes or suspends users for overage. **(CD-31 DOCS — RFC 9457 future-phase note)** No code change. RFC 9457 migration deferred. `seat_limit_reached` code string pinned by new test `TestCD31_SeatLimitReached_CodeStringPinned` (`internal/adapter/inbound/http/middleware_extra_test.go`). §17 updated with "Planned: RFC 9457 migration (future phase, CD-31)" note. **(CD-18 DOCS CHECK — queue spelling confirmed)** Grepped entire repo for `-notif-q`: no occurrences. All queue names (AsyncAPI, LLD, README, Helm, tests) already use `-notification-q` (e.g. `membership-notification-q`, `tenant-notification-q`). No change required; this revision records the confirmation. |
| 2.26 | 2026-10-14 | **LLM subsystem event-fan-out registration — §7.3.2 fan-out table completed and LLM service queues added.** (1) **LLM Ingestion Service (proposed):** confirmed as a valid subscriber to `TenantMembershipsPurged` on `iam.membership.events`; queue name TBD pending LLM team decision (their OI-82). (2) **LLM Retrieval & Generation (proposed):** two queue subscriptions — `iam-rag-purge-q` (`TenantMembershipsPurged` only, OQ-29/OQ-75 — purge artefacts/retrieval sets/reports on tenant offboarding) and `iam-rag-membership-q` (`TenantStateChanged` only, OQ-71 — freeze/thaw collections on `suspended`/`trial_expired` and restore on reactivation). These are the LLM subsystem's written confirmation from IAM that both event types are valid to subscribe to; queue creation and DLQ ownership remain with the LLM teams. No new events, endpoints, or schemas introduced — both event types already exist and are produced. (3) **§7.3.2 table backfill:** also added missing rows for Tender-ACL Service, Group-Mapping Service, Entitlements Service (`membership-entitlements-q`, CD-25), and Usage & Metering (`membership-usage-q`, CD-25) — these consumers were already registered in `api/asyncapi.yaml` and `.claude/api-caching-events.md` but absent from the LLD table. (4) **Workflow row corrected:** removed `MembershipRevoked` from the `membership-workflow-q` filter policy — it was never in the asyncapi binding and is not consumed by Workflow. `api/asyncapi.yaml`, `.claude/api-caching-events.md`, and `README.md` Cross-service dependencies updated in the same pass. |
| 2.25 | 2026-10-14 | **CD-19 alignment — config-only hardening to match the cross-repo CD-19 alignment rules (iam-org-membership, iam-realm-provisioner, iam-catalog-admin must be identical).** (1) **Canonical UUID test:** new `pkg/requestctx/principals_test.go` — `TestCommercialSystemUUID_LiteralValue` asserts `CommercialSystemSentinelUUID == "00000000-0000-0000-0000-0000000000c1"` and `CommercialSystemUUID == uuid.MustParse(...)` with that literal; this pins the cross-repo contract so a rename can never silently diverge. Companion `TestIamSystemSentinelUUID_LiteralValue` pins `IamSystemSentinelUUID == "00000000-0000-0000-0000-0000000000a1"` and records that the runtime mapping (`parseBridgedIdentity` maps "iam-system" → `uuid.Nil`) deliberately differs from the documented sentinel value. (2) **Helm default corrected:** `deploy/helm/values.yaml` `commercialCallers.enabled` changed from `true` → `false` (CD-19 alignment rule 2 — base chart must not admit commercial callers by default). New key `commercialCallers.istio.existingCallerNamespaces: []` added under the `istio:` block (also rule 2). (3) **Per-env values files created:** `deploy/helm/values-{dev,staging,prod}.yaml` each set `commercialCallers.enabled: true` and populate `istio.existingCallerNamespaces: [iam, envoy-gateway-system, monitoring]`; prod additionally sets `istio.enabled: true`. (4) **Istio ALLOW safety (rule 3):** `deploy/helm/templates/authorizationpolicy.yaml` prepends a new rule for `commercialCallers.istio.existingCallerNamespaces` before the two commercial-caller rules. An Istio ALLOW policy denies any request matching no rule; without this rule the gateway, AuthZ Enrichment, Group Mapping, Audit Log, Tender ACL, Delegation, and all IAM-internal callers would be silently denied the moment the policy activates. Existing callers are namespace-scoped (mirrors the NetworkPolicy's `namespaceSelector` logic); commercial callers retain SPIFFE-principal + path-level restriction. No existing caller loses access. (5) **Audit/log actor confirmed (rule 4):** `parseBridgedIdentity` maps `x-user-id: commercial-system` → `requestctx.CommercialSystemUUID` (`00000000-0000-0000-0000-0000000000c1`); this UUID flows into `rc.UserID` and therefore into every AL-5 audit-log write and span attribute for commercial-system calls — never `uuid.Nil`. No code change required; this revision confirms and documents the existing behaviour. No Go code changes; no schema changes; no endpoint changes. |
| 2.24 | 2026-10-14 | **CD-19 + CD-20 review fix — Commercial domain caller admission and catalog-miss behaviour.** (1) **CD-19 principal**: new exported constant `CommercialSystemPrincipal = "commercial-system"` (sentinel UUID `00000000-0000-0000-0000-0000000000c1`) in `pkg/requestctx/principals.go`. `parseBridgedIdentity` in `middleware.go` maps `x-user-id: commercial-system` → sentinel UUID (same pattern as iam-system → uuid.Nil). New `RequestContext.IsCommercialSystem()` method. (2) **CD-19 route allow-list**: new `RequireInternalCaller()` middleware replaces `RequireSystemRole()` on the internal group. iam-system: all internal routes unchanged. commercial-system: ONLY `GET /api/v1/internal/tenants/:id/seat-usage` (I-11), `GET /api/v1/internal/tenants/:id/plan-context` (I-17), `GET /api/v1/internal/tenants/:id/plan-change-check` (I-18) — explicit per-route map `commercialSystemAllowedRoutes`; any other route → 403. (3) **CD-19 reserved-principal guard**: new `domain.IsReservedSystemPrincipal(uuid.UUID) bool` in `internal/core/domain/principals.go` returns true for both uuid.Nil (iam-system) and the commercial-system sentinel. The three `isServiceAccountOrDegrade` methods in InvitationService, MembershipService, and DeptMembershipService call this as a hard pre-check before Token Service, ensuring AUTH-9's fail-open path cannot accidentally enroll commercial-system as a member. (4) **CD-19 Helm**: `commercialCallers` block added to `values.yaml` with per-service namespace/SA/label selectors and `istio.enabled` flag (default false). `networkpolicy.yaml` adds two ingress rules (billing→API port, commercial→API port) gated on `commercialCallers.enabled`. New `authorizationpolicy.yaml` template (Istio AuthorizationPolicy, gated on `commercialCallers.istio.enabled`) enforces SPIFFE principal + path constraints matching the Go allow-list. (5) **CD-20 review fix**: `TenantService.PlanChangeCheck` catalog lookup now only short-circuits (skips RP) when catalog POSITIVELY confirms `sso_enabled=true`. On miss, error, or nil reader, the service falls through to call RP (fail-closed: idp_count>0 → blocked, 0 → allowed, RP error → 503). (6) **CD-20 startup validation**: `REALM_PROVISIONER_BASE_URL` `stagingWarn` changed false → startup panics in staging if unset (was warn-only; empty URL makes `GetIDPCount` return 0, silently allowing any downgrade). (7) **Tests**: middleware_cd19_test.go (parseBridgedIdentity, RequireInternalCaller allow-list); domain principals_test.go; service reserved_principal_guard_test.go; 6 new CD-20 catalog-miss tests in tenant_plan_change_check_test.go; CD-19 TODO comments removed from I-11/I-17/I-18 handlers. Swagger regenerated. |
| 2.23 | 2026-10-14 | **CD-17 completed — Commercial domain event source names hardened in code and tests.** Code audit confirmed that the `billing-orgm-q` consumer does not validate or branch on the envelope `source` field (it routes exclusively on `env.Type`); no production code was changed. Changes: (1) **Exported constants** added in `internal/adapter/inbound/consumer/known_sources.go`: `SourceCommercialBilling = "commercial-billing"`, `SourceCommercialEntitlements = "commercial-entitlements"`, `SourceCommercialUsageMetering = "commercial-usage-metering"` — single source of truth for any future validation or routing code. (2) **8 new tests** in `consumer_cd17_test.go`: all 5 billing-orgm-q event types with `Source="commercial-billing"` verified accepted and correctly projected; `TestCD17_TenantSuspended_PayloadSource_Unaffected_By_EnvelopeSource` confirms the `TenantSuspended` DATA-payload `source` field (`billing_lapse`/`operator`) remains independent of the envelope `Source` field after CD-17; `TestCD17_RetiredBillingSource_StillAccepted` documents that retired names like `"iam-billing"` also pass through (no rejection logic exists — deferred until a live producer using old names is identified); `TestCD17_SourceConstants_StableValues` is a wire-contract guard on the string values. (3) **AsyncAPI** `api/asyncapi.yaml` operation `receiveMembershipBilling` description: `consumer="billing"` → `consumer="commercial-billing"`. All six `billing-orgm-q` SNS-attribute descriptions had already been updated to `"commercial-billing"` in rev 2.21. No queue names, topic names, or Kubernetes namespaces were changed. |
| 2.22 | 2026-10-14 | **CD-20 completed — I-18 plan-change-check hardened to production-ready.** (1) **RP URL corrected:** `HTTPClient.GetIDPCount` was calling `/api/v1/internal/tenants/:id/realm-info`; the real RP-11 route has always been `/api/v1/internal/tenants/:id/realm`. Fixed. A new adapter test (`http_client_idpcount_test.go`) asserts the exact path so this can never silently regress. (2) **Fail-closed:** any RP transport error, non-2xx (including 404 for a tenant Core knows exists), or unparseable body now returns a non-nil error instead of `(0, nil)`. The service maps this to `503 realm_provisioner_unavailable` — a downgrade is refused, not silently allowed, when the IdP count cannot be determined. (3) **Blocker code:** renamed from `sso_configured` → **`sso_idp_configured`** (exported constant `service.BlockerCodeSSOIdpConfigured`). The response field renamed from `message` → **`detail`** (JSON `"detail"`). Detail format: `"tenant has N active IdP(s); target plan <code> has no SSO"`. (4) **Tenant existence check:** `PlanChangeCheck` now calls `TenantService.Get` before any catalog or RP call, ensuring an unknown `tenant_id` returns `404 tenant_not_found` cleanly. (5) **Validation:** both missing and unknown `target_plan` now return `400 invalid_target_plan` (new `domain.ErrInvalidTargetPlan`, added to domainErrorStatus 400 case). The old `422 invalid_plan` is no longer raised by I-18. (6) **2-second context timeout** added to `GetIDPCount` — Billing's call is synchronous; a slow RP must not stall the UI. (7) **Metric:** new Tier-3 counter `iam_org_membership_plan_change_check_total{result}` where result ∈ `allowed`, `blocked`, `error`. Pre-seeded in `prewarm()`. Helper: `metrics.IncPlanChangeCheck(result)`. (8) **Swagger:** handler annotations updated — `@Description` reflects fail-closed rule; error codes: 400 `invalid_target_plan`, 404 `tenant_not_found`, 503 `realm_provisioner_unavailable`; `make swag` regenerated. (9) **Auth TODO:** `// TODO CD-19` comment in the handler notes that Billing's namespace must be admitted via NetworkPolicy + mesh AuthorizationPolicy before the endpoint is reachable from the `billing` namespace — no auth model change in this revision. (10) **Tests:** 13 table-driven service unit tests (`tenant_plan_change_check_test.go`) covering all branches; 7 adapter tests (`http_client_idpcount_test.go`) including exact-path assertion. |
| 2.21 | 2026-10-14 | **Commercial domain integration — two new internal endpoints, AsyncAPI source-name correction, two new outbound queue registrations.** (1) **I-17 `GET /api/v1/internal/tenants/:id/plan-context`** — new internal endpoint that returns `{tenant_id, plan, status, licensed_seats, feature_flags, record_version}` from the `om:tenant` cache. Closes **CD-13** (BLOCKING): Entitlements Service had no tenant-scoped internal read to re-derive its effective-entitlement set after a billing or tenant event; I-8 is per-user, P-1 is tenant-facing. Handler: `InternalHandler.GetPlanContext`; service: `TenantService.Get` (cache-through, existing method); no new cache key. (2) **I-18 `GET /api/v1/internal/tenants/:id/plan-change-check?target_plan=`** — new internal endpoint that returns `{allowed, blockers[]}`, where `blockers` is an array of `{code, message}` objects. Closes **CD-20** (BLOCKING): Billing needed a server-side SSO-downgrade guard before committing a plan change. Current blocker: `sso_configured` (tenant has at least one IdP configured and the target plan drops SSO). Handler: `InternalHandler.PlanChangeCheck`; service: `TenantService.PlanChangeCheck` (new method). New port interface **`port.RealmIDPReader`** with one method `GetIDPCount(ctx, tenantID) (int, error)`; implemented in the existing RP HTTP client (`realmprovisioner.HTTPClient.GetIDPCount`) calling RP-11 `GET /api/v1/internal/tenants/:id/realm-info` — **fail-open**: 404 and all non-2xx return `(0, nil)` so the endpoint never blocks a downgrade solely due to an RP unavailability while RP-11 is still being built. Plan catalog is read via the existing `port.PlanCatalogReader` (`CatalogService`); both are wired via new `TenantService.WithPlanCatalog` and `TenantService.WithIDPReader` optional setters (same pattern as `WithAuditLog`). (3) **AsyncAPI CD-17**: corrected all six occurrences of `"iam-billing"` → `"commercial-billing"` in the `billing-orgm-q` inbound message `Source` SNS-attribute descriptions, aligning with the Commercial domain's naming convention. (4) **AsyncAPI CD-25**: documented two new outbound fan-out queue subscriptions — `membership-entitlements-q` (Entitlements Service) and `membership-usage-q` (Usage & Metering) — both subscribing to `TenantMembershipsPurged` only; added server entries (`sqsMembershipEntitlements`, `sqsMembershipUsage`) and channel definitions (`membershipEntitlementsQueue`, `membershipUsageQueue`) following the existing channel pattern. (5) **Swagger regenerated** (`make swag`) — I-17 and I-18 now appear in `docs/swagger/{docs.go,swagger.json,swagger.yaml}`. Endpoint count: **37 → 39**. |
| 2.20 | 2026-10-13 | **Production-readiness hardening (3 iterations) — toolchain bump, validation fixes, P-4 query optimisation, observability improvements, docs alignment.** (1) **Go 1.26.9:** `go.mod` directive bumped from 1.26.6 to 1.26.9, resolving three stdlib `net/http` CVEs (`GO-2026-6617`, `GO-2026-6519`, `GO-2026-6612` — HTTP/2 HPACK race, request smuggling, double flow-control refund). `govulncheck ./internal/... ./pkg/...` reports 0 vulnerabilities. `golang:1.26.9-alpine` builder image in Dockerfile. (2) **Library versions:** `platform-gincommon` v1.5.0→v1.6.0 (adds `OtelTraceExportDisabled`, `TraceIDFromContext`, Tier-2 iam_* metric registration alignment); `platform-events/v2` v2.0.0→v2.1.0 (adds `WithRetryBackoff` SQS consumer option); `platform-pgcommon/v2` v2.0.0→v2.0.1 (RLS GUC binding and pool error-handling patch fixes). All `go.mod`/`go.sum` updated; `golang.org/x/net` v0.59.0→v0.61.0 resolving upstream CVE. (3) **P-2 `PATCH /tenants/:id` validation alignment:** `tenant_service.go` now enforces (a) `len(*patch.Name) ≤ 255` (same cap as provisioning, GAP-I1-4; the DB has `CHECK(name <> '')` but no upper-bound constraint so the service is the only guard), and (b) `default_locale` must match `patchLocaleRe = ^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$` (same structural BCP-47 check as `provisioning_service.go isValidLocale`; previously only empty string was rejected). Both return `400 invalid_request`. (4) **P-4 `GET /tenants/:id/members` N+1 fix:** `MembershipService.List` previously issued 1+N×2 queries for a page of N members (one `ListByUser` per member for tenant roles, one more for dept memberships). Now issues three queries: one `MembershipRepository.List` + one `TenantRoleRepository.ListByUsers(ctx, tenantID, []uuid.UUID)` (WHERE user_id = ANY($2)) + one `DeptMembershipRepository.ListByUsers(ctx, tenantID, []uuid.UUID)`. At limit=50 this reduces 101 queries to 3. Both `ListByUsers` methods added to `TenantRoleRepository` and `DeptMembershipRepository` port interfaces and their postgres implementations (§4.2). (5) **Audit delivery observability:** fire-and-forget AL-5 goroutines in `TenantService.auditSettingChange` and `InvitationService.auditInviteEvent` previously silently discarded errors (`_ = err`). Now increment new Tier-3 counter `iam_org_membership_audit_delivery_failed_total{entry_type}` (§11.2) on any error; `entry_type` ∈ `config.tenant_setting.changed`, `invitation.created`, `invitation.revoked`, `invitation.expired`. New alert `IAMAuditDeliveryFailed` (severity: ticket, 10-minute window) fires on a sustained nonzero rate (§12 / `deploy/monitoring/app-alerts.yml`). Runbook added (`docs/observability/runbooks.md`). (6) **`AUDIT_LOG_BASE_URL` now in Helm and startup validation:** `deploy/helm/values.yaml` now declares `AUDIT_LOG_BASE_URL: ""` and `AUDIT_LOG_TIMEOUT_MS: "3000"`. `validateRequiredEnv` in `cmd/server/main.go` adds `AUDIT_LOG_BASE_URL` with `devOK: true` / `stagingWarn: true` (CONFIG-2 Option C — warns to stderr in staging, fatal in prod if not set; complements the existing warn in `auditlog.New` at startup). (7) **Logging observability:** `port.SlogStyleLogger` no longer imports `go.opentelemetry.io/otel/trace` directly (port-layer vendor-import violation). Trace ID extraction is now injected via `port.SetTraceExtractor(fn func(context.Context) string)`, called once per binary in `cmd/server/main.go` and `cmd/reconciler/main.go` after `gincommon.InitTracingWithConfig`. (8) **CI additions:** three new enforcement scripts in `.github/scripts/` and wired into `validate-quality.yml`: `check-database-access.sh` (no `database/sql`, no bare `pgxpool.New`, no bare `pgcommon.Config{DSN}` outside `postgres/db.go`, all `RunInTx*` wrapped by `wrapConnErr`); `check-events-platform.sh` (outbox writes only in `eventbus/publisher.go`, `inbox.NewStore` and `store.Process` only in `postgres/idempotency_repository.go`, `events.InitMetrics` in both cmd binaries); `check-database-access.sh` run alongside the existing `check-outbox-access.sh` and `check-forbidden-events-bypass.sh`. (9) **Metric inventory:** `iam_org_membership_catalog_cache_invalidated_total` added to `docs/observability/metric-registry.md` (was in code since Gap-12 but absent from the generated inventory); `iam_org_membership_audit_delivery_failed_total` added. Tier 3 count: 19→21 (catalog_cache_invalidated was gap 20; audit_delivery_failed is 21). `make metrics-inventory` regenerated. (10) **Stale comments removed:** "Phase 0 wires infrastructure only" removed from `cmd/server/main.go`; "Phase 2 stub always returns nil" from `tenant_handler.go`; "Phase 3 optimises via joined query" from `membership_service.go`; "Phase 2 fail-open stubs; Phase 4 wires real HTTP" from `cmd/server/main.go`; `RegisterValidators` comment rewritten to document the actual design (service-layer validation is the single source of truth). (11) **Swagger/AsyncAPI verified aligned:** all 37 active endpoints match `docs/swagger/swagger.yaml`; all 14 produced events and all consumed event types match `api/asyncapi.yaml`. No spec changes required. |
| 2.19 | 2026-10-12 | **Documentation clarification — `TenantMembershipsPurged` dual-producer paths made explicit in revision history; no behaviour change.** The event body (§7.3, §15.3, §15.5, §16 OQ-1 resolution) already documented both emission paths since the ADR-0008 incorporation pass: (1) paid offboarding — `membership_event_consumer.go` when a consumed `TenantOffboarded` genuinely transitions `tenants.status` to `offboarded`, atomically with `WipeTenantChildren`; (2) trial hard-delete — `trial-cleanup` CronJob (`cmd/reconciler/jobs/trial_cleanup.go`), once per `trial_expired` tenant past `TRIAL_GRACE_DAYS` (default 15 d), atomically with `HardDeleteTenant` via `TxRunner.RunInTx`. This revision entry creates a citable stable revision confirming that both paths are shipped in the initial release and are covered by `api/asyncapi.yaml` and the produced schema `tenant_memberships_purged.json`. No schema, code, invariant, or endpoint change. |
| 2.18 | 2026-10-03 | **Documentation alignment with current structure — current-state sections re-verified against the code; no behaviour change.** (1) **§3 layout:** three binaries (`cmd/migrate` added), `cmd/server/{wiring,identity,consumer_heartbeat}.go`, `internal/adapter/inbound/sqspipeline/`, `consumer/{catalog_consumer,dedup}.go`, `public_handler.go`, the newer services/repositories, three migrations, 28 schemas (14 produced + 14 consumed, snake_case file names), `docs/observability/`, five exporter goroutines; go-arch-lint `inbound_pipeline`/`observability` components; §3.3 gincommon/pgcommon/platform-events v2 usage as actually wired (`ObservabilityMiddlewares`/`ProtectedMiddlewares`, `NewSpanTracer`, `pgmetrics.InitWithIdentity`; no `RunInSavepoint`/`SetLogTenantID`). (2) **Migrations:** `MigrateSchema` applies the outbox schema *before* the domain migrations — MIG-2 and §4.4/§19.3 corrected; `processed_events.event_id` is `uuid`; pruning via `inbox.Store.Prune` and `outbox.Runner.PrunePublished` (§13.1, §15.7, §20.1 no longer say raw SQL). (3) **§7:** third inbound queue `catalog-orgm-q`; dedup through `pkg/inbox`; the consumer span (not this service) sits where step 3 claimed `platform_messages_*` counters; sentinels are `iam-org-membership/event-consumer` and `iam-org-membership/<job>-cron` (`TenantSeatOverage*` is CronJob-originated); EVT-11 count fourteen. (4) **§9.2:** outbox ordering (`EnqueueOrdered` + `pg_advisory_xact_lock`, not end-to-end ordered, dead-letter replay). (5) **§11:** metric table rebuilt from `business.go`/registry (all tiers carry `domain`/`service`/`environment`; `platform_dependency_request_seconds{dependency,operation,outcome}`; library-emitted metrics listed; queue-depth sampling is on); implemented alert inventory incl. the six `metric_status: proposed` rules; `outcome=` alert selectors → `reason=`; log events and span names that do not exist in code removed. (6) **§12:** every variable in `.env-example`/Helm plus code-only ones (`SQS_*_CONCURRENCY`, `RECONCILER_*`, `TRIAL_GRACE_DAYS`, `OUTBOX_RETENTION_DAYS`, `MIGRATE_TIMEOUT`, `TOKEN_SERVICE_*`, `INVITE_MAX_PER_ACTOR_PER_HOUR`, ports) with code defaults; `DELEGATION_TIMEOUT_MS` 1000, invite cooldown/ceiling code defaults 60/200 vs shipped 15/60, `MAX_LIFECYCLE_EVENT_SKEW_SECONDS` parsed as a duration; `OTEL_*_EXPORTER` row removed. (7) **§13:** migrate Job details, parallel pool drain, resources 256Mi/512Mi, HPA 2–8. (8) **§14:** test suites/tags, new §14.6 coverage (97.4%, gate 95%). (9) **§17:** `415 unsupported_media_type`, `500 internal_error`, per-actor `invite_rate_limited`; `invalid_slug`/`batch_limit_exceeded` marked not raised. (10) §10.3 slug rule, §20.2/§20.5/§18.10 (RLS alerts, Group Mapping fail-open, Token Service row), schema-gov installed from source in CI. |
| 2.17 | 2026-10-03 | **platform-gincommon v1.5.0 + second incorporation audit.** (1) **gincommon v1.5.0:** the four Tier-2 `iam_*` metrics are registry entries, built with `NewShared*Vec`; every Tier-3 collector is built with `NewCounterVec`/`NewGauge`/`NewHistogramVec` (prefix, suffix and label validation, identity injected); `metrics.Register` is a no-op until gincommon is initialised; tests use the production service name. `iam_org_membership_unknown_event_acknowledged_total` drops its constant `topic` label; dependency `endpoint` values are snake_case. Five counters that were never incremented are wired (seat-limit, invite-throttle, delegate-removal-blocked by scope, delegate-reassignment, seat-overage-started); ownerless/seat-overage counters move after commit. (2) **Migrations:** `cmd/migrate` hook Job; replicas `RUN_MIGRATIONS=false`; `ErrMigrationDirty`/`ErrVersionNotInSource` explained. (3) **pgcommon:** `PG_LOCK_TIMEOUT` 2s; reconciler `RECONCILER_STATEMENT_TIMEOUT` 120s; `processed_events.event_id` is `uuid`; parallel pool drain. (4) **No HTTP inside a transaction:** the WFI-9/12 demotion gate (Delegation + Workflow calls) runs before the write. (5) **Ordering:** `enqueue` takes `pg_advisory_xact_lock` on the ordering key before `EnqueueOrdered`, so the lock-before-enqueue rule holds on every path; delivery is not ordered end to end (standard topics). (6) **platform-events:** `events.GlueDecodeCodec` replaces the local `GlueDecoder`; queue-depth sampling on (`SQS_QUEUE_DEPTH_INTERVAL` 60s); inbound pipeline moved to `internal/adapter/inbound/sqspipeline` with floci tests for the permanent-reject shortcut and the forward at receive 4. (7) **Alerts:** outbox ordering-blocked and backlog, DLQ backlog, DB pool saturation, acquire errors, retries exhausted. (8) **HTTP:** `NormalizeAuthErrors` adds `invalid_request_context` to gincommon's 400 and restores the writer on panic; leaked 57014/55P03/40P01/40001 map to their codes; `db_unavailable` keeps the PgError in its cause. (9) CI: `check-metric-naming.sh` requires gincommon constructors; bypass and outbox-access checks cover SDK subpackages, batch methods and `outbox_dead_letters`. |
| 2.16 | 2026-10-03 | **Library-incorporation audit fixes.** (1) **Event loss fixed:** `RoutingPublisher.PublishBatch` returned on the membership lane's error before publishing the tenant lane; the outbox runner then marked the unattempted records published. Both lanes are now always attempted and their failures merged into one `*events.BatchError`. (2) **Dedup on `pkg/inbox`:** `port.Inbox` over `inbox.Store.Process` (claim and projection in one tx, IDEMP-2); the library counts `platform_duplicate_messages_total`. (3) **Prune:** `outbox-prune` loops `PrunePublished` until a short batch; `processed-events-prune` uses `inbox.Store.Prune`. (4) **Outbox schema:** removed the v1-era TEXT payload override and hex-decode trigger. (5) **pgcommon:** `PG_STATEMENT_TIMEOUT` via `Config.StatementTimeout` (the DSN option could corrupt a DATABASE_URL without `?`, be rejected by PgBouncer, and cut migrations); system pool `PoolName = system`; `IsOperatorIntervention`/`IsSystemError`/`IsPoolClosed`/`IsQueryCanceled`/`IsLockNotAvailable` replace SQLSTATE string matching; 57014/55P03 → `request_timeout`. (6) **Metrics:** `dependency_call_failures_total{outcome}` → `{reason}` with registry-valid values; `metricslint` in CI; `/metrics` via `gincommon.MetricsHandler`. (7) **HTTP:** on a request deadline `HandleError` leaves the 503 to gincommon (counted); client disconnect → 499; `NormalizeAuthErrors` buffers only 401s and adds `ambiguous_identity_headers`; docs 401 uses the standard envelope; `x-request-id` forwarded on outbound calls. (8) **Shutdown** fits the 75s grace period (parallel consumer + HTTP drain, fresh pool budget, `SQS_DRAIN_TIMEOUT`/`SQS_HANDLER_TIMEOUT`). (9) **Reconciler:** shared service identity and envelope `Source`, metrics pushed to a Pushgateway, CronJob envelope sentinels, and the seat-overage job no longer drops an `Enqueue` error. (10) Events with a subject use `outbox.EnqueueOrdered`. (11) Tracing: `gincommon.NewSpanTracer`; consumer span fixed. |
| 2.15 | 2026-10-02 | **Library-alignment fixes (platform-events v2 / pgcommon v2 / gincommon v1.4.0).** (1) **DLQ:** dropped this service's raw-SQS DLQ adapter for platform-events' own `DLQPublisher`; every consumer runs `WithDLQForwarding`, so undecodable bodies are forwarded instead of dropped and `SQS_MAX_RECEIVE_COUNT` defaults to 4 (below the RedrivePolicy's 5). Permanent rejects forward the original message and stay on the queue if the send fails. A missing RedrivePolicy is fatal at startup. (2) **Metrics:** `platform_dlq_messages_total` is counted only by the library (it was double-counted); the reject reason moved to Tier-3 `iam_org_membership_consumed_event_rejected_total`, and alerts were migrated. New `IAMMalformedInboundMessage` warning. (3) **Errors:** a deadline during a DB retry wait is 503 `request_timeout`, not 409; exhausted deadlock/serialization retries are 409 `conflict`/`concurrent_update`. (4) **HTTP:** the request timeout moved inside gincommon's observability chain (`Config.RequestTimeout`), so logs and metrics record the 503 the client sees; `NormalizeAuthErrors` no longer marks unwritten responses as written. `iam_auth_session_revoke_failed_total{reason}` uses status classes instead of raw status codes. (5) **Config:** one resolved environment passed to metrics, tracing (`InitTracingWithConfig`) and logging; `MIGRATION_DATABASE_URL` required whenever `PG_BOUNCER_MODE=true`; `sysPool` min conns 0 in bouncer mode. |
| 2.14 | 2026-09-28 | **PUB-1 implemented; email-resolution scope decided (§16 OQ-11, option A) and the §5.4 spec corrected against the real schema.** `GET /api/v1/public/tenants/resolve` ships as specified in rev 2.13 (`PublicHandler` → `TenantResolutionService` → `TenantRepository.ResolveByIdentifier`). It is registered by `registerPublicRoutes` directly on the gin engine, outside the protected `/api/v1` group, and runs on the BYPASSRLS `sysPool` (the same pool as I-16). **Scope (OQ-11):** `identifier` resolves a company slug (any live tenant) or the email of a still-pending, unexpired invitation. An already-active member's email is not resolvable, because this service stores no email for active members (`tenant_memberships` keys on the Keycloak `sub`). Such users still get the generic "workspace not found" path (IAM HLD §8.2.7) unless they arrive with a slug. Option B (an iam-user-profile email → `user_id` lookup) was not taken: it would add a cross-service dependency on a path with none, and put a second service's latency inside PUBRES-2's constant-time guarantee. **Corrections to §5.4 as written in rev 2.13:** the realm columns are `tenants.realm_id`/`tenants.realm_type` (enum `shared`/`dedicated`), not `keycloak_realm`/`keycloak_realm_strategy`. The slug index is `uq_tenants_slug`, not `idx_tenants_slug`. The email half needed a new index, `idx_pi_email_pending` (migration `000002`, additive, MIG-1), because `uq_pi_pending` is `(tenant_id, email)`. Matching rules: a slug match wins over an email match; among several pending invitations for one address the most recent wins; the email match is case-insensitive (`citext`); soft-deleted tenants and expired-but-unswept invitations never match. **Tests:** handler/router, unit, Postgres (including a guard that the RLS app pool silently returns no rows), integration and e2e. PUBRES-2's timing/shape contract test is `TestContract_PUB1_AntiEnumeration_ShapeAndTiming`. It compares match and no-match medians within max(250µs, 25%) and p95s within max(5ms, 100%), and it demonstrably fails when the match path makes one extra query. |
| 2.13 | 2026-09-28 | **New public, unauthenticated endpoint PUB-1 added — pre-login tenant/realm resolution (IAM HLD §8.2.7, v1.49).** Closes a gap the HLD's own login flows (§8.2.3 local, §8.2.4 federated) never addressed: how an anonymous browser with no tenant/realm context learns which Keycloak realm to redirect to. New `GET /api/v1/public/tenants/resolve?identifier=` — a **fourth route prefix** (`/api/v1/public/*`, §5.1) alongside the three pre-existing ones, since no existing prefix fits a route with no identity context at all (no JWT, no gateway-injected headers). Bypasses `ext_authz`/AuthZ Enrichment the same way Keycloak's own `/auth`/`/token` do (§10.2). New invariants **PUBRES-1 through PUBRES-4** (§5.3) cover input trust, the constant-shape/constant-time anti-enumeration guarantee, gateway-enforced rate-limiting/CAPTCHA, and the deliberate trial-vs-dedicated response asymmetry. New endpoint spec (§5.4), new flow (§8.11), deliberately **uncached** (§6.1), new network-isolation carve-out noted as an open gap (§10.2, §16 OQ-10), new authorization-table row (§10.4), new metric `iam_org_membership_public_tenant_resolve_total` (§11.2), new error code `invalid_identifier` (§17). Endpoint-count reconciliation (§5) updated: **36 → 37**. |
| 2.12 | 2026-09-23 | **Event pipeline hardening — consumer Glue decode, consumed-schema validation, immediate DLQ routing, Glue version resolution by definition.** (1) **Consumer Glue decode:** every inbound queue now carries `eventbus.GlueDecoder` via `events.WithConsumerCodec` (`cmd/server/wiring.go`'s `buildSQSConsumer`) — a decode-only codec that strips the 18-byte header with no Glue client or registry. Previously an upstream envelope with a non-empty `dataschema` failed decode on every delivery and ended in the DLQ. (2) **Immediate DLQ routing** (`cmd/server/dlq.go`): permanent rejects — EVT-15 `ErrPoisonPill` (`future_time_clamp`) and consumed-schema violations (`schema_violation`) — are `SendMessage`'d to the queue's DLQ (dataschema cleared; `EventType`/`DLQReason` attributes) and the source message acked, instead of burning `maxReceiveCount` deliveries (during which EVT-15's clamp could pass once wall-clock caught up). DLQ URL resolved at startup from the queue's own `RedrivePolicy`; unresolvable DLQ or failed send falls back to normal SQS redrive. (3) **Consumed-schema validation (EVT-17, §7.1):** `cmd/server/inbound_schema.go`'s `validateConsumed` checks every decoded payload against the embedded consumed schema (`ValidatingCodec.Validate`, new `ErrNoSchema` sentinel) before `Handle`; unknown types pass through to `ackUnknown`; violations count as `platform_dlq_messages_total{reason="schema_violation"}` and page via the new `IAMConsumedEventSchemaViolation` alert. Pipeline per queue: DLQ router → `platform_messages_*` → validation → `Handle`. (4) **`TenantRealmReadyPayload` corrected in `api/asyncapi.yaml`:** `realm_id`/`realm_type` → `realm` + `keycloak_shard` (both required, `minLength: 1`), matching Realm Provisioner's producer schema; regenerated `tenant_realm_ready.json`. (5) **Glue version resolution by definition (§7.3):** `GlueCodec` resolves each produced schema's version UUID once at startup with `glue:GetSchemaByDefinition`, sending the embedded schema in exactly the compact form `schema-gov register` uploads (`registeredDefinition`, parity-tested against Python for all 28 files), requiring `AVAILABLE`. The `GetSchemaVersion(LatestVersion)` prefetch and the 5-minute `StartRefresher` are deleted: "latest" mislabelled events during deploy/registration races, rollbacks and registered-ahead-of-deploy. A definition not registered yet fails startup until `schema-registry.yml` registers it. New floci integration test (`test/integration/glue_codec_test.go`) proves a build keeps stamping its own version after a newer one is registered. No table, route or event-name change. |
| 2.11 | 2026-09-21 | **Org-wide decision made: reverse the CLOSED-schema architecture (§16 OQ-6) to OPEN, resolving the Pass-5 conflict rev 2.9/2.10 left pending.** All 14 produced payload schemas — both `api/asyncapi.yaml`'s components and the on-disk JSON files — now declare `additionalProperties: true`, matching the 14 consumed schemas and the sibling `iam-user-profile` service's convention. Rewrote `asyncapi.yaml`'s `info.description` "Schema Evolution Rules" section and the entire `x-forward-compatibility` block to describe the OPEN-schema model (backward-compatible field additions, `required-settings` per language, `open-schema-contract`, updated `ci-integration`) instead of the retired CLOSED-schema rollout protocol — mirrored on `iam-user-profile`'s own equivalent, already-open-schema `asyncapi.yaml` for consistent platform-wide language. Also fixed two small pre-existing staleness bugs found while rewriting this block: "13 payloads emitted" → 14 (MFAReset was never counted), and "iam-membership-events ... 11" → 12 (same reason). **Verified against the real pinned `platform-schemagov:0.4` image directly: all 8 validate passes now succeed cleanly for the first time this session** (previously always at least Pass 5's 14 errors); `extract --check` shows drift on exactly one file, the already-known, already-decided `mfareset.json`/`mfa_reset.json` naming exception (rev 2.10) — nothing else. §16 OQ-6 and §7.3.1's SCHEMA-5 invariant are updated to record this as a superseding decision, not a further correction to the same text (the CLOSED-schema decision was genuinely true and intentional when OQ-6 first documented it — it has now been formally reversed, with a real consumer-rollout cost the LLD's own `x-forward-compatibility` rollout-sequence already describes, since every one of the 14 producing call sites and every validating consumer must tolerate unknown fields going forward). |
| 2.10 | 2026-09-21 | **`mfa_reset.json` vs `mfareset.json` confirmed as a genuine, permanent `platform-schemagov:0.4` internal inconsistency — resolved by decision, not a fix.** Running the real pinned image directly (`make schema-validate`, three times) proved `extract`'s writer and `validate`'s Pass-7 coverage check derive *different* expected filenames for the MFAReset event from the same `asyncapi.yaml` source — no filename satisfies both. Decision (owner's call): **keep `mfa_reset.json`**, so `schema-registry.yml`'s `validate`/Pass 7 stays clean; `extract --check` will therefore always report exactly this one file as drifted, using **its own computed name (`mfareset.json`) as the reported path**, not the committed file's actual name — a subtlety this revision's first commit got wrong (it checked for `mfa_reset.json` in the drifted-file set, which never matches; corrected same day after testing directly against the real tool's output caught it). Rather than leave `validate-test.yml`'s "Event schema sync check" step permanently red for a known, understood exception, it now wraps `extract --check`: a clean run passes as before; a failure is inspected, and if the drifted-file set is *exactly* `{internal/adapter/outbound/eventbus/schemas/mfareset.json}` it's treated as the known exception (non-blocking `::warning::`, exit 0) — any other drift, including this file plus something else, still fails the build (verified against 4 cases: clean, known-exception-only, exception-plus-new-drift, and a different single file — only the first two pass). Running `make schema-validate` locally will still show a stray `mfareset.json` after its `extract-schemas` step and a "15 errors" `validate` result — that's the same tool inconsistency, not a new bug; `extract-schemas` now deletes that stray file automatically (see the Makefile fix in this same day's commits) so `schema-validate` shows the real, expected error count without manual cleanup. |
| 2.9 | 2026-09-21 | **Rev 2.8 over-corrected — it flipped all 28 schemas' `additionalProperties` to `true`, silently reversing the deliberate CLOSED-schema decision (§16 OQ-6, "Resolved") for the 14 *produced* events without the org-wide decision `asyncapi.yaml`'s own `x-forward-compatibility` block explicitly requires before that flip.** A second, real CI run (`schema-gov extract --check`, `validate-test.yml`) caught the consequence indirectly: 27 of 28 on-disk schema files showed DRIFT against what `extract` regenerates from `api/asyncapi.yaml`, because `asyncapi.yaml`'s own component schemas for the 14 *consumed* events had never explicitly declared `additionalProperties: true` — they were left implicitly unset (intending "open"), and `schema-gov extract` was defaulting unset to `false` on every regeneration, which is what actually produced the original all-`false` state Pass 5 first flagged in rev 2.8, not a uniform "everything should be true" bug. **Corrected**: the 14 produced schemas' on-disk JSON files are reverted to `additionalProperties: false`, matching `asyncapi.yaml`'s own already-`false` component declarations (untouched by this fix) — no code or source change needed there, only undoing rev 2.8's mistaken flip. The 14 consumed schemas' `asyncapi.yaml` components now explicitly declare `additionalProperties: true` (matching the pre-existing "deliberately left unset (open)" comment's *intent*, just no longer relying on an unset value schema-gov's own extractor doesn't treat as open) — both source and derived JSON verified content-identical to a fresh `schema-gov extract` (28/28 match, using a locally-cached image; the CI-pinned `:0.4` itself remains unreachable from this environment for a live re-run). **Net result**: `extract --check` (drift) and Pass 7 (AsyncAPI↔schema coverage) are now fully clean. **Pass 5 (open-schema guard) still fails for the 14 produced schemas** — this is not a bug to fix but the pre-existing, deliberate closed-schema architecture (§16 OQ-6) genuinely conflicting with a platform-wide `schema-gov` policy that apparently changed or was never reconciled with this service's documented exception. Resolving it requires the "org-wide decision" `asyncapi.yaml` itself calls for — surfaced to the user rather than decided unilaterally a second time. The `mfa_reset.json` rename from rev 2.8 stands unchanged and remains correct (a separate, already-resolved naming issue, confirmed via Pass 7 now passing clean). |
| 2.8 | 2026-09-21 | **Real CI run against the pinned `platform-schemagov:0.4` image confirmed both schema-governance caveats rev 2.6 flagged as unconfirmed.** (1) Pass 5's open-schema guard: all 27 pre-existing `internal/adapter/outbound/eventbus/schemas/*.json` files had `additionalProperties: false`; changed to `additionalProperties: true` repo-wide. **This was an over-correction — see rev 2.9**, which reverts the 14 produced/closed schemas and properly fixes only the 14 consumed/open ones at the source. (2) `mfareset.json` renamed to `mfa_reset.json` (matches schema-gov's snake_case derivation from `MFAReset`/`MFAResetPayload`); `glue_codec.go`'s `schemaFileNames` map and every other reference updated (`scripts/init-floci.sh`, `.github/scripts/stage-produced-event-schemas.sh`, `glue_codec_fs_test.go`, `glue_codec_test.go`, `test/unit/domain_test.go`) — this part was correct and stands. Also closed a gap from rev 2.6's own `department_catalog_changed.json` addition: it was missing its `schemaFileNames` map entry (`"department_catalog_changed.json": "DepartmentCatalogChanged"`) — harmless in practice (the event is consumed-only, never `Encode`d) but inconsistent with the file's own "a new schema file needs one entry added here" convention comment; added. |
| 2.7 | 2026-09-21 | **`platform-events`/`eventcfg` config-loading migration lands, plus the two items rev 2.6 deferred.** `cmd/server/wiring.go` (new) factors the topic-publisher/codec/SQS-consumer builder helpers out of `main.go`; `cmd/reconciler/jobs/context.go`'s `Context` gains an `OutboxRunner *outbox.Runner` field, wired by `cmd/reconciler/main.go`. This unblocks the two things rev 2.6 found true and tested but couldn't commit standalone without breaking the build: (1) **`port.ReconcilerStore.PruneOutbox`** — the hand-rolled batched `DELETE FROM outbox_events` duplicating `outbox.Runner.PrunePublished` — is now **removed** (interface method, implementation, and all dedicated tests/fakes deleted); `.github/scripts/check-outbox-access.sh` (written in rev 2.6, verified to fire correctly, held back pending this) is now wired into `validate-quality.yml`. (2) **`iam_rls_violations_total`** (query implemented in rev 2.6) is now wired into a 5th `cmd/server/exporters.go` goroutine (`runBusinessExporters`), mirroring `iam-user-profile`'s `runRLSViolationExporter` — the counter is live, not just registered. Also added: **`.github/scripts/check-forbidden-events-bypass.sh`** (ported from `iam-delegation`'s identically-named script, wired into `validate-quality.yml`) — guards the SNS/SQS-transport and `events.Envelope` construction boundary (no raw `aws-sdk-go-v2` SNS/SQS call outside `cmd/server/main.go`, no direct transport method call outside `internal/adapter/outbound/eventbus/`, no `events.Envelope{}` struct literal); the codebase was already compliant, this closes the CI-enforcement gap. Full batch (this migration plus the two deferred items) re-verified as one unit: `go build`/`-tags integration`/`go vet`/`gofmt` clean, `make lint` 0 issues, `arch-lint` 0 warnings, all four CI scripts pass, unit+postgres+integration+e2e suites pass with `-race`, `go mod tidy` clean, `govulncheck` 0 vulnerabilities in code, merged coverage 99.1% (well above the 95% gate). |
| 2.6 | 2026-09-20 | **Production-readiness hardening pass: two new CI enforcement gates, one dead-code removal, one monitoring gap closed, one AsyncAPI gap closed.** (1) **Database-access invariant now CI-enforced, not just documented**: added a `golangci-lint` `forbidigo` rule (`.golangci.yml`) banning `pgxpool.New`/`pgxpool.Connect`/`pgx.Connect`/`sql.Open` repo-wide — every DB connection must go through `pgcommon.NewPool`. First version of the rule (trailing `\(` in the pattern) silently matched nothing under `analyze-types: true`, which matches the resolved identifier, not call-site text; caught via a deliberate sanity-check violation before trusting it, fixed. Verified zero violations repo-wide, production and test. See `.claude/architecture.md`'s new "Database Access Rule" section. (2) **Events/outbox invariant likewise CI-enforced**: added `.github/scripts/check-outbox-access.sh` (wiring into `validate-quality.yml` completed in rev 2.7, once the removal below could land without breaking the build), scanning Go raw-string literals (not whole-line text, to avoid false-positiving on this doc's own "inserts it into outbox_events" prose) for hand-rolled SQL against `outbox_events` outside `internal/adapter/outbound/eventbus/`. (3) **`port.ReconcilerStore.PruneOutbox`** — a hand-rolled batched `DELETE FROM outbox_events` that duplicated `outbox.Runner.PrunePublished` (§8.3/rev 2.5's fix) — confirmed zero production callers once the `PrunePublished` migration landed; its removal was prepared and verified in this pass but its commit was deferred to rev 2.7 (entangled with the in-flight `platform-events`/`eventcfg` migration noted in rev 2.5). (4) **`iam_org_membership_...iam_rls_violations_total` was registered but never incremented** (a known gap noted in `.claude/operations.md`) — the query side (`GaugeRepository.RLSViolationCounts`, `GROUP BY violation_type` over `rls_violation_log`) was implemented and tested against real Postgres in this pass; wiring it into a 5th exporter goroutine was likewise deferred to rev 2.7 for the same reason. (5) **`api/asyncapi.yaml` was missing the `catalog-orgm-q`/`DepartmentCatalogChanged` channel entirely** despite `catalog_consumer.go` (Gap 12) existing and being tested — added, with a deliberately open/undefined payload schema since neither this service's consumer nor `iam-catalog-admin`'s (nonexistent) producer defines real fields yet; see the Gap 12 appendix above for the two schema-governance caveats this surfaced (Pass 5 `additionalProperties` rule failing on all 25 pre-existing schemas; a pre-existing `mfa_reset.json`/`mfareset.json` filename mismatch). Merged statement coverage independently re-verified at 99.1% (`make cover-func`) during this pass, up from the 98.4% rev-2.3 figure. |
| 2.5 | 2026-09-20 | **§3.1/§8.8.1/§11.3 `httpx` adoption claim corrected — verified stale, not just re-confirmed.** Rev 2.3 asserted (with "confirmed by direct grep") that all five outbound clients used a hand-rolled per-package `propagateTraceparent` helper and that `internal/adapter/outbound/httpx` (`httpx.NewClient`) had "zero production callers." A fresh direct grep against the current tree shows the opposite: `propagateTraceparent` does not exist anywhere in this service's outbound-client packages, and all six outbound clients (the five from rev 2.3 plus `tokenservice`, added AUTH-9/IB-3 — see rev 2.4) construct their `http.Client` via `httpx.NewClient(timeout)`, whose `otelhttp`-wrapped transport injects W3C `traceparent` and emits a client span automatically. This migration was already complete and committed before this correction was written; rev 2.3's "confirmed by grep" claim was evidently accurate only as of that date and drifted afterward without a documentation update, or was itself mistaken — either way, §3.1 (package tree + prose), the §8.8.1 Workflow-client paragraph, and §11.3's tracing paragraph are corrected to state the current mechanism. No code changed by this revision; §18/`outbound_clients.go`'s functional descriptions are unaffected (`TokenServiceClient` was already documented correctly in rev 2.4). Also noted in this pass (uncommitted, external, not part of this LLD's own scope): a `platform-events`/`eventcfg` config-loading migration is in progress in the working tree. Its `outbox-prune` CronJob migration to `outbox.Runner.PrunePublished` initially failed 3 postgres integration tests (wrong deleted-row count); root-caused same day to a test-only gap, not a production bug — the tests never wired the new `jctx.OutboxRunner` dependency the migrated job body requires, so they silently exercised its documented no-op skip path (`OutboxRunner == nil` → `Succeeded=0`, no error) rather than the real prune logic; `cmd/reconciler/main.go`'s actual production wiring already constructed `OutboxRunner` correctly and was never the problem. Fixed by wiring a real `*outbox.Runner` into the shared test helper and two standalone tests in `test/postgres/`; full suite now passes. See `.claude/operations.md` §13.1/§20.1. |
| 2.4 | 2026-09-17 | **AUTH-9: service-account non-member guarantee (companion to the automation principal — HLD §5.8/§11.7, Realm Provisioner §2.5/RP-17, Token Service).** Ported from the tender-integration design set. The per-tenant `platform-automation` automation principal must never be able to hold a role. New invariant **AUTH-9**: it is minted directly in Keycloak by the Realm Provisioner and never flows through this service's invite/registration paths (P-6/I-3), so it acquires no `tenant_memberships` row — and because both role tables carry a composite FK to `tenant_memberships` (`fk_tnr_tenant_membership`/`fk_dm_tenant_membership`, TR-8/DM-4 — "grant cannot exist without membership"), a non-member is structurally barred from every tenant/department role. Added a defense-in-depth handler reject on the membership-create (P-6/I-3) and role-grant (P-10/P-28) paths with a new `403 service_account_not_grantable` (§17). Sibling LLDs list gains `iam-lld-realm-provisioner-service.md` and `iam-lld-token-service.md`. **No schema change** (the composite-FK bar already existed); no existing invariant, endpoint, or frozen name altered — this documents and hardens an existing structural guarantee. **Implementation follow-up (IB-3, closed 2026-09-17):** the explicit reject is now built in code — a new `port.TokenServiceClient.IsServiceAccount` outbound client (fails OPEN, `TOKEN_SERVICE_BASE_URL`/`TOKEN_SERVICE_TIMEOUT_MS`, mirrors the token-service side's new TS-5 `GET /service-accounts?principal_sub=` lookup) is checked at the top of `InvitationService.Invite`/`AddFromRegister`, `DeptMembershipService.Assign`, and `MembershipService.ReconcileRoles`, returning `403 service_account_not_grantable` before any other check. A Token Service outage degrades to allow (fail-open) rather than blocking these paths — the structural FK bar remains the primary guarantee. |
| 2.3 | 2026-09-06 | **Coverage push + two drift regressions, found and fixed; §3/§17 corrected to match.** (1) Merged statement coverage raised from 80.9% to **98.4%** (CI gate floor is 95%, `.github/scripts/coverage-gate.sh`) via ~300 new test functions across nearly every package; the only non-test fallout was one test-logic bug (a test wrongly assumed `MembershipService.SetStatus`'s owner-suspend path calls `TenantRoleRepository.CountActiveOwners` **twice** — it's called once; the test was fixed, not the code). (2) **Real Makefile bug:** `internal/core/port` and `internal/adapter/outbound/httpx` both carry their own `_test.go` files that `make test`/`make test-ci`/CI never actually ran — missing from `TEST_INTERNAL_PKGS`, even though the broader `-coverpkg` glob (`./internal/...`/`./pkg/...`) claimed to instrument them; instrumentation and execution are not the same thing. Fixed by adding both packages to `TEST_INTERNAL_PKGS`. (3) **go-arch-lint regression re-fixed:** `internal/adapter/outbound/eventbus/publisher.go` had drifted back to importing `postgres` directly (for `pgadapter.TxFromContext`) — the identical Clean-Architecture violation fixed once before (moving `WithTx`/`TxFromContext` into `internal/core/port/tx_runner.go`) had only ever landed in an uncommitted working tree and was silently lost when unrelated external commits landed; re-applied identically. `.go-arch-lint.yml` also had two components fall out of sync and were re-added — `httptransport` (`internal/adapter/outbound/httpx`) and `reconciler_jobs` (`cmd/reconciler/jobs`) — plus `tools` excluded from linting; `go-arch-lint check --project-path .` is zero-violation again. (4) §3.1's shared-library snippet and prose corrected: `go.mod` actually tracks `platform-gincommon v1.3.0` / `platform-pgcommon v1.3.0` (this document still showed `v1.2.0`/`v1.2.1`); the pgcommon bump is what supplies `IsConnectionException`/`IsInsufficientResources`/`IsPgError`, now used by `wrapConnErr` (§17, `db.go`) with a hand-rolled SQLSTATE-57/58 text fallback pgcommon doesn't cover. §17's `db_unavailable`/`dependency_unavailable` rows corrected to match: `wrapConnErr` classifies SQLSTATE class 08/53 (via the new pgcommon helpers), 57/58 (hand-rolled), and `puddle.ErrClosedPool` into `db_unavailable`, not `dependency_unavailable` — the latter remains declared/status-mapped but is not currently raised by any path (a prior bug that defaulted *unrecognized* errors to it, masking real business errors under a false 503, was already fixed and stays fixed). (5) §3 corrected for the `AuthZRepository` split (`port.AuthZRepository` + `postgres.AuthZRepository.FindMembershipProjection`, the I-8 four-table join factored out of `authz_service.go` so `core/service` depends on a port, not `*pgcommon.Pool`, directly) — added to the package tree; the three stray `gincommon.PropagateHeaders` claims (§3.1, §8.8.1, §11.3) corrected to the five outbound clients' actual mechanism, each package's own local `propagateTraceparent` helper (`otel`/`propagation.NewCompositeTextMapPropagator`), confirmed by direct grep against all five `http_client.go` files. **Found, not fixed (out of scope for this pass):** `internal/adapter/outbound/httpx` (`httpx.NewClient`, an otelhttp-instrumented shared-client factory, 100% covered by its own tests) has **zero production callers** — grepped clean outside its own test file — despite existing purely to replace the five clients' hand-rolled `http.Client` + `propagateTraceparent` construction; that migration was evidently started but never finished, and this document made no claim it was done, so nothing here needed correcting on that account, but it is noted as an open item. |
| 2.2 | 2026-09-05 | **§3.3.2 `RoutingPublisher` description corrected to match the actual implementation.** Surfaced by a cross-service SNS topic-naming audit (unrelated to this fix) that happened to read the real code. The text described `events.NewRoutingPublisher` (implying a `platform-events` library type) constructed with `TopicARNs: map[string]string{...}` and a routing-key function keyed on `Envelope.Source` — none of that exists. The real `internal/adapter/outbound/eventbus.RoutingPublisher` is this service's own local type (the shared library only exposes a single-topic `NewSNSPublisher`), holds two named `events.Publisher` fields (`membership`, `tenant`) rather than a generic map, and routes each envelope via `domain.TopicForEvent(env.Type)` — keyed on event **type**, not `Envelope.Source` (`TenantCreated`/`TrialStarted` → `tenant`, everything else defaults to `membership`). `.claude/architecture.md`'s equivalent paragraph carried the identical inaccuracy and was corrected in the same pass. No code changed — this was fictional pseudo-code, not a description of a prior real design. |
| 2.1 | 2026-09-03 | **RP↔O&M alignment corrections**, found by diffing this service's actual code against Realm Provisioner's actual code (not either side's docs). (1) `TenantRealmReady`'s consumer table row (§7.1) corrected — RP's frozen payload carries `realm`/`keycloak_shard` only, never `realm_id`/`realm_type`; the consumer previously read the latter two nonexistent fields, silently blanking both columns on every real dedicated-realm event (no `COALESCE` guard on the `UPDATE`) — fixed to read `realm` and hardcode `realm_type='dedicated'`. (2) EVT-11's `iam.membership.events` count corrected from eight to nine (twelve including the two relays and the `iam.tenant.events` pair) — the row's own enumeration had silently dropped `MFAReset` (§16 OQ-8/F6) despite the event catalogue table three rows below already documenting it correctly. (3) §8.10's invite sequence diagram corrected to show the `Idempotency-Key` header on the `CreateInvitedUser` call — RP-5 hard-requires it; it was previously omitted, which would 400 every real invite once `REALM_PROVISIONER_BASE_URL` was actually set. (4) §16 OQ-9 (I-16) corrected to note RP's poll sends a sentinel `x-tenant-id` (uuid.Nil) despite being cross-tenant — `platform-gincommon`'s shared `RequireAuth` requires that header unconditionally on every `/api/v1` route, with no per-route opt-out, so omitting it entirely (the original design) 401'd every real poll. All four were previously invisible to this service's own tests, which either bypass the real middleware chain or hand-construct the wrong payload shape to match the (buggy) code rather than RP's real wire format. |
| 2.0 | 2026-08-22 | **Post-decomposition Core LLD.** Rewritten from `org_membership_lld_5.md` (rev ~1.71) to describe only what Core still owns after all four extractions: **Catalog/Admin Config** (`departments`, `plans`), **Group Mapping/JIT Config** (`group_dept_role_mappings`, `group_tenant_role_mappings`, `group_dept_mappings`), **Tender ACL** (`tender_acl_entries`), and **Delegation** (`delegations` + the two `tenants` delegation-policy columns). I-8 shrinks to a **four-table** join (delegations removed, `active_delegations[]` dropped — ADR-0008 Option C, §6.1/§14); I-10 sources group resolution from the Group-Mapping Service (§8.5); `planDefaults` is a Catalog read-through (§6, §18.7); new inbound endpoint **I-15** (`members/:user_id/exists`) and new outbound clients (`catalogadmin`, `groupmappingclient`, `delegationcheck`) added; delegation events dropped, `MembershipRevoked` + `TenantMembershipsPurged` cascade signals added. Endpoint count **~54 → 38 (ADR-0007) → 33 (ADR-0008)** + I-15. Extracted tables/endpoints/events/invariants relocated with traceability (§4, §16). Dev-stage migration posture — outright removal, no expand/contract (§19). |
| ≤1.71 | — | See `org_membership_lld_5.md` for the full pre-decomposition history (A1–A72 register). |

> **Scope note.** This document is a *subtraction-and-rewire* of the monolith LLD, not a redesign. Everything Core retains keeps the monolith's prose, schema, contracts, and invariant IDs. Every extracted concern appears here **only** as a named cross-service dependency — never as owned data, an owned endpoint, an owned event, or an owned invariant. Retained invariant IDs are unchanged; relocated invariant families (`DEL-*`, `TAE-*`, `GDRM-*`/`GTRM-*`/`GDM-*`, `PLAN-*`) are listed with their new owning documents in §4 and §16.

### Table of Contents

1. [Document Overview](#1-document-overview)
2. [Service Responsibilities and Boundaries](#2-service-responsibilities-and-boundaries)
3. [Architecture and Package Layout](#3-architecture-and-package-layout)
4. [Data Model](#4-data-model)
5. [API Contract](#5-api-contract)
6. [Caching Design](#6-caching-design)
7. [Event Architecture](#7-event-architecture)
8. [Key Request Flows](#8-key-request-flows)
9. [Concurrency, Consistency, and Failure Handling](#9-concurrency-consistency-and-failure-handling)
10. [Security](#10-security)
11. [Observability](#11-observability)
12. [Configuration](#12-configuration)
13. [Deployment and Scaling](#13-deployment-and-scaling)
14. [Testing Strategy](#14-testing-strategy)
15. [GDPR, Data Lifecycle, and Compliance](#15-gdpr-data-lifecycle-and-compliance)
16. [Open Questions and Sign-off Register](#16-open-questions-and-sign-off-register)
17. [Appendix — Error Taxonomy](#17-appendix--error-taxonomy)
18. [Integration Details](#18-integration-details)
19. [Migration Strategy](#19-migration-strategy)
20. [Operational Considerations](#20-operational-considerations)
21. [Performance Considerations](#21-performance-considerations)

---

## 1. Document Overview

This document is the low-level design for the **Org & Membership (Core) Service** (`iam-org-membership`) **as it exists after the O&M decomposition programme** — the end-state in which four concerns that the pre-split monolith owned have been carved out into their own services (ADR-0007, ADR-0008). It is a **post-decomposition Core LLD**: it describes only what Core still owns and writes, and it re-expresses every reference to an extracted concern as a cross-service dependency rather than a local table, join, or handler.

Core still owns the **organizational layer of the IAM platform** — the source-of-truth model for how users are grouped into tenants, what tenant-level and department-level roles they hold, which departments a tenant has activated, the tenant's plan tier and feature-flag override, and the invitation lifecycle that admits users to a tenant. While Keycloak owns authentication and User Profile owns presentation identity, Core owns the business domain model of tenancy and membership. It remains the source of truth consumed by the AuthZ Enrichment service (via `GET /api/v1/internal/users/:id/memberships`, "I-8") for header injection on every authenticated request — a join that, post-decomposition, touches **four** Core-owned tables and nothing external (ADR-0008 §6.1, §14).

Refined into an implementable spec, this document gives the exact database schema, REST and internal API contracts, event payloads, caching behaviour, request flows, and operational characteristics needed to build and run the service. Where this document and the HLD disagree, the HLD is authoritative and the discrepancy is flagged in §16. Field names, event names, library names, and SLO numbers are taken directly from the HLD; see §4 (schema, HLD §7.3), §7 (events, HLD §9.4), and §11 (SLOs, HLD §3.4).

**The code is already at this end-state.** The consolidated `000000_initial_schema` migration (§19.1 — originally four separate drop migrations, `000013`–`000016`, since squashed) omits the four extracted table groups (`departments`/`plans`; `group_dept_role_mappings`/`group_tenant_role_mappings`/`group_dept_mappings`; `tender_acl_entries`; `delegations` and the two `tenants` delegation-policy columns). The outbound clients `catalogadmin`, `groupmappingclient`, and `delegationcheck` exist under `internal/adapter/outbound`; the `MembershipRevoked` and `TenantMembershipsPurged` event schemas both exist under their resolved names (§16 OQ-1, §7.3/§15.5); and no delegation, tender-ACL, or group-mapping handlers, domain types, or CronJobs remain. `core/service` still carries `catalog_service.go` and `group_mapping_service.go`, but these are now Core's **client-side** read-through / resolve services against the new owners, not owner-side services. This is a subtraction-and-rewire of the monolith, not a redesign: all retained content preserves the monolith's schema, contracts, invariants, and depth.

### 1.1 Relationship to the HLD

Core is one of the IAM subsystem's services (originally seven in HLD v1.41 §5.6; the decomposition programme carved four further services out of this one — see below). This LLD refines the HLD sections that pertain to what Core still owns:

| HLD section | What it specifies | Where this LLD refines it |
|---|---|---|
| §5.6 | Service responsibilities, tech, hot endpoint | §2, §3 |
| §7.3 | Org & Membership core schema | §4 |
| §7.1–7.2 | DB topology, RLS / GUC injection | §4.3, §10.1 |
| §8.2.1–8.2.3 | Tenant onboarding, SSO configuration, invitation flow | §8.1, §8.2 |
| §8.3 | AuthZ enrichment lookup (I-8) | §8.3 |
| §9.4 | Event catalog (`iam.membership.events`, `iam.tenant.events`) | §7 |
| §9.2 / §9.4 | Serialization (JSON), AsyncAPI contract, Glue Schema Registry | §7.2, §7.3, §7.3.1 |
| §6.1–6.6 | Role and permission model, plan gates | §5.2, §10 |
| §15.3 | Clean Architecture repo layout | §3 |

The **OOO delegation flow** row that the monolith carried here (HLD §8.6 → §8.6) is gone from Core's refinement scope: the delegation lifecycle now belongs to the Delegation Service (ADR-0008). Core's only surviving delegation-adjacent refinement is the synchronous delegate-impact gate on user removal (§8.8), a Workflow-Service interaction — not a delegation-ownership one (§2.3).

**Relationship to the pre-split monolith and the extraction LLDs.** This document derives directly from `org_membership_lld_5.md` (the pre-split Org & Membership monolith, rev ~1.71). Every section here is that monolith's corresponding section, pruned to Core's retained ownership and rewired at each former reference to an extracted concern. The two governing decisions and the four extraction LLDs are:

| Source | Role relative to this document |
|---|---|
| `org_membership_lld_5.md` (rev ~1.71) | The pre-split monolith this LLD is subtracted from. Retained content preserves its prose, schema, contracts, and invariant IDs verbatim. |
| ADR-0007 (`01-hld-delta-decomposition.md`) | Governs the first three extractions (Catalog/Admin Config, Group Mapping/JIT Config, Tender ACL). Its §2 fixes what stays in Core vs. moves out; §5 the new boundaries; §6 the new runtime interactions. |
| ADR-0008 (`02-hld-delta-delegation.md`) | Governs the fourth extraction (Delegation). Its §2/§5/§6 remove `delegations` from Core entirely (Option C), shrinking I-8's join from five tables to four (§6.1) and relocating the tenant delegation-policy columns (§2.1). |
| `iam-lld-catalog-admin-config-service.md` | Owner LLD for `departments` and `plans`. Core reads both through the Catalog client (§3). |
| `iam-lld-group-mapping-jit-config-service.md` | Owner LLD for `group_dept_role_mappings`, `group_tenant_role_mappings`, `group_dept_mappings`. Core resolves against it via `POST /internal/tenants/:id/group-resolution` (§3, §8 I-10). |
| `iam-lld-tender-acl-service.md` | Owner LLD for `tender_acl_entries`. Consumes Core's `GET /internal/tenants/:id/members/:user_id/exists`. |
| `iam-lld-delegation-service.md` | Owner LLD for `delegations` and delegation policy. Consumes Core's membership-existence endpoint (I-15) and the `MembershipRevoked`/`TenantMembershipsPurged` cascade signals. |

---

## 2. Service Responsibilities and Boundaries

### 2.1 In scope

The service owns and is the sole writer for:

- **Tenants** — the top-level organizational unit. Holds `plan`, subscription status, trial metadata, SSO configuration reference, locale, and the `local_accounts_enabled` flag. The definitive source consulted by AuthZ Enrichment for plan-gating decisions. (Post-decomposition, the `tenants` row no longer carries `delegation_max_duration_days` or `delegation_review_window_days` — both moved to the Delegation Service, ADR-0008 §2.1.)
- **Department activation** (`tenant_departments`) — the per-tenant activation junction recording which departments a tenant has switched on. Tenant admins manage this activation set; the **global department catalog itself is not owned here** (it moved to the Catalog / Admin Config Service, §2.2). `tenant_departments` keeps a reference to the now-external `departments` catalog, validated at write time against the `om:departments` read-through cache rather than a Postgres FK (ADR-0007 §4).
- **User-to-tenant memberships** — whether a user belongs to a tenant and their lifecycle state (`active`, `suspended`, `left`). Carries no role information (§16 A14).
- **Tenant-level role grants** (`tenant_roles`) — which **elevated** tenant role(s) a user holds, stored as a Catalog role UUID (`role_id`, ADR-0009 Option C) resolved from the Catalog roles table via `om:roles:{tenant_id}` cache (platform role names `tenant_owner`, `tenant_admin`, `tender_admin` are Go constants matched against Catalog entries). A separate table, one row per grant, because a user may hold **multiple simultaneously** (HLD §5.6/§6.1/§6.3, e.g. `tenant_admin` + `tender_admin` on one user) — a dimension distinct from tenant membership itself. **`member` is not stored** — it is implied by an active `tenant_memberships` row and derived at read time (§16 A29, TR-7); the member role UUID is barred by `chk_tr_role_id_not_nil`, never a persisted grant.
- **Department memberships** — the per-department assignment of a user at a specific role level (`preparator`, `reviewer`, `approver`). A user may belong to multiple departments at different role levels.
- **Department role labels** (`dept_role_labels`) — the three-rung department-level roles (Preparator, Reviewer, Approver — the `dept_role` ENUM) as a named catalog, defined per tenant with a tenant-customisable `display_name`. This allows tenants to rename roles without changing the platform's internal role codes. Despite the historical table name (`tenant_roles`, before the rev 0.97 rename freed that name for the tenant-level role table above), this has never held tenant-level roles; it only labels the department-level `dept_role` values. The Keycloak-group → role mapping that once lived alongside this concern now belongs to the Group Mapping / JIT Config Service (§2.2), not to `dept_role_labels` (§16 A9, DRL-3).
- **Tenant default locale** — the tenant-wide locale fallback (`en-US`, etc.) used by the LLM when a user has no personal locale preference. Distinct from per-user locale owned by User Profile.
- **Invitation lifecycle** (`pending_invitations`) — the two-step invite → accept staging that admits a user to a tenant (P-6/P-30/P-31, I-3), including the seat-cap contribution of `pending` rows (SEAT-1) and the Realm-Provisioner-coordinated Keycloak-user compensation saga (PI-9). Tenant-membership lifecycle, not a catalog/config concern (ADR-0007 §2.1).
- **Plan tier and feature-flag override** — `tenants.plan` (the tier a tenant is on) and `tenants.feature_flags` (the per-tenant Enterprise override delta, §16 A18) are the plan/entitlement state this service owns. The effective entitlement set is `effective = planDefaults(plan) ⊕ feature_flags` (override wins per key, PLAN-6), computed read-only at I-8 time. **Only the data source for `planDefaults` has moved:** the per-tier entitlement catalog (`plans`) is now owned by the Catalog / Admin Config Service, so `planDefaults(plan)` is a cached read-through against Catalog (`om:plans`, sourced via the Catalog client on a miss) instead of a local `SELECT`. The **merge point does not move** — the `feature_flags` operand is still a column on Core's own `tenants` row, written in-process by O-4 (`PATCH /api/v1/operator/tenants/:id/feature-flags`), and the merge still happens at Core's projection layer (ADR-0007 §4, §4.1, §6.4). Writing a column Core owns is exactly why O-4 stays here even though the `plans` catalog left. **Metered resource consumption (LLM tokens, API requests) and quota enforcement are explicitly out of scope** — HLD §10.6 states "IAM does not count tokens or requests itself"; that is owned end-to-end by the separate Usage & Metering Service (§16 A26, §2.2).

### 2.2 Out of scope (owned elsewhere)

| Concern | Owner | Why not here |
|---|---|---|
| Credentials, password policy, MFA, JWT issuance | Keycloak | Identity provider owns all authentication |
| Display identity (display_name, job_title, signature) | User Profile | Presentation concerns |
| Availability / OOO flag (display presentation) | User Profile (`user_availability`) | Presentation-only record; the authoritative delegation record is the Delegation Service's, not Core's (§2.3) |
| Global department catalog (`departments`) | **Catalog / Admin Config Service** (`iam-catalog-admin`) | Global, non-tenant-scoped reference data; Core only records per-tenant *activation* (`tenant_departments`) and reads the catalog through the `om:departments` cache (ADR-0007 §2.2, §5) |
| Plan entitlement catalog (`plans`) | **Catalog / Admin Config Service** (`iam-catalog-admin`) | The per-tier entitlement baseline is operator/billing-admin config; Core owns only the tenant's `plan` tier and `feature_flags` override, and reads `planDefaults` through the `om:plans` cache (ADR-0007 §2.2, §4.1) |
| Group→department / group→role JIT mappings (`group_dept_role_mappings`, `group_tenant_role_mappings`, `group_dept_mappings`) | **Group Mapping / JIT Config Service** (`iam-group-mapping`) | Pure JIT-provisioning inputs with no membership state of their own; Core resolves them at login via one call to the Group Mapping Service and still writes the resulting `dept_memberships`/`tenant_roles` itself (ADR-0007 §5, §6.2; §8 I-10) |
| Tender ACL overlay (`tender_acl_entries`) | **Tender ACL Service** (`iam-tender-acl`) | Additive access overlay consulted by the Tender domain; extracted as a near-literal lift (ADR-0007 Option D deferred). Core serves only its grant-time membership check (ADR-0007 §5, §6.5) |
| Delegation record, lifecycle, policy, and events (`delegations`, `delegation_tenant_settings`) | **Delegation Service** (`iam-delegation`) | The authoritative workflow-rerouting record and its OOO lifecycle; removed from Core entirely under Option C so I-8 joins four tables, not five (ADR-0008 §2.1, §5, §6.1) |
| Audit records | Audit Log | Append-only compliance store |
| Realm / Keycloak admin mutations | Realm Provisioner | Sole caller of Keycloak Admin API |
| Workflow template authoring | Workflow Service | Domain logic outside IAM |
| Assignee-override / workflow assignment state (`assignee_overrides`) | Workflow Service | **Workflow-execution state**, not IAM state (§16 A32(d)). Core **validates the identities and permissions** for an override and **emits `TenderAssigneeOverridden`** (§7.3) so downstream consumers are notified, but does **not persist** the workflow-instance/node-level assignment record. |
| Tender content and bids | Tender Service | Tender domain |
| Metered resource consumption (LLM tokens, API requests) and quota enforcement | Usage & Metering Service | HLD §10.6: "IAM does not count tokens or requests itself" — Core owns only the static `plan` tier and `feature_flags` override delta (§16 A26) |

The service **never calls the Keycloak Admin API** and **never writes to another service's database**. Cross-service data is obtained via API or via subscribed events. Post-decomposition, Core holds three synchronous **outbound** dependencies on the extracted services — a read-through to Catalog (`om:plans`/`om:departments`), a login-time resolve against Group Mapping (I-10), and a dept-scope lookup against Delegation on the user-removal path (§8.8) — plus one **inbound** endpoint it serves (rather than calls): the membership-existence check (I-15) that Tender ACL and Delegation consume. All four are off the I-8 hot path (ADR-0007 §6, ADR-0008 §6, §9).

### 2.3 Ownership split — delegation and availability

The monolith recorded a **two-records / two-owners** split for delegation: an *authoritative* `delegations` record (Core) that drove workflow rerouting, and a *presentation* `user_availability` record (User Profile) that held the OOO window and a `delegate_id` pointer rendered in the dashboard. **Post-decomposition, neither of these records lives in Core:**

- **`delegations`** — the authoritative record (scope `all`/`department`/`tender`, optional `scope_id`, hard time bounds, and the `DelegationStarted`/`DelegationEnded`/`DelegationReviewRequested` events) is now owned end-to-end by the **Delegation Service** (`iam-delegation`), on its own database and its own topic `iam.delegation.events`. Core **dropped the `delegations` table** and the availability-first coordination (former DEL-6) along with it (ADR-0008 §2.1, §5). Under Option C, I-8 no longer joins `delegations` and no longer returns `active_delegations[]` — the field was passthrough-only and no consumer read it for a decision (ADR-0008 §6.1).
- **`user_availability`** — the presentation record (`status`, OOO window, `delegate_id`) was always User Profile's, never Core's. It — not I-8 — is the dashboard's source for a user's current delegate pointer (ADR-0008 §6.1).

The historical split is preserved as design context, but both records now sit **outside Core**. Core's **only remaining delegation touchpoint** is the synchronous **delegate-impact gate** on user removal (§8.8): when an admin removes a user (P-8; the Keycloak-driven I-5 deletion is not gated, DEC-1) or resolves the resulting `409 workflow_resolution_required` (P-26), Core calls the **Workflow Service** (`WorkflowClient.GetDelegateImpact` / `ReassignDelegate` / `CancelByDelegate`) — Workflow answers from its own assignment state and needs no `delegations` data (ADR-0008 §2.2, §6.4). The one place the monolith read `delegations` locally within that gate (the §8.8.4 department-scope pre-filter) is now a synchronous **Core → Delegation** call, `GET /internal/delegations/dept-delegate` (the `delegationcheck` client, §3); on Delegation being unreachable the gate degrades to tenant-wide impact — still correct, less precise (ADR-0008 §9). The **ending of the affected delegation rows is no longer Core's**: once Core commits the removal it emits `MembershipRevoked` (per user) / `TenantMembershipsPurged` (tenant-level; §15.5, §16 OQ-1 resolved), and the Delegation Service consumes these on `delegation-cascade-q` to end its own rows and clear the availability pointer asynchronously (ADR-0008 §6.4; §7). A lingering `active` delegation row on a departed party is inert — nothing routes on it and nothing authorizes on it (ADR-0008 §6.5).

---

## 3. Architecture and Package Layout

The service follows the platform Clean Architecture / Ports-and-Adapters layout (HLD §15.3): dependencies point inward, `core/domain` imports nothing external, and the three binaries — `cmd/server` (HTTP API, three SQS consumers, outbox runner, five exporter goroutines), `cmd/reconciler` (the 8 CronJobs) and `cmd/migrate` (the schema-migration hook Job, §13.1) — are the only composition roots. All four extractions (ADR-0007 catalog/plans, group-mapping, ADR-0008 tender-ACL, delegation) have landed: every owner-side package (domain, ports, repositories, handlers, services) for those four concerns is gone, along with the `userprofile/` adapter (dead code once delegation's OOO coordination moved out — LLD §16 OQ-5). In their place Core carries six outbound HTTP clients through which it reads the extracted data or calls sibling services — `workflow`, `realmprovisioner`, `catalogadmin`, `groupmappingclient`, `delegationcheck`, `tokenservice` (AUTH-9/IB-3) — each behind a `core/port` interface. The client-side `catalog_service.go` / `group_mapping_service.go` in `core/service` are read-through/resolve services against those new owners, **not** owner-side services; `core/domain` still carries small read-model types (`plan.go`, `group_mapping.go`) for the data those caches return, not for locally-owned tables.

```
iam-org-membership/
├── cmd/
│   ├── server/
│   │   ├── main.go                          # composition root — pools, middleware, 3 SQS consumers, outbox runner, exporter goroutines, shutdown; RUN_MIGRATIONS gate
│   │   ├── wiring.go                        # topic publisher / Glue codec builders (buildTopicPublisher, buildTopicCodec)
│   │   ├── identity.go                      # resolveAppEnv / loggerEnv — one resolved environment for metrics, tracing, logs
│   │   ├── consumer_heartbeat.go            # per-queue consumer heartbeat, reported by /readyz
│   │   ├── exporters.go                     # 5 ticker-goroutine metric exporters (4 gauges + iam_rls_violations_total; not CronJobs)
│   │   ├── operator_wiring.go               # operator-console read wiring
│   │   ├── auditadmin.go                    # `audit-admin`: operator tool for parked/waiting pending_audit_entries rows (rev 2.56)
│   │   └── swagger_info.go
│   ├── migrate/
│   │   └── main.go                          # MigrateSchema (outbox schema, then domain migrations) and exit; Helm pre-install/pre-upgrade hook Job; MIGRATE_TIMEOUT 10m
│   └── reconciler/
│       ├── main.go                          # single binary, dispatched via --job=<name>; drives the 8 CronJobs; Pushgateway push
│       ├── identity.go                      # resolveAppEnv / loggerEnv (same rules as cmd/server)
│       └── jobs/
│           ├── context.go                   # jobs.Context{TxRunner, repos, Logger, RealmProvisioner, ...}
│           ├── invitation_expiry.go
│           ├── invitation_kc_cleanup.go
│           ├── realm_config_sync.go
│           ├── trial_cleanup.go
│           ├── outbox_prune.go
│           ├── processed_events_prune.go
│           ├── parked_events_replay.go
│           ├── trial_ledger_prune.go
│           └── dept_seed_backfill.go     # one-time job, not a CronJob
│                                             # (removed: delegation_expiry.go, delegation_review.go)
├── internal/
│   ├── core/
│   │   ├── domain/
│   │   │   ├── tenant.go                    # Tenant, TenantPlan, SubscriptionStatus
│   │   │   │                                #   (no delegation-policy fields — moved out, ADR-0008 §2.1)
│   │   │   ├── department.go                # Department (Catalog read-model), TenantDepartment (activation)
│   │   │   ├── plan.go                      # Plan read-model — planDefaults sourced via om:plans (Catalog Service)
│   │   │   ├── membership.go                # TenantMembership, DeptMembership, RoleLevel
│   │   │   ├── role.go                      # TenantRoleCode, DeptRole, DeptRoleLabel
│   │   │   ├── group_mapping.go             # GroupDeptRoleMapping read-model — resolved via Group Mapping Service (I-10)
│   │   │   ├── invitation.go                # PendingInvitation, InvitationStatus (P-6/P-30/P-31, I-3)
│   │   │   ├── event.go / event_payloads.go # DomainEvent + payload types (incl. MembershipRevoked, TenantMembershipsPurged)
│   │   │   └── errors.go                    # DomainError catalogue (ErrWorkflowResolutionRequired, ErrSeatLimitReached, ...)
│   │   │                                    # (removed: delegation.go, tender_acl.go)
│   │   │                                    # also: eligibility.go, operator_tenant_list.go, principals.go, tenant_branding.go, tenant_roster.go
│   │   ├── port/
│   │   │   ├── tenant_repository.go
│   │   │   ├── department_repository.go     # tenant_departments activation only
│   │   │   ├── membership_repository.go
│   │   │   ├── invitation_repository.go
│   │   │   ├── authz_repository.go          # AuthZRepository — I-8's four-table join port; core/service depends on this, not *pgcommon.Pool (Clean Architecture)
│   │   │   ├── cache.go
│   │   │   ├── catalog_reader.go            # read-through to Catalog Service (om:plans, om:departments)
│   │   │   ├── group_mapping_client.go      # GroupMappingClient — group→dept/role JIT resolution (I-10)
│   │   │   ├── outbound_clients.go          # WorkflowClient, RealmProvisionerClient, DelegationCheckClient, CatalogAdminClient
│   │   │   ├── event_publisher.go
│   │   │   ├── audit_recorder.go            # AuditRecorder (Record/RecordBatch) + AuditEntry, carried on the tx ctx like EventPublisher (rev 2.50)
│   │   │   ├── tx_runner.go
│   │   │   ├── idempotency.go                # Inbox (exactly-once claim + fn in one tx) / InboxPruner — platform-events pkg/inbox
│   │   │   ├── reconciler_store.go          # ReconcilerStore — cross-tenant reconciler queries (sysPool)
│   │   │   └── logger.go                    # port.Logger + SlogStyleLogger bridge onto platform-gincommon's logger
│   │   │                                    # (removed: delegation_repository.go, acl_repository.go, user_profile_client.go)
│   │   └── service/
│   │       ├── tenant_service.go            # tenants, plan tier + feature_flags override
│   │       ├── department_service.go        # department activation (tenant_departments)
│   │       ├── role_label_service.go        # dept_role_labels (tenant-customizable display labels)
│   │       ├── dept_membership_service.go   # dept_memberships incl. §8.8.4 delegate-scope gating
│   │       ├── membership_service.go        # RemoveUser + delegate-impact pre-check/resolution (§8.8), TM-8/12/13, SEAT-1
│   │       ├── invitation_service.go        # invite/accept saga, seat-cap, KC-user compensation
│   │       ├── provisioning_service.go      # trial signup (§8.1), consumer-driven tenant provisioning
│   │       ├── operator_service.go          # O-4/O-7
│   │       ├── operator_query_service.go    # O-8/O-9/O-10 (operator console reads)
│   │       ├── authz_service.go             # I-8 hot-path memberships projection
│   │       ├── subscription_lapse_service.go # I-16 subscription-lapse bulk read (sysPool)
│   │       ├── tenant_resolution_service.go # PUB-1 pre-login tenant/realm resolution
│   │       ├── session_context_service.go # P-35 caller's own session context (I-8 projection + om:tenant)
│   │       ├── cache_keys.go                # om:* cache key builders
│   │       ├── catalog_service.go           # CLIENT-SIDE read-through against Catalog Service (NOT fail-open)
│   │       └── group_mapping_service.go     # CLIENT-SIDE resolve against Group Mapping Service (fails open)
│   │                                        # (removed: delegation_service.go, tender_acl_service.go)
│   │                                        # also: admin_role_guard.go, branding_service.go, tenant_owner_contact_service.go, tenant_roster_service.go
│   └── adapter/
│       ├── inbound/
│       │   ├── http/
│       │   │   ├── router.go                # route registration, health/ready wiring
│       │   │   ├── tenant_handler.go
│       │   │   ├── department_handler.go
│       │   │   ├── dept_membership_handler.go
│       │   │   ├── role_label_handler.go
│       │   │   ├── membership_handler.go    # DELETE pre-check; POST .../removal-resolution (P-26)
│       │   │   ├── invitation_handler.go
│       │   │   ├── internal_handler.go      # I-1..5, I-8..11, I-13..20, I-22, I-23, CR-4, role members (incl. members/:user_id/exists existence check)
│       │   │   ├── operator_handler.go
│       │   │   ├── branding_handler.go / tenant_roster_handler.go
│       │   │   ├── path_tenant.go / read_consistency.go / apierrors/
│       │   │   ├── public_handler.go        # PUB-1 (unauthenticated, outside the protected group)
│       │   │   ├── me_handler.go            # P-35 /api/v1/me/session-context (caller-self, no parameters)
│       │   │   ├── middleware.go            # HandleError (RFC 9457 via gincommon.AbortWithProblem; Details as library extension members), NormalizeAuthErrors, GUCBridge, RequireJSONContentType, role/tenant gates
│       │   │   ├── dto.go / errors.go
│       │   │   └── docs.go / asyncapi.go / swagger_initializer.go / swagger_theme.go   # doc pages, serve apispec.AsyncAPISpec
│       │   │                                # (removed: group_mapping_handler.go, delegation_handler.go, acl_handler.go)
│       │   ├── consumer/
│       │   │   ├── membership_event_consumer.go   # SQS: tenant-orgm-q, billing-orgm-q; EVT-14/15/16
│       │   │   ├── catalog_consumer.go      # SQS: catalog-orgm-q ← DepartmentCatalogChanged / PlanCatalogChanged (cache invalidation, CACHE-11)
│       │   │   └── dedup.go                 # processOnce / ackUnknown over port.Inbox (IDEMP-1..4)
│       │   └── sqspipeline/                 # inbound pipeline every queue runs (moved out of cmd/server, rev 2.17)
│       │       ├── consumer.go              # NewConsumer / EnvForQueue defaults, GlueDecodeCodec, WithDLQForwarding, consumer span
│       │       ├── dlq.go                   # RequireDLQ startup preflight, routeRejectsToDLQ permanent-reject shortcut
│       │       └── inbound_schema.go        # Validator / ValidatorFunc, validateConsumed, Handler (the composed chain)
│       └── outbound/
│           ├── postgres/
│           │   ├── tenant_repository.go / tenant_department_repository.go / tenant_role_repository.go
│           │   ├── membership_repository.go / dept_membership_repository.go / dept_role_label_repository.go / invitation_repository.go
│           │   ├── reconciler_store.go      # ReconcilerStore (BYPASSRLS sysPool) — seat-overage, realm-sync, trial hard-delete sweeps
│           │   ├── gauge_repository.go      # GaugeRepository — the exporter COUNT queries + RLSViolationCounts
│           │   ├── authz_repository.go      # AuthZRepository.FindMembershipProjection — the I-8 four-table join itself (moved out of core/service/authz_service.go)
│           │   ├── db.go                    # DSNFromEnv / MigrationDSNFromEnv delegate to pgcommon; SystemPoolConfig (PoolName system); wrapConnErr (§17)
│           │   ├── migrate.go               # RunMigrations (pgcommon migrate.Runner) + MigrateSchema (outbox schema, then domain; dirty/rollback errors explained)
│           │   ├── logger_adapter.go        # port.Logger → pgcommon domain.Logger bridge
│           │   ├── idempotency_repository.go # InboxRepository: port.Inbox / port.InboxPruner over inbox.Store, shared by every SQS consumer
│           │   ├── scan_tenant.go
│           │   └── migrations/              # 000000_initial_schema.{up,down}.sql (consolidated base) + 000011_plan_last_event_at (rev 2.62) + 000012_trial_plan (rev 2.65)
│           │                                #   + 000013_tenant_logo_key + 000014_automation_principal_id + 000015_tenant_roles_role_id
│           │                                #   (all pre-deployment schema history squashed into 000000, §19.1)
│           ├── valkey/
│           │   └── cache.go                 # go-redis/v9 — om:tenant, om:plans, om:departments, om:grm/gdm/gtrm
│           ├── eventbus/
│           │   ├── publisher.go             # enqueue-time Publisher — outbox.Enqueue / EnqueueOrdered under the ordering-key advisory lock (§9.2)
│           │   ├── routing_publisher.go     # RoutingPublisher (2 topics), both lanes always published, failures merged
│           │   ├── codec.go                 # local eventbus.Codec — outbox-enqueue-time JSON validation + NoopCodec
│           │   ├── validating_codec.go      # JSON Schema Draft-07 validation against schemas/*.json (produced and consumed)
│           │   ├── glue_codec.go            # AWS Glue Schema Registry encode codec (events.Codec) — one per topic; version resolved by definition at startup
│           │   └── schemas/*.json           # 29 embedded JSON Schema Draft-07 files (13 produced — 10 membership + 3 tenant — and 16 consumed)
│           ├── workflow/                    # HTTP client — GetDelegateImpact/Reassign/Cancel (§8.8)
│           ├── realmprovisioner/            # HTTP client — CreateInvitedUser/DeleteUser/PatchRealmConfig/RevokeUserSessions/ResetMFA
│           ├── catalogadmin/                # HTTP client — read-only departments/plans/roles (Catalog Service, NOT fail-open)
│           ├── groupmappingclient/          # HTTP client — group→dept/role JIT resolution (Group Mapping Service, fails open)
│           ├── delegationcheck/             # HTTP client — dept-scoped delegate lookup (Delegation Service, fails open)
│           ├── tokenservice/                # HTTP client — service-account-not-grantable check, TS-5 (Token Service, fails open, AUTH-9/IB-3)
│           ├── auditrecorder/               # port.AuditRecorder over platform-audit auditoutbox.Enqueuer — AL-5 entries into pending_audit_entries on the caller's tx; LoadConfig (AUDIT_*) (rev 2.50; replaces the deleted auditlog/ HTTP client)
│           ├── httpx/                       # otelhttp-instrumented shared http.Client factory — ADOPTED by all six outbound clients above (rev 2.5; corrects rev 2.3's stale "zero production callers" claim)
│           └── metrics/                     # business.go (Tier 1/2 via gincommon.NewShared*Vec, Tier 3 via NewCounterVec/NewGauge/NewHistogramVec) + registry.go (PlatformRegistry status mirror)
│                                             # (removed: userprofile/ — dead code once OOO coordination moved out, §16 OQ-5)
├── pkg/requestctx/                          # context.go — typed RequestContext{UserID, TenantID, Roles, ClientIP, UserAgent}; guc.go — WithSystemTenant / WithTenant RLS GUC rebinding
├── api/
│   ├── asyncapi.yaml                        # iam.membership.events / iam.tenant.events — AsyncAPI 3.0 source of truth
│   └── embed.go                             # //go:embed asyncapi.yaml — single source, served by http/docs.go + asyncapi.go
│                                             # (removed: openapi.yaml — REST contract is now docs/swagger/*, generated)
├── docs/
│   ├── swagger/                             # generated via `make swag` from handler annotations — the REST contract
│   ├── architecture/                        # narrative diagrams (mermaid)
│   ├── lld/                                 # this document
│   ├── observability/                       # README, metric-registry.md (generated by `make metrics-inventory`), migration.md, runbooks.md
│   └── runbook-{i8-latency,outbox-dead-letter,rls-cross-tenant,schema-registry}.md
├── deploy/
│   ├── helm/                                # Deployment + HPA(2-8) + migrate hook Job + 8 CronJobs + PDB + NetworkPolicy + PrometheusRule + ServiceMonitor
│   ├── iam/                                 # IRSA policies
│   └── monitoring/                          # app-alerts.yml, slo-rules.yml, schema-registry-alerts.yml, dashboards/ (business-health, data-integrity, i8-latency, platform-audit), platform-audit-rules.yml
├── scripts/                                 # init-db.sql, init-floci.sh, init-dep-dbs.sh, init-peer-dbs.sh, init-peer-aws.sh, patch-swagger-extensions.py, merge_coverage.py
├── test/{unit,postgres,integration,e2e,helm,dbseed}/
└── Dockerfile  docker-compose.yml  Makefile  go.mod  .golangci.yml
```

**The schema-governance workspace is `internal/adapter/outbound/eventbus/schemas/`**, colocated with the eventbus adapter rather than a standalone `internal/eventschema/` package — it is embedded directly into the `ValidatingCodec` via `//go:embed schemas/*.json`. Each `*.json` file is a JSON Schema Draft-07 document for one event type, and is what `schema-gov validate` checks for AsyncAPI coverage, `schema-gov register` uploads to the appropriate Glue registry, and `schema-gov diff` uses for breaking-change detection. The set is generated from `api/asyncapi.yaml` via `schema-gov extract`, then committed; `extract --check` runs in CI to catch drift. Post-decomposition the delegation event schemas are gone (produced instead by `iam-delegation` on its own `iam.delegation.events` topic, ADR-0008 §10); `membership_revoked.json` and `tenant_memberships_purged.json` (files are snake_case, `<event_type>.json`; the latter is the tenant-wide purge cascade signal — no naming collision with Realm Provisioner's own event of that name) are the two additions driving Delegation/Tender-ACL/Group-Mapping's own cascade cleanups.

**The reconciler drives exactly 8 CronJobs** — `invitation-expiry`, `invitation-kc-cleanup`, `realm-config-sync`, `trial-cleanup`, `outbox-prune`, `processed-events-prune`, `parked-events-replay`, `trial-ledger-prune` (§13.1), one file each under `cmd/reconciler/jobs/`. **`seat-overage-reconcile` is retired (CD-54, LLD rev 2.49).** The delegation and tender-ACL CronJobs (`delegation-expiry`, `delegation-review`, `delegation-cleanup`, `acl-cleanup`) left with their owning services (ADR-0007, ADR-0008 §2.1). The five metric exporters — four gauges (`iam_org_membership_tenant_ownerless`, `iam_org_membership_realm_sync_pending`, `iam_org_membership_pending_invitations_stale`, `iam_org_membership_parked_tenant_events_stale`) plus the `iam_rls_violations_total` counter fed from `rls_violation_log` — are 5-minute ticker goroutines in `cmd/server` (`runBusinessExporters`, `exporters.go`, over `pgadapter.GaugeRepository` on the BYPASSRLS `sysPool`), not CronJobs — do not double-count them against the 8. Schema migrations are a third binary, `cmd/migrate`, run as a Helm hook Job (§13.1), not a CronJob either.

### 3.1 Shared library dependencies (HLD §15.4)

```
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2     v2.9.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2        v2.4.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2      v2.2.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit            v0.1.2
)
```

`platform-audit` (adopted at v0.1.0 in rev 2.50, now v0.1.2) is used in **outbox mode**: `auditoutbox.Enqueuer` writes AL-5 entries into its own `pending_audit_entries` on the business transaction, `auditoutbox.Runner` delivers them from the sysPool, `auditoutbox.ApplySchema` owns the table's schema (this service adds RLS and grants in `000000_initial_schema`), and `audit.InitMetrics` registers `platform_audit_*`.

`platform-pgcommon/v2` tracks `v2.0.0` (rev 2.15; history: v1.1.1 → v1.2.1 → v1.3.0 → v2.0.0). `postgres/logger_adapter.go` bridges `core/port.Logger` onto its public `domain.Logger`. Error classification uses its SQLSTATE helpers only — `IsConnectionException`/`IsInsufficientResources`/`IsOperatorIntervention`/`IsSystemError`/`IsPoolClosed` (503 `db_unavailable`), `IsQueryCanceled`/`IsLockNotAvailable` (503 `request_timeout`), `IsDeadlock`/`IsSerializationFailure` (409 `concurrent_update`), `IsUniqueViolation`/`ConstraintName` — with no SQLSTATE text matching (rev 2.16). `Config.StatementTimeout`/`LockTimeout` (`PG_STATEMENT_TIMEOUT` 5s, `PG_LOCK_TIMEOUT` 2s) are applied per transaction; cmd/reconciler overrides the statement timeout (`RECONCILER_STATEMENT_TIMEOUT` 120s). The BYPASSRLS pool has `PoolName = "system"`.

**`platform-schemagov` is not a Go module and does not appear in `go.mod`.** It is a Python 3.12 CLI tool (entrypoint: `schema-gov`), pinned at 0.4 / v0.4.0 to match sibling `iam-user-profile2`. CI installs it from source (`pip install git+…@v0.4.0`, since the GHCR package's Actions-access allow-list excludes this repo); local `make` targets run the Docker image `ghcr.io/bcbp-solutions-fzc-llc/platform-schemagov:0.4` (`SCHEMA_GOV_IMAGE`) with the repo mounted at `/workspace` — there is no Go import, no SDK, and no runtime dependency. It governs the schema pipeline (validate → diff → register) but has zero presence in application code. See §7.3.1 for the full CI integration.

The six outbound clients (`workflow`, `realmprovisioner`, `catalogadmin`, `groupmappingclient`, `delegationcheck`, `tokenservice`) add **no** new third-party dependency — each is a plain `net/http` client behind a `core/port` interface, wired at `main.go`, mesh-only over mTLS, built on the identical construction pattern: `client: httpx.NewClient(timeout)` (`internal/adapter/outbound/httpx`, an `otelhttp`-wrapped shared `http.Client` factory whose transport injects W3C `traceparent` and emits a client span automatically — **not** a hand-rolled per-package `propagateTraceparent` helper, and **not** `gincommon.PropagateHeaders` either), plus a configurable `*_TIMEOUT_MS` env var. **Corrected rev 2.5**: rev 2.3 described the opposite — a hand-built `http.Client` per package plus a local `propagateTraceparent` helper, with `httpx` as unadopted scaffolding — "confirmed by grep" at the time, but a fresh grep against the current tree finds zero `propagateTraceparent` code anywhere and `httpx.NewClient` called from all six clients; see rev 2.5's changelog entry. There is no `userprofile` client any more — deleted as dead code once delegation's OOO coordination moved out (LLD §16 OQ-5).

### 3.2 Dependency rules (enforced in CI)

Identical to `iam-user-profile`: `core/domain` → nothing external; `core/port` → `core/domain` only; `core/service` → `core/domain` + `core/port`; `adapter/*` implements `core/port`. The client-side `catalog_service.go` / `group_mapping_service.go` depend only on their `core/port` interfaces (`catalog_reader`, `group_mapping_client`), never on the `catalogadmin` / `groupmappingclient` HTTP adapters directly — the same inward-pointing discipline every sibling service applies to an outbound dependency. Enforced by `go-arch-lint` (`.go-arch-lint.yml`), which additionally declares `httptransport` (`internal/adapter/outbound/httpx`, §3.1), `reconciler_jobs` (`cmd/reconciler/jobs`), `observability` (`internal/adapter/outbound/metrics`) and `inbound_pipeline` (`internal/adapter/inbound/sqspipeline` — may depend on `adapters_inbound`, `port`, `domain`, `observability` only, so it never imports an outbound adapter; `cmd/server` adapts `ValidatingCodec` into its `Validator`) as their own components, puts `cmd/server`, `cmd/reconciler` and `cmd/migrate` in the `cmd` component, and excludes `test`/`scripts`/`deploy`/`tools` from linting. `internal/adapter/outbound/eventbus/publisher.go` importing `postgres` directly (for `pgadapter.TxFromContext`) is the one violation this rule set has caught twice — fixed once by moving `WithTx`/`TxFromContext` into `internal/core/port/tx_runner.go` (`postgres.WithTx`/`postgres.TxFromContext` remain as thin re-export wrappers for existing test call sites), lost when that fix landed only in an uncommitted working tree and was silently overwritten by unrelated external commits, then re-applied identically (rev 2.3). `go-arch-lint check --project-path .` (`.github/scripts/arch-lint.sh`) reports zero violations (re-run 2026-10-03); re-verify this specific import after any rebase that touches `eventbus/publisher.go`.

**Three more CI-enforced invariants, added 2026-09-20/21 (rev 2.6/2.7), sitting alongside `go-arch-lint` but implemented differently:** (1) every database connection/pool must go through `pgcommon.NewPool` — enforced by a `golangci-lint` `forbidigo` rule (`.golangci.yml`) banning `pgxpool.New`/`pgxpool.NewWithConfig`/`pgxpool.Connect`/`pgx.Connect`/`pgx.ConnectConfig`/`sql.Open` anywhere in the tree; (2) every `outbox_events` mutation must go through `platform-events` (`outbox.Enqueue`/`outbox.Runner.PrunePublished`), never hand-rolled SQL — enforced by `.github/scripts/check-outbox-access.sh` (wired into `validate-quality.yml` in rev 2.7, once `port.ReconcilerStore.PruneOutbox`'s removal could land without breaking the build); (3) every SNS publish / SQS consume must go through `platform-events`, never a raw `aws-sdk-go-v2` SNS/SQS call or a hand-built `events.Envelope{}` — enforced by `.github/scripts/check-forbidden-events-bypass.sh` (rev 2.7, ported from `iam-delegation`). All three were verified to actually fire (not just be present in config) against deliberate sanity-check violations before being trusted — the `forbidigo` rule's first draft used a trailing `\(` in the pattern, which `analyze-types: true` mode silently never matches (it resolves the qualified identifier, not call-site text). Full detail: `.claude/architecture.md`'s "Database Access Rule" and "Events / Outbox / Dedup Rule" sections.

### 3.3 Shared library integration

#### 3.3.1 `platform-gincommon`

v1.5.0. The engine runs `gincommon.ObservabilityMiddlewares(cfg)` (panic recovery, request ID, tracing, correlation, metrics, logging, then — innermost — the 30s request deadline from `Config.RequestTimeout`, so metrics and logs record the 503 the client sees), followed by this service's `NormalizeAuthErrors`; the `/api/v1` group adds `gincommon.ProtectedMiddlewares` (RequireAuth → ContextMiddleware), then `GUCBridgeMiddleware` and `RequireJSONContentType`. Also used: `gincommon.Config` (`ServiceName` from `APP_NAME`, `Domain = "iam"`, the resolved `Environment`, `BuildVersion`), `InitTracingWithConfig`, `NewSpanTracer`, `MetricsRegisterer`/`MetricsConstLabels`, `MetricsHandler` (served on its own `METRICS_PORT` listener), `NewShared*Vec`/`NewCounterVec`/`NewGauge`/`NewHistogramVec` (§11.2), `RequestContext`, `ErrorResponse`, `HeaderRequestID`, `Shutdown`. `ServiceName = "iam-org-membership"`. The service has **no gRPC server** — only Gin HTTP, identical to User Profile.

#### 3.3.2 `platform-pgcommon`

Usage is identical: `NewPool` + `ConfigFromEnv`, `PGBouncerMode` env-driven, `GUCProvider = GUCSetFromContext` (binds `app.tenant_id` **transaction-locally** — `set_config(…, is_local => true)` — on **every** checkout, reads included, so it can never persist on a pooled backend, RLS-6), writes in `RunInTxWithRetryOpts` (TxRunner, retries 40P01/40001) and reads in `RunInTx`, both GUC-bound (no bare session-scoped query path exists); no outbound HTTP call runs inside a transaction (rev 2.17 — the WFI-9/12 demotion gate moved before it), the SQLSTATE helpers listed in §3.1 plus `ConstraintName` for error mapping, `Pool.Health` (`/readyz`), `Pool.DrainAndClose` (shutdown), `migrate.Runner` (default 30s `lock_timeout` on the migration advisory lock), `pgmetrics.InitWithIdentity` (the shared metric identity), and `Config.Tracer = gincommon.NewSpanTracer(...)` for `db.query` spans on both pools. Slow-query warnings go through `Config.Logger` (`postgres.NewLoggerAdapter`) at `PG_SLOW_QUERY_THRESHOLD` (200ms).

**Routing publisher.** Unlike `iam-user-profile` (single-topic producer), this service publishes events on two topics:
- `iam.membership.events` — organization and membership lifecycle events
- `iam.tenant.events` — tenant-level events (`TenantCreated`, `TrialStarted`)

`internal/adapter/outbound/eventbus.RoutingPublisher` (HLD §9.2) is this service's **own local wrapper**, not a `platform-events` type — platform-events (v2.0.0, as before it) exposes `NewSNSPublisher` for a single topic only, so a two-topic producer has to wrap it locally. `RoutingPublisher` holds two pre-built `events.Publisher` fields (`membership`, `tenant`), not a generic topic-ARN map; `NewRoutingPublisher(membership, tenant events.Publisher)` wires them at composition-root time (`cmd/server/main.go`, with each lane built by `wiring.go`'s `buildTopicPublisher` + `buildTopicCodec`; `cmd/reconciler` only enqueues to the outbox and never publishes — its `outbox.Runner` exists for `PrunePublished` and carries `eventbus.NoopPublisher{}`). When a `SNS_TOPIC_*_ARN` is unset (dev/test) `buildTopicPublisher` returns the discarding `eventbus.NoopPublisher{}` for that lane; an envelope routed to a genuinely `nil` lane returns a descriptive error rather than being silently dropped. Routing is per-envelope via **`domain.TopicForEvent(env.Type)`** — an explicit switch keyed on the event **type**, not `Envelope.Source`: `EventTenantCreated`/`EventTrialStarted` route to the `tenant` publisher; every other type defaults to `membership`. `PublishBatch` groups envelopes by topic first so a same-topic batch still uses the underlying publisher's own batch API rather than falling back to one `Publish` call per envelope; a mixed batch **always publishes both lanes** and merges their failures into one `*events.BatchError` (rev 2.16 — the outbox runner marks every record not listed as failed as published, so returning on the first lane's error lost the other lane's events). This is the one meaningful difference from the User Profile wiring. (Delegation events no longer route from here — they are produced by `iam-delegation` on `iam.delegation.events`, ADR-0008 §10.)

#### 3.3.3 `platform-events`

v2.0.0. Outbox (`outbox.Enqueue`/`EnqueueOrdered`, `outbox.Runner`, `PrunePublished`, `ReprocessDeadLetters`), SQS consumer (`eventcfg` env loading, `WithDLQForwarding`, `GlueDecodeCodec`, `DLQPublisher`), inbox (`pkg/inbox` `Store.Process`/`Prune`) and envelope patterns all come from the library. This service is a **substantive consumer** of two topics at MVP, plus a third queue that is wired but inert:

- **`iam.tenant.events`** via queue `tenant-orgm-q` — subscribes to the tenant-lifecycle events produced by the Realm Provisioner (`TenantIdentityProvisioned` — the signup provisioning backstop, rev 2.33 —, `TenantRealmReady`, `TenantConverted`, `DirectPaidSignup`, `TrialExpired`, `TrialReactivated`, `TenantSuspended`, `TenantOffboarded`, `TenantReactivated{source=operator}` — new, resolves F1 of the RP↔O&M alignment review) to drive `tenants` state changes (realm-id/realm-type update, subscription-status transitions, tenant data-wipe, operator un-suspend). O&M never consumes its own `TenantCreated`/`TrialStarted` — produce/consume sets are disjoint (HLD §9.1.1 "No self-consumption").
- **`billing.events`** via queue `billing-orgm-q` — subscribes to the billing events produced by the Billing Service (`TenantPlanChanged`, `TenantPaymentPastDue`, `TenantSubscriptionCancelled`, `TenantReactivated`) to update `subscription_status` and `plan`. `feature_flags` (the override delta, §16 A18) is untouched by any of these — the effective set is derived at read time, not stored (T-9), and `planDefaults` is now sourced through the Catalog read-through cache (§2.1).
- **Catalog events** (`iam-catalog-events`, produced by `iam-catalog-admin`) via queue `catalog-orgm-q` — `DepartmentCatalogChanged` clears `om:departments`/`om:departments:stale`; `PlanCatalogChanged` clears `om:plans`/`om:plans:stale` and bumps `om:plans:gen:{plan}` (CACHE-11, rev 2.39) (`CatalogConsumer`). Cache invalidation only — never writes `tenants`. `SQS_CATALOG_ORGM_QUEUE_URL` is required in staging and production.

All queues follow the `<topic-short>-<consumer>-q` naming convention (HLD §9.1): topic-short drops the `iam.`/`.events` (`iam.tenant.events`→`tenant`, `billing.events`→`billing`) and the O&M consumer short-name is `orgm`. DLQs are `<queue>-dlq` with RedrivePolicy `maxReceiveCount=5`; the consumer itself forwards to the DLQ at receive 4 (`SQS_MAX_RECEIVE_COUNT`, §7.1). Idempotency via `processed_events` through platform-events' `pkg/inbox` (§9.2, IDEMP-2).

**`platform-events` v1.3.0 → v1.4.0 (§16 A67) — historical; the service now tracks v2.0.0 (rev 2.15).** At the time this service tracked the `v1.4.0` line, not `v1.3.0`. The bump matters for a real reason, not just picking up new features: **v1.3.1** (included in the v1.3.0→v1.4.0 range) fixed a bug where `OutboxRecord.Payload` (`[]byte`) was bound through pgx's `bytea` codec instead of its `json`/`jsonb` codec when `PGBouncerMode: true` — producing `invalid input syntax for type json` on **every** outbox write under that mode. This service runs `PGBouncerMode` **on** in production (§4, "fronted by PgBouncer in transaction-pooling mode"), so it met every precondition for the bug on v1.3.0, whether or not it was ever actually observed here. `OutboxRecord.Payload` is now `json.RawMessage` internally in the library; **`outbox.Enqueue`'s public signature is unchanged**, so this service needed no code change beyond the `go.mod` version bump. v1.4.0 additionally introduces `events.Codec`/`events.WithCodec`, which **is now adopted**: `internal/adapter/outbound/eventbus/glue_codec.go` implements `events.Codec` against AWS Glue Schema Registry (18-byte header; each produced schema's version UUID resolved once at startup by definition, §7.3.1; one `GlueCodec` per SNS topic since this service uses two registries — `iam-membership-events`, `iam-tenant-events` — unlike `iam-user-profile`'s single-registry setup), wired via `events.WithCodec(codec)` at publisher construction (`cmd/server/wiring.go`'s `buildTopicPublisher`). An unset `GLUE_REGISTRY_*_NAME` falls back to `events.NoopCodec{}` (plain JSON) on that topic. This service also uses the `WithIPAddress`/`WithUserAgent` envelope-field setters on every publish (§7.3, §7.4, §16 A69).

---
## 4. Data Model

Database: `org_membership` on the shared RDS PostgreSQL Multi-AZ instance (HLD §7.1). Fronted by PgBouncer in transaction-pooling mode. The pool is created with `pgcommon.NewPool(... PGBouncerMode: <PG_BOUNCER_MODE>, GUCProvider: pgcommon.GUCSetFromContext, MinConns: 0, MaxConns: 10–20 ...)`.

The schema below is the canonical LLD specification. Additions beyond the HLD §7.3 baseline are marked **(LLD addition)** with rationale.

> **Post-decomposition scope (ADR-0007 `01-hld-delta-decomposition.md`).** This is the **Org & Membership (Core)** service after four extractions. The catalog tables `plans`/`departments` now live in the **Catalog Service** (Document 2, `iam-lld-catalog-service.md`); the three `group_*_mappings` tables in the **Group Mapping Service** (Document 3, `iam-lld-group-mapping-service.md`); `tender_acl_entries` in the **Tender ACL Service** (Document 4, `iam-lld-tender-acl-service.md`); and `delegations` in the **Delegation Service** (ADR-0008 `02-hld-delta-delegation.md`, `iam-lld-delegation-service.md`). This §4 reproduces the **eight retained domain tables plus the `rls_violation_log` audit table** (§4.2); the DB foreign keys that used to point at the now-external `plans`/`departments` catalogs are replaced by an application-level check against a Catalog-sourced cache (`om:plans` / `om:departments`, ADR-0007 §4/§9), and `tenants.plan` remains bounded by the `tenant_plan` ENUM. A "Tables and invariants relocated by the decomposition" note at the end of §4 traces every dropped table and invariant family to its new owning service.

**Entity-relationship overview.**

`tenants` is the root entity — every other table in this service references it via `tenant_id` (except `processed_events`, a global consumer-idempotency ledger). `tenants.plan` is a `tenant_plan` ENUM value that resolves to one entitlement tier (workflow/tender limits, SSO, branding, `feature_set`) whose defaults feed `planDefaults`; the tier catalog itself (`plans`) is now **operator-managed in the Catalog Service** and read here through the `om:plans` cache (a Catalog-sourced read-through, ADR-0007 §4/§7) — quotas are **not** here (Usage & Metering owns metering, §16 A26), and the former DB FK `tenants.plan → plans.code` is gone, replaced by the ENUM bound plus an application-level validity check. `departments` is likewise a **global catalog owned by the Catalog Service**, read here through the `om:departments` cache; `tenant_departments` (retained, tenant-scoped) is the join table that activates a catalog department for a specific tenant, and its former DB FK to `departments` is replaced by an application-level check against `om:departments`. `tenant_memberships` expresses **that** a user belongs to a tenant and their lifecycle `status` — it carries no role data (§16 A14). `tenant_roles` expresses **which elevated** tenant-level role(s) a user holds (`tenant_owner`/`tenant_admin`/`tender_admin`) — a separate table, one row per grant, because a user may hold multiple simultaneously (HLD §5.6/§6.1/§6.3); `member` is **not** stored here — it is implied by an active `tenant_memberships` row and derived at read time (§16 A29, TR-7). `dept_memberships` expresses the user↔department↔role triple, scoped to a `(tenant_id, user_id, department_id)`. `dept_role_labels` is a per-tenant catalog of tenant-customisable display labels for the three department-role rungs (`dept_role`); despite its historical name (`tenant_roles`, before the rev 0.97 rename freed that name for the table just described), it has never held tenant-level roles. `pending_invitations` (§16 A11) is the **staging table for the two-step invite→accept flow** (HLD §7.3/§8.2.2): a tenant admin's invitation is a `pending` row here, not yet a `tenant_memberships` row — the row is materialised into a real membership only when the invited user completes Keycloak onboarding (acceptance arrives via the Event Consumer's synchronous I-3 call, EVT-2). `tenants.licensed_seats` (§16 A10) is the hard per-tenant seat cap, enforced transactionally (SEAT-1) against **active members plus pending invitations** (HLD §8.2.2's exact formula, now fully modeled — §16 A11 closed the "pending" half A10 left as a no-op) — this service's sole capacity-tracking mechanism; metered resource consumption (LLM tokens, API requests) lives entirely outside this service, in the Usage & Metering Service's own database (§16 A26).

```mermaid
erDiagram
    TENANTS ||--o{ TENANT_DEPARTMENTS : "activates"
    TENANTS ||--o{ TENANT_MEMBERSHIPS : "has members"
    TENANTS ||--o{ TENANT_ROLES : "grants roles"
    TENANT_MEMBERSHIPS ||--o{ TENANT_ROLES : "user's tenant-level roles (FK-enforced, §16 A31)"
    TENANTS ||--o{ DEPT_ROLE_LABELS : "labels dept roles"
    TENANTS ||--o{ PENDING_INVITATIONS : "has pending invitations (§16 A11)"
    TENANT_DEPARTMENTS ||--o{ DEPT_MEMBERSHIPS : "has memberships"
    TENANT_MEMBERSHIPS ||--o{ DEPT_MEMBERSHIPS : "user also in dept"
    %% tenants.plan is bounded by the tenant_plan ENUM and validated against the om:plans cache (Catalog Service, ADR-0007 §4); the plans catalog table itself is no longer in this DB.
    %% tenant_departments.department_id / dept_memberships.department_id reference the external departments catalog (Catalog Service), validated against the om:departments cache — no DB FK.
    %% processed_events is a global consumer-idempotency ledger — not tenant-scoped, no FK relationships (shown standalone below).

    TENANTS {
        uuid id PK
        text slug "UNIQUE; URL-safe; tenant-<slug> realm name"
        text name
        tenant_plan plan "ENUM: starter|pro|enterprise; no DB FK — bound by the ENUM + app-level check vs om:plans (ADR-0007 §4)"
        jsonb feature_flags "per-tenant override delta (§16 A18); merged with plan defaults at read time (override-wins-per-key)"
        subscription_status status "ENUM: trial|active|past_due|cancelled|suspended|trial_expired|offboarded"
        timestamptz trial_ends_at
        int trial_reactivation_count "§16 A57; one-time reactivation cap, CHECK 0..1 (TRIAL-5, T-14)"
        timestamptz subscription_started_at
        timestamptz cancelled_at "§16 A24; drives grace→suspend→offboard clock (§15.5); NOT set for an operator-sourced suspension (T-16)"
        suspension_source suspension_source "T-16, new — resolves RP-11; non-NULL iff status='suspended': billing_lapse | operator"
        timestamptz last_event_at "§16 A33; EVT-14 recency high-water mark for lifecycle events"
        timestamptz seats_last_event_at "BL-OQ-2 (000000); EVT-14 recency high-water for TenantSeatsChanged — independent of last_event_at"
        timestamptz plan_last_event_at "rev 2.62 (000011); EVT-14 recency high-water for the plan (TenantPlanChanged; plan of TenantConverted/DirectPaidSignup) — independent of last_event_at"
        tenant_plan trial_plan "rev 2.65 (000012); plan during the trial, recorded at conversion; restored by an RP-4 conversion revert"
        text realm_id "Keycloak realm name; 'trial' for trial tenants; UNIQUE among dedicated realms only (uq_tenants_realm_id_dedicated, T-6)"
        realm_type realm_type "ENUM: shared|dedicated (§16 A22); explicit strategy flag, not derived from realm_id"
        text keycloak_shard "realm-placement key (§16 A23, HLD §14.5); Realm-Provisioner projection, default 'shard-0'"
        int mfa_freshness_seconds "§16 A20; configurable MFA re-auth window, 60-900s, default 300"
        boolean local_accounts_enabled
        boolean realm_sync_pending "§16 A58; durable realm-config reconciliation marker (T-15); true until the RP realm PATCH confirms; converged by the realm-config-sync reconciler (§13.1)"
        text default_locale "BCP-47; tenant-wide fallback"
        int licensed_seats "hard seat cap; Billing projection (§16 A10, SEAT-4)"
        timestamptz ownerless_since "§16 A39; set when I-5 removes the last active owner (TM-12); NULL normally; cleared by O-7"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
        timestamptz deleted_at
    }

    TENANT_DEPARTMENTS {
        uuid tenant_id PK "FK -> tenants"
        uuid department_id PK "external catalog id; validated vs om:departments (no DB FK, ADR-0007 §4)"
        boolean is_active
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
    }

    TENANT_MEMBERSHIPS {
        uuid id PK
        uuid tenant_id "FK -> tenants; NOT NULL"
        uuid user_id "Keycloak sub; NOT NULL; UNIQUE(tenant_id,user_id) non-deleted only (uq_tm_active_user, TM-1/TM-11)"
        membership_status status "ENUM: active|suspended|left"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
        timestamptz deleted_at
    }

    TENANT_ROLES {
        uuid id PK
        uuid tenant_id "FK -> tenants; NOT NULL"
        uuid user_id "Keycloak sub; NOT NULL; multiple rows per user allowed"
        uuid tenant_membership_id "composite FK (id,tenant_id,user_id) -> tenant_memberships (§16 A31); grant cannot exist without membership"
        uuid role_id "Catalog role UUID (ADR-0009); UNIQUE(tenant_id,user_id,role_id) non-revoked only (uq_tenant_roles_user_role, TR-2; multi-role per user TR-1); member barred by chk_tr_role_id_not_nil"
        uuid granted_by "Keycloak sub of granting admin"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
        timestamptz deleted_at
    }

    DEPT_MEMBERSHIPS {
        uuid id PK
        uuid tenant_id "NOT NULL; FK anchor"
        uuid user_id "NOT NULL"
        uuid tenant_membership_id "composite FK (id,tenant_id,user_id) -> tenant_memberships (§16 A15/A28); pins user_id to the parent membership"
        uuid department_id "external catalog id; UNIQUE(tenant_id,user_id,department_id) non-deleted only (uq_dm_active_membership, DM-3); activation FK-enforced via tenant_departments, global validity vs om:departments"
        dept_role role_level "ENUM: preparator|reviewer|approver"
        uuid granted_by "assigning admin's sub (audit, §16 A32(e), DM-5); iam-system for JIT"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
        timestamptz deleted_at
    }

    DEPT_ROLE_LABELS {
        uuid id PK
        uuid tenant_id "FK -> tenants; NOT NULL"
        dept_role role_code "ENUM: preparator|reviewer|approver; UNIQUE(tenant_id,role_code) (uq_dept_role_labels, DRL-1)"
        text display_name "tenant-local label (presentation only)"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
    }

    PENDING_INVITATIONS {
        uuid id PK
        uuid tenant_id "FK -> tenants; NOT NULL"
        citext email "invited email; case-insensitive; UNIQUE(tenant_id,email) pending only (uq_pi_pending, PI-1)"
        text full_name
        uuid[] initial_tenant_roles "Catalog role UUID array (ADR-0009); elevated roles to grant on acceptance"
        jsonb initial_dept_mappings "[{department_id, level}]; applied on acceptance"
        uuid invited_by "Keycloak sub of inviting admin"
        uuid keycloak_user_id "set once Realm Provisioner creates the invited user; NULL until then"
        invitation_status status "ENUM: pending|accepted|expired|revoked (§16 A11)"
        timestamptz expires_at "single-use action-link expiry (7 days, HLD §8.2.2)"
        timestamptz accepted_at "set iff status=accepted"
        boolean kc_cleanup_pending "durable saga-compensation marker: KC user needs deleting (§16 A34, PI-9)"
        bigint record_version
        timestamptz created_at
        timestamptz updated_at
    }

    PROCESSED_EVENTS {
        text event_id PK "consumer-idempotency ledger; not tenant-scoped, no FK"
        text consumer PK
        timestamptz processed_at "8-day retention (PE-1: > 7-day SQS lifetime)"
    }
```

**Uniqueness constraints in the ERD.** Mermaid `erDiagram` has no native composite/partial-unique notation, so each entity's **domain uniqueness key** is annotated in the comment of its leading unique column above (e.g. `TENANT_MEMBERSHIPS.user_id` carries `UNIQUE(tenant_id,user_id) …`), naming the backing index and its invariant so the ERD and the §4.2 DDL stay traceable to one another. A crucial detail these annotations make explicit: on every soft-deletable table the constraint is a **partial** unique index (`WHERE deleted_at IS NULL`, or `WHERE status='pending'` for `pending_invitations`), **not** a plain table-level `UNIQUE`. This is deliberate and load-bearing — a full `UNIQUE(tenant_id, user_id)` would count a GDPR-soft-deleted (or terminal) row and so **block a user from ever rejoining** a tenant/department they previously left (the bug fixed in revs 0.17/0.18; TM-11 / DM-3 / PI-1). The config tables that carry no `deleted_at` (`dept_role_labels`, `tenant_departments`' composite PK) use ordinary full `UNIQUE` constraints, since they have no soft-delete/rejoin semantics to preserve.

### 4.1 Extensions and enums

```sql
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pgcrypto;   -- gen_random_uuid()

CREATE TYPE tenant_plan           AS ENUM ('starter', 'pro', 'enterprise');  -- retained: still the type (and, post-decomposition, the sole DB-level bound) of tenants.plan. The plans catalog table moved to the Catalog Service (ADR-0007 §4), so tenants.plan's former FK to plans(code) is gone; the ENUM keeps the value in-domain and an app-level check against om:plans confirms a live entitlement row exists (§4.2 tenants).
CREATE TYPE subscription_status   AS ENUM ('trial', 'active', 'past_due', 'cancelled', 'suspended', 'trial_expired', 'offboarded');  -- full trial+paid lifecycle; aligns with HLD §7.3 CHECK. 'offboarded' is terminal (Invariant PAID-1).
-- tenant_role ENUM dropped by migration 000015_tenant_roles_role_id (ADR-0009 Option C).
-- tenant_roles.role_id uuid NOT NULL (Catalog role UUID) replaces role_code.
-- Platform role names (tenant_owner, tenant_admin, tender_admin, member) are
-- defined as Go constants (domain.RoleTenantOwner etc.) and resolved from
-- the Catalog roles table via om:roles:{tenant_id} cache (RoleCatalogReader).
CREATE TYPE membership_status     AS ENUM ('active', 'suspended', 'left');
CREATE TYPE dept_role             AS ENUM ('preparator', 'reviewer', 'approver');
CREATE TYPE realm_type            AS ENUM ('shared', 'dedicated');  -- §16 A22, new: explicit strategy flag, matches HLD's keycloak_realm_strategy. Never derive shared/dedicated by string-matching realm_id.
CREATE TYPE invitation_status     AS ENUM ('pending', 'accepted', 'expired', 'revoked');  -- §16 A11, new: pending_invitations lifecycle; matches HLD §7.3's CHECK domain exactly, promoted to a native ENUM for consistency with every other fixed-choice column (same reasoning as A17).
CREATE TYPE suspension_source     AS ENUM ('billing_lapse', 'operator');  -- (new, T-16 — resolves RP-11) distinguishes the normal Billing-driven cancelled→suspended lapse from an operator-sourced administrative suspension (RP-14, §8.12 of the Realm Provisioner LLD) that can move active/trial straight to suspended, skipping the grace path.
```

**Enums removed by the decomposition.** Four ENUMs that only ever typed columns on extracted tables are **dropped from this service's schema** (originally migrations 000013–000016, now folded into `000000_initial_schema`, §4.4/§19.1) and now live with their owning service:

- `delegation_scope` (`'all' | 'department' | 'tender'`) and `delegation_status` (`'active' | 'ended' | 'cancelled'`) — used only by `delegations.scope` / `delegations.status`; moved to the **Delegation Service** LLD (ADR-0008 §2.1).
- `tender_acl_level` (`'view' | 'edit' | 'approve'`, §16 A17/A32(c)) — used only by `tender_acl_entries.access_level`; moved to the **Tender ACL Service** LLD.
- `branding_level` (`'none' | 'logo'`, §16 A19) — used only by `plans.custom_branding`; moved to the **Catalog Service** LLD.

`tenant_plan` is **retained** even though the `plans` table left, because `tenants.plan` (retained) is still typed by it (ADR-0007 §4). `dept_role` is **retained** — it typed columns on extracted tables (`group_dept_role_mappings.role_code`) but remains in use here (`dept_memberships.role_level`, `dept_role_labels.role_code`). `tenant_role` is **dropped by migration `000015_tenant_roles_role_id`** (ADR-0009 Option C, rev 2.78): `tenant_roles.role_code` and `pending_invitations.initial_tenant_roles[]` both migrated to `uuid` / `uuid[]` (Catalog role UUIDs), leaving no column typed by `tenant_role` in this schema; platform role name constants (`tenant_owner`, `tenant_admin`, `tender_admin`, `member`) are retained as Go domain constants, not as a Postgres ENUM.

**Invariant PAID-1 (`offboarded` is terminal).** `offboarded` is the terminal `subscription_status` (HLD §7.3, §8.10.7): once set, no transition out of it is permitted. The paid-subscription lifecycle is `active → past_due → cancelled → suspended → offboarded`, with reactivation (`TenantReactivated`) allowed only *before* offboarding (from `cancelled` or `suspended`); the trial lifecycle terminates at `trial_expired` → hard delete. Org & Membership is the single writer of `status` and **rejects (and audit-logs) any event or API call that would move a tenant off `offboarded`** — a returning customer must onboard as a new tenant, since the offboarded tenant's realm is deleted and its row PII-scrubbed. PAID-1 is additionally guarded at the schema level by `chk_offboarded_soft_deleted` (§4.2 `tenants`): `status = 'offboarded'` requires `deleted_at IS NOT NULL`, so an offboarded row can never appear un-deleted. The check is deliberately one-directional (`deleted_at` is also set on the `trial_expired` hard-delete path, so the converse is not asserted).

### 4.2 Tables

#### `tenants`

```sql
CREATE TABLE tenants (
  id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  slug                   text NOT NULL CHECK (slug <> ''),
  name                   text NOT NULL CHECK (name <> ''),
  plan                   tenant_plan NOT NULL DEFAULT 'starter',  -- bound by the tenant_plan ENUM; the former FK to plans(code) is removed (Catalog Service owns plans, ADR-0007 §4) — a live entitlement row is confirmed by an app-level check against om:plans, not a DB FK
  feature_flags          jsonb NOT NULL DEFAULT '{}',  -- (§16 A18, new) per-tenant override delta only — never plan defaults; see notes below
  status                 subscription_status NOT NULL DEFAULT 'trial',
  trial_ends_at          timestamptz,
  trial_reactivation_count int NOT NULL DEFAULT 0 CHECK (trial_reactivation_count BETWEEN 0 AND 1),  -- (§16 A57, new) one-time trial reactivation cap (HLD Invariant TRIAL-5); incremented on TrialReactivated (§15.4); schema-capped at 1 so a second reactivation can never persist even under a bug/race (T-14)
  subscription_started_at timestamptz,          -- NULL for trial tenants; set when paid access begins (= created_at for direct purchase, = now() for trial→active transition)
  cancelled_at           timestamptz,           -- (§16 A24, new) NULL until the paid-lapse `cancelled` transition; drives the whole grace→suspend→offboard clock (§15.5). NOT set for an operator-sourced suspension (T-16) — that path never enters the billing grace/retention clock.
  suspension_source      suspension_source,     -- (new, T-16 — resolves RP-11) non-NULL iff status='suspended': 'billing_lapse' (the normal cancelled→suspended path, cancelled_at also set) or 'operator' (RP-14 administrative suspension, may apply directly from active/trial, cancelled_at untouched). Cleared to NULL by TenantReactivated alongside cancelled_at.
  last_event_at          timestamptz,           -- (§16 A33) CloudEvents `time` of the most recent lifecycle event applied; EVT-14 recency watermark for all events EXCEPT TenantSeatsChanged. NULL until first lifecycle event lands. NOT bumped by API writes.
  seats_last_event_at    timestamptz,           -- (BL-OQ-2, 000000) Separate EVT-14 recency watermark for TenantSeatsChanged only. Independent of last_event_at so a seat-change cannot advance the lifecycle guard and block a subsequent TenantConverted. NULL until first TenantSeatsChanged lands.
  plan_last_event_at     timestamptz,           -- (rev 2.62, 000011) Separate EVT-14 recency watermark for the plan: TenantPlanChanged is guarded by it alone, and TenantConverted/DirectPaidSignup apply their plan only when newer than it (advancing it when they do). Independent of last_event_at so a Billing plan change cannot make an earlier-stamped lifecycle event (e.g. an RP-4 TrialReactivated) stale. NULL until the first plan-setting event.
  trial_plan             tenant_plan,           -- (rev 2.65, 000012) The plan the tenant had during its trial. Set from plan by the TenantConverted/DirectPaidSignup projection when it converts a 'trial'/'trial_expired' tenant (unchanged otherwise); restored as plan by TrialReactivated(reason=conversion_revert). NULL = not recorded: the revert keeps the current plan and logs a warning, never a synthetic fallback.
  realm_id               text NOT NULL DEFAULT 'trial' CHECK (realm_id <> ''),  -- 'trial' for shared realm; dedicated realm name after provisioning
  realm_type             realm_type NOT NULL DEFAULT 'shared',  -- (§16 A22, new) explicit strategy flag, matches HLD's keycloak_realm_strategy; the authoritative field for shared-vs-dedicated branching — realm_id is a display/connection name only, never compared against a literal
  keycloak_shard         text NOT NULL DEFAULT 'shard-0' CHECK (keycloak_shard <> ''),  -- (§16 A23, new) realm-placement key for the HLD §14.5 Phase-3 sharding plan; a Realm-Provisioner-owned projection (T-12) — O&M stores it, never assigns it. Reserved from MVP (default 'shard-0') so adding shard-1 later is deployment+config, not a schema migration (HLD §7.3/§14.5)
  mfa_freshness_seconds  int NOT NULL DEFAULT 300 CHECK (mfa_freshness_seconds BETWEEN 60 AND 900),  -- (§16 A20, new) per-tenant Approver re-auth freshness window, HLD §5.1/§6.5
  local_accounts_enabled boolean NOT NULL DEFAULT true,
  realm_sync_pending     boolean NOT NULL DEFAULT false,  -- (§16 A58, new) durable reconciliation marker (T-15): true = a realm-affecting setting (`local_accounts_enabled`) is committed in this row but the synchronous Realm-Provisioner call (`PATCH /api/v1/internal/tenants/:id/realm-config` — F8, RP LLD v0.22 versioning) has NOT yet confirmed. Set when the inline P-2 call fails (endpoint then returns 202, not 200); the `realm-config-sync` reconciler (§13.1) converges it via the idempotent `PatchRealmConfig` and clears it once Keycloak matches. Directly mirrors `pending_invitations.kc_cleanup_pending` (§16 A34/PI-9).
  default_locale         text NOT NULL DEFAULT 'en-US',   -- BCP-47; service-layer validated
  licensed_seats         int NOT NULL DEFAULT 10 CHECK (licensed_seats > 0),  -- (§16 A10, new) paid-seat hard cap; a Billing projection (SEAT-4) — trial uses a configurable allowance; matches HLD §6.6 exactly
  ownerless_since        timestamptz,           -- (§16 A39, new) durable escalation marker (T-13): set when the identity-layer deletion path (I-5) removes a tenant's last active tenant_owner (TM-8 can't refuse — the Keycloak identity is already gone); NULL in the normal case; cleared when a platform_operator reassigns ownership (O-7). Drives the ownerless-tenant alert.
  record_version         bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now(),
  deleted_at             timestamptz,
  CONSTRAINT uq_tenants_slug            UNIQUE (slug),
  -- NOTE (ADR-0007 §4): the former `fk_tenants_plan FOREIGN KEY (plan) REFERENCES plans(code)` is REMOVED —
  -- the `plans` catalog now lives in the Catalog Service, so a cross-service DB FK is no longer possible. The
  -- value is still bounded by the `tenant_plan` ENUM, and an application-level check against the `om:plans`
  -- cache (Catalog-sourced read-through) confirms a matching live entitlement row exists at write time (PLAN-1
  -- now enforced by Catalog + this app check, not a DB FK).

  CONSTRAINT chk_trial_ends_at_required CHECK (status NOT IN ('trial','trial_expired') OR trial_ends_at IS NOT NULL),  -- both trial states carry the expiry timestamp; reactivation and grace/cleanup are driven off trial_ends_at
  CONSTRAINT chk_subscription_started_required CHECK (status IN ('trial','trial_expired','suspended') OR subscription_started_at IS NOT NULL),  -- paid states require a paid-start timestamp; BOTH trial states (incl. a never-converted expired trial) never had paid access, so subscription_started_at is legitimately NULL. 'suspended' is ALSO exempt (T-16, new — resolves RP-11): an operator-sourced suspension can land directly on a never-converted trial tenant, which must keep subscription_started_at NULL; a billing-lapse suspension already has it set from its prior active/cancelled status, so relaxing this to a one-directional exemption is harmless there.
  CONSTRAINT chk_offboarded_soft_deleted        CHECK (status <> 'offboarded' OR deleted_at IS NOT NULL),  -- Invariant PAID-1: an 'offboarded' tenant is always soft-deleted. One-directional by design: deleted_at is also set on the trial_expired hard-delete path, so the converse (deleted_at ⇒ offboarded) is intentionally NOT asserted.
  CONSTRAINT chk_cancelled_at_required  CHECK (
    CASE status
      WHEN 'cancelled'  THEN cancelled_at IS NOT NULL
      WHEN 'offboarded' THEN cancelled_at IS NOT NULL
      WHEN 'suspended'  THEN (suspension_source <> 'billing_lapse' OR cancelled_at IS NOT NULL)
      ELSE cancelled_at IS NULL
    END
  ),  -- (§16 A24; CASE form new, T-16 — resolves RP-11) cancelled_at is required for 'cancelled'/'offboarded' always, and for 'suspended' only on the billing_lapse path (it drives the grace→suspend→offboard clock, §15.5); an operator-sourced suspension (suspension_source='operator') is deliberately NOT required to carry it — and must not be auto-stamped with one — so it never enters that billing clock. Every other status forces it NULL, same as the original two-directional check.
  CONSTRAINT chk_suspension_source_required CHECK ((status = 'suspended') = (suspension_source IS NOT NULL))  -- (new, T-16 — resolves RP-11) biconditional, same lockstep discipline as chk_cancelled_at_required's original form: TenantSuspended sets it, TenantReactivated clears it back to NULL alongside cancelled_at.
);

CREATE INDEX idx_tenants_status      ON tenants (status)        WHERE deleted_at IS NULL;
CREATE INDEX idx_tenants_trial_end   ON tenants (trial_ends_at)  WHERE status = 'trial';
-- Enforces T-6: dedicated realm names are globally unique; the shared realm is excluded.
-- This unique partial index also serves realm_id equality lookups, so no separate non-unique
-- index on realm_id is needed (a plain idx_tenants_realm_id would be redundant with this one).
-- Predicate is realm_type = 'dedicated' (§16 A22) — NOT realm_id <> 'trial': the constraint's
-- correctness must not depend on 'trial' being the literal shared-realm name.
CREATE UNIQUE INDEX uq_tenants_realm_id_dedicated ON tenants (realm_id) WHERE realm_type = 'dedicated';
-- (§16 A39) Small partial index over the escalation set only, so the ownerless-tenant alert scan (§11.2) and
-- the operator "which tenants need an owner" query are index-only over the handful of rows in the state.
CREATE INDEX idx_tenants_ownerless ON tenants (ownerless_since) WHERE ownerless_since IS NOT NULL;
-- (§16 A58) Small partial index over the un-synced set only, so the realm-config-sync reconciler's sweep (§13.1, T-15)
-- and the iam_org_membership_realm_sync_pending gauge scan (§11.2) are index-only over the handful of rows awaiting realm convergence.
-- Mirrors the idx_pending_invitations_kc_cleanup pattern serving the invitation-kc-cleanup reconciler (A34/PI-9).
CREATE INDEX idx_tenants_realm_sync_pending ON tenants (updated_at) WHERE realm_sync_pending;

CREATE TRIGGER trg_touch_tenants
BEFORE UPDATE ON tenants
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION touch_row();

CREATE FUNCTION prevent_slug_change()
RETURNS trigger AS $$
BEGIN
  IF OLD.slug <> NEW.slug THEN
    RAISE EXCEPTION 'tenant slug is immutable (old: %, attempted: %)', OLD.slug, NEW.slug;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_tenant_slug_immutable
BEFORE UPDATE OF slug ON tenants
FOR EACH ROW
EXECUTE FUNCTION prevent_slug_change();
```

**Notes:**

- `slug` is the URL-safe identifier used to name the Keycloak realm (`tenant-<slug>`). It is immutable after first use — changing it would break existing realm references and SSO configuration. Enforced at three layers: (1) DB-level `CHECK (slug <> '')` guards against empty string; (2) service-layer regex `^[a-z0-9][a-z0-9-]{2,62}[a-z0-9]$` (3–64 chars, lowercase alphanumeric + hyphens, no leading/trailing hyphens) validated in the handler before any DB write, returning `400 invalid_slug` on violation; (3) `trg_tenant_slug_immutable` trigger raises a hard exception on any `UPDATE` that changes `slug` — catches accidental admin updates, bad migrations, and direct SQL modifications that bypass the service layer. The error message includes both the old and attempted value for diagnostics.
- **`plan` — DB FK removed, ENUM + app-level check retained (ADR-0007 §4).** `plan` was previously constrained by both the `tenant_plan` ENUM *and* the DB FK `fk_tenants_plan FOREIGN KEY (plan) REFERENCES plans(code)` (§16 A19). Because the `plans` catalog is now owned by the **Catalog Service** (Document 2), a same-database FK is no longer possible. The value remains bounded by the `tenant_plan` ENUM (`starter|pro|enterprise`), and PLAN-1's "resolves to a real entitlement row" guarantee is now an **application-level check against the `om:plans` cache** — a Catalog-sourced read-through (600 s TTL, last-known-good fallback, ADR-0007 §7/§11) — performed on the write paths that set `plan` (tenant creation, `TenantConverted`/`TenantPlanChanged`). `planDefaults(plan)` reads the same `om:plans` snapshot (see `feature_flags` below). Operator management of the plan catalog itself (the former O-1/O-2/O-3 routes) moved to the Catalog Service.
- `realm_id` stores the actual Keycloak realm name for every tenant — no NULL special-casing. Trial tenants default to `'trial'` (the shared realm); dedicated realms use their provisioned name (e.g. `acme-realm`). `NOT NULL DEFAULT 'trial'` means every tenant always authenticates against a known realm. The application reads `tenant.RealmID` directly with no nil-guard. **`realm_id` is a display/connection-string value only** — see `realm_type` immediately below for the field that actually drives shared-vs-dedicated branching.
- **`realm_type` (§16 A22, new — closes a real gap).** Prior to this revision, this LLD had no explicit shared-vs-dedicated flag at all — every place that needed to know "is this tenant on the shared trial realm or a dedicated one" (the `uq_tenants_realm_id_dedicated` uniqueness constraint, T-2, T-6, application code) derived it by string-comparing `realm_id` against the literal `'trial'`. The HLD's own `tenants` DDL (§7.3) deliberately keeps these as **two separate columns** — `keycloak_realm` (the name) and `keycloak_realm_strategy` (`'shared'`/`'dedicated'`, an explicit enum) — precisely so behavior never depends on a magic string matching the shared realm's current name. Added `realm_type realm_type NOT NULL DEFAULT 'shared'` (named to match this LLD's existing `realm_id` naming style, dropping the `keycloak_` prefix the HLD uses; same semantics and same two values as `keycloak_realm_strategy`). **This is now the sole authoritative field for shared/dedicated branching** — `uq_tenants_realm_id_dedicated`'s predicate, T-2, and T-6 are all rewritten against `realm_type`, not `realm_id`'s value. The partial index `WHERE realm_type = 'dedicated'` covers the AuthZ Enrichment lookup for paid tenants; shared-realm lookups (`WHERE realm_type = 'shared'`) are a seq scan on a small filtered set and do not need a separate index (same reasoning `realm_id`'s old predicate already established, just on the correct column now). Deliberately **no** `CHECK` coupling `realm_type = 'shared'` to a specific `realm_id` value — that would just relocate the same fragility into a constraint instead of removing it; the two columns are independent by design, even though today's actual data happens to have exactly one shared-realm name.
- **`keycloak_shard` (§16 A23, new — closes the sibling gap A22 flagged).** The HLD's own `tenants` DDL (§7.3) carries `keycloak_shard text NOT NULL DEFAULT 'shard-0'` **from MVP**, and HLD §14.5 (Keycloak Scaling Strategy) explains why: a Phase-3 plan splits dedicated realms across multiple Keycloak clusters ("shards") once the paid-tenant count nears ~1,500–2,000, and recording each tenant's placement from day one means "adding shard-1 later is a deployment-plus-config change, **not** a schema migration." This LLD (A22) carried the `realm_type` half forward but never this one. Added `keycloak_shard text NOT NULL DEFAULT 'shard-0'` matching the HLD exactly (new **T-12**). It is a **Realm-Provisioner-owned projection**, exactly like `realm_id`/`realm_type`: O&M **stores** the placement but never **chooses** it — the Realm Provisioner sets it when it provisions a dedicated realm (via `I-2`/`TenantRealmReady`, alongside `realm_id` and `realm_type='dedicated'`). At MVP every tenant is on the single `'shard-0'` (the column reserves the slot; there is **no shard-selection or shard-routing logic in O&M** — that is Realm Provisioner's, and Phase-3). Trial/shared-realm tenants keep the `'shard-0'` default and it is inert for them (sharding applies to dedicated realms). Single-step additive migration (constant `DEFAULT`, §19.2 exception — same shape as `licensed_seats`/`feature_flags`/`mfa_freshness_seconds`; **no backfill**, since `'shard-0'` is correct for every existing row at MVP's single-shard scale, unlike `realm_type` whose backfill had to distinguish dedicated tenants).
- `default_locale` is the tenant-wide fallback locale used when a user-specific locale is unavailable. User Profile is the source of truth for `users.locale`; Org & Membership is the source of truth for `tenants.default_locale`. The LLD §5.4 endpoint `GET /api/v1/internal/tenants/:id/locale` exposes it for downstream consumers (e.g. the LLM service, HLD §10.2).
- **`default_currency` is deliberately NOT stored here — it is Billing-owned (§16 A32(b), rev 1.28).** The HLD's §7.3 `tenants` DDL sketch places `default_currency` beside `default_locale`, but this LLD **omits** it: currency is a **pricing/billing** attribute, and the HLD's own boundary assigns pricing to the Billing domain — "Plan PRICE and discount terms live in the Billing domain (§10.7), never [in IAM]" (HLD §7.3 `plans` note / §10.7). Storing a tenant currency in O&M would duplicate billing-owned state O&M neither sets nor consumes (nothing in O&M's flows reads currency — `default_locale` drives the LLM prompt, but no O&M path prices anything). This is the same federated-ownership posture as metered quotas (§16 A26/A30): config lives with the domain that owns it. `default_locale` stays because O&M genuinely owns and serves it (T-3); `default_currency` does not, so it is left to Billing — a deliberate divergence from the HLD's literal column placement, aligned with the HLD's own stated pricing-ownership boundary. If a currency value is ever needed for display in an O&M-served view, it is read from Billing, not stored here.
- **`mfa_freshness_seconds` (§16 A20, new — closes a real gap).** This LLD had **no MFA modeling at all** prior to this revision — the §2 glossary line "Credentials, password policy, MFA, JWT issuance → Keycloak" was read (incorrectly) as "MFA is entirely out of scope for Org & Membership," but the HLD's own `tenants` DDL (§7.3) and §5.1/§6.5 are explicit that the **re-auth freshness window is a per-tenant setting Org & Membership owns and stores** — Keycloak only *enforces* MFA; it doesn't decide how fresh a re-auth must be. Approver-gated actions (tender-section approval, HLD §8.5) require the caller to have completed MFA within this window; AuthZ Enrichment reads the tenant's configured value and passes it as Keycloak's `max_age` parameter on the `prompt=login` re-auth check (HLD §5.1/§11.3). `int NOT NULL DEFAULT 300 CHECK (BETWEEN 60 AND 900)` matches the HLD's DDL exactly. **Propagation is simpler than `local_accounts_enabled`'s**: this value is never pushed into Keycloak's realm configuration — it's read fresh on every approval-gated request (via I-8, §6.2 below), so a `PATCH` (P-2) takes effect on the **next** request with no realm mutation, no synchronous Realm-Provisioner call, and no reconciliation-queue risk. `tenant_owner`-only (matches `local_accounts_enabled`'s AUTH level); every change writes a `TenantSettingChanged` audit entry, no bus event.
- **Delegation settings moved to the Delegation Service (ADR-0008 §2.1).** The columns `delegation_max_duration_days` and `delegation_review_window_days` (both §16 A71) are **no longer on `tenants`** — the entire delegation subsystem was extracted, and its per-tenant caps/review-window defaults now live in the Delegation Service's own `delegation_tenant_settings` table. DEL-13/DEL-14 (and the P-19 window-length checks that read these values) are Delegation Service invariants; O&M no longer stores or serves them.
- `local_accounts_enabled` controls whether the `tenant-{slug}` Keycloak realm allows local email+password accounts. When set to `false`, only SSO-federated login is permitted. A change must reach the Realm Provisioner so it can mutate the realm; per the resolved HLD decision (HLD §5.2, §17; §16 A7) O&M persists the new value and then **synchronously** calls the Realm Provisioner's `PATCH /api/v1/internal/tenants/:id/realm-config` endpoint (F8, RP LLD v0.22 versioning). If the realm mutation succeeds, the endpoint returns **`200 OK`**. If the realm mutation fails after the O&M commit, the row is marked **`realm_sync_pending`** (§16 A58, T-15) and the endpoint returns **`202 Accepted`**; the `realm-config-sync` reconciler (§13.1) retries the idempotent `PATCH` until the realm converges, so the stored setting and the realm never silently diverge. **O&M remains the source of truth, while Keycloak is a converging projection.** No bus event is used (`TenantUpdated` was removed in rev 0.3); every change writes a `config.tenant_setting.changed` AL-5 entry into `pending_audit_entries` in the update's transaction (rev 2.50; a no-op PATCH that leaves `record_version` unchanged, TRG-3, writes none).

  **Write ordering — Option A (local-first, commit-then-call).** The setting is committed to the O&M database **first**, then the synchronous Realm-Provisioner call is made in the same request handler. On success the endpoint returns `200`. On failure the committed row is marked `realm_sync_pending` (a reconciliation-queue entry) and a background reconciler retries the idempotent `PATCH /api/v1/internal/tenants/:id/realm-config` until Keycloak matches; the endpoint returns `202 Accepted` (pending) rather than a bare `200`, so the caller knows the realm mutation is not yet confirmed. Option A is chosen over Option B (call-RP-first, then commit) for operability: O&M's row is the single source of truth and the realm **converges** to it, versus Option B where a post-RP commit failure would leave Keycloak mutated but the DB stale. The one caveat of Option A is a brief exposure window on the *security-tightening* direction (`local_accounts_enabled` → `false`) if the RP call fails — the DB says "local disabled" while Keycloak still permits local login until reconciliation lands. Because enforcement ultimately lives in Keycloak, the reconciler **prioritises un-applied disabling changes** to keep that window minimal, and alerts if a `realm_sync_pending` row is not cleared within its SLO. (This is an implementation-level ordering choice; the HLD §5.2 contract is satisfied by either ordering.)
- `chk_trial_ends_at_required` — DB-level consistency guard: **both trial states (`trial` and `trial_expired`) must carry a non-null `trial_ends_at`**. `trial_expired` is *derived* from the expiry timestamp, and both the reactivation path and the grace-period/cleanup cron read `trial_ends_at`, so a `trial_expired` row with a NULL expiry would be logically impossible. The service layer enforces this too (returns `400 trial_ends_at_required` if omitted on tenant creation with `plan = 'trial'`), but the constraint closes the gap for direct writes and future migrations. Paid statuses may leave `trial_ends_at` NULL (direct purchase) or retain it (trial-converted, for audit).
- `chk_subscription_started_required` — any tenant in a **paid** status (`active`, `past_due`, `cancelled`, `suspended`, `offboarded`) must have a non-null `subscription_started_at`. **Both trial states — `trial` and `trial_expired` — are exempt**, because a never-converted trial (including one that has expired without ever converting) never had paid access and legitimately carries `subscription_started_at IS NULL`. This covers both paid-acquisition paths: direct-purchase tenants set `subscription_started_at = created_at` at INSERT time; trial-converted tenants set it to `now()` in the same `RunInTx` that flips `status`. Together the two constraints enforce the full lifecycle invariant:

  | `status` | `trial_ends_at` | `subscription_started_at` | Valid? |
  |----------|-----------------|--------------------------|--------|
  | `trial` | NOT NULL | NULL | ✓ |
  | `trial_expired` | NOT NULL | NULL | ✓ (never converted → never had paid access) |
  | `active` / `past_due` / `cancelled` / `suspended` / `offboarded` (direct purchase) | NULL | NOT NULL (`= created_at`) | ✓ |
  | `active` / `past_due` / `cancelled` / `suspended` / `offboarded` (trial converted) | NOT NULL | NOT NULL | ✓ |
  | `trial` / `trial_expired` | NULL | any | ✗ (`chk_trial_ends_at_required`) |
  | `active` | any | NULL | ✗ (`chk_subscription_started_required`) |

  `subscription_started_at` answers "when did paid access begin?" unambiguously for every tenant regardless of acquisition path. The constraint is the DB-level safety net; the service layer enforces it before the INSERT/UPDATE reaches the DB.
- **`cancelled_at` (§16 A24, new — closes a real internal-consistency bug, not just an HLD gap).** §15.5's paid-lapse narrative (`cancelled → suspended → offboarded`) already referenced `cancelled_at` extensively — "`cancelled_at` set (it drives the whole grace → suspend → offboard clock)", "retention window elapsed (default 90 days from `cancelled_at`)", "on `TenantSubscriptionCancelled` it sets `cancelled_at`... on `TenantReactivated`... it clears `cancelled_at`" — but the column was never actually added to this `CREATE TABLE`, the ERD, or any invariant. That prose described a design that could not run: nothing in the schema held the value everything downstream of it assumed existed. Added `cancelled_at timestamptz` (nullable — most tenants never cancel) plus `chk_cancelled_at_required`, a **two-directional** check (`(status IN ('cancelled','suspended','offboarded')) = (cancelled_at IS NOT NULL)`) — unlike `chk_trial_ends_at_required`/`chk_subscription_started_required` above, which are deliberately one-directional to allow audit-retention of a stale value after a status transition, `cancelled_at` is explicitly **set and cleared in lockstep with `status`** by the `TenantSubscriptionCancelled`/`TenantReactivated` handlers (§7.1, §15.5), so the two columns are never expected to disagree, even momentarily — a full equivalence check is the correct, tighter guard here. New invariant **T-11**.

  | `status` | `cancelled_at` | Valid? |
  |----------|----------------|--------|
  | `trial` / `trial_expired` / `active` / `past_due` | NULL | ✓ |
  | `cancelled` / `suspended` / `offboarded` | NOT NULL | ✓ |
  | `trial` / `trial_expired` / `active` / `past_due` | NOT NULL | ✗ (`chk_cancelled_at_required`) |
  | `cancelled` / `suspended` / `offboarded` | NULL | ✗ (`chk_cancelled_at_required`) |

  Once a tenant reaches `offboarded`, `cancelled_at` is **retained** (not scrubbed) for audit, matching `subscription_started_at`'s precedent in the same terminal state — it is not PII.
- `record_version` — optimistic-lock token; bumped by the `touch_row` trigger (§4.5).
- `deleted_at` soft-delete for GDPR tenant wipe. A deleted tenant's rows survive for audit FK integrity (§15); child rows are cascade-deleted by the GDPR cleanup job.
- **`licensed_seats` (§16 A10, new — closes the gap flagged in rev 0.74).** The hard per-tenant seat cap, exactly as specified in HLD §6.6/§8.2.2/§5.6: `int NOT NULL DEFAULT 10` (trial allowance; paid tenants get their purchased count). It is a **Billing projection**, not data O&M originates — Billing owns the number, O&M only stores and enforces against it (SEAT-4, §9.5). **Migration is a single additive step**, not the two-step `NOT NULL` dance in MIG-8/§19.2: because the column has a **constant** `DEFAULT 10`, Postgres 11+ stores the default as catalog metadata rather than rewriting every existing row, so `ALTER TABLE tenants ADD COLUMN licensed_seats int NOT NULL DEFAULT 10 CHECK (licensed_seats > 0)` is a zero-downtime, lock-light single migration (no separate "add nullable → backfill → constrain" sequence is needed here, unlike the general `NOT NULL`-without-a-constant-default case §19.2 describes). **Cap formula — now complete (§16 A11, rev 1.08):** the HLD's exact cap formula is "active users **plus pending invitations**" (HLD §8.2.2). When `licensed_seats` first landed (A10, rev 0.86), this LLD had no `pending_invitations` table, so SEAT-1 checked active count only and the "pending" term was a hardcoded `0` — flagged then as its own follow-up rather than silently narrowing A10's scope. A11 (rev 1.08) closes that follow-up: the `pending_invitations` staging table (§4.2) and the two-step invite→accept flow (§8.10) are now modeled, and SEAT-1 counts `active tenant_memberships + pending_invitations(status='pending' AND expires_at > now())` — the HLD formula in full (PI-3).
- **`feature_flags` (§16 A18, new — retained at O&M, ADR-0007 §4.1).** Closes a real gap: the HLD's own `tenants` DDL (§7.3) carries `feature_flags jsonb NOT NULL DEFAULT '{}'` — "per-tenant feature overrides" — specifically so an Enterprise customer can get a custom entitlement (e.g. SSO, extra token quota, custom branding) **without changing plan tier**, per HLD §6.6 ("Per-tenant overrides for custom (typically Enterprise) deals live in `tenants.feature_flags`"). **This column stays on `tenants` and is NOT relocated by the decomposition** — the decomposition moved the plan-tier *baseline* (`plans`) to the Catalog Service, but the per-tenant *override delta* is O&M's own state (ADR-0007 §4.1); "`tenant_feature_flags`" in the ADR's shorthand names the override-delta *concept*, not a new physical table to build. **This column stores only the override delta, never the merged/effective set** — e.g. `{"sso_enabled": true}` on an otherwise-Starter tenant. The **effective** flags returned to callers (I-8's `feature_flags` field, and the `x-feature-flags` header AuthZ Enrichment injects per HLD §5.4) are computed at read time as `effective = planDefaults(plan) ⊕ tenants.feature_flags` (**override-wins-per-key**) — where `planDefaults(plan)` now reads the tier's entitlements from the **`om:plans` cache**, a Catalog-sourced read-through (ADR-0007 §4/§7; the local `plans` `SELECT` it used to be became a cached read-through when the `plans` catalog moved to the Catalog Service — **only the data source changed; the merge rule is preserved exactly**, PLAN-6). The effective set is **never written back** into the `feature_flags` column itself, so an override survives a plan change untouched (T-9). Written only via the operator endpoint **O-4** `PATCH /api/v1/operator/tenants/:id/feature-flags` (§5.4) — `platform_operator` only, full-replacement of the override delta, matching this LLD's established full-replacement convention (P-15/P-17/P-28). The allow-list also covers `require_mfa_all_users` (§16 A20/A21) — the HLD's Enterprise-tier "can mandate all users" MFA capability (HLD §6.6) is modeled as a `feature_flags` key rather than a dedicated column, consistent with how the HLD itself has no dedicated schema column for it either; **storing** the flag is covered by O-4, but **enforcing** it (bulk `requires-mfa` realm-role fan-out for every existing member) is flagged as open (A21), not implemented.

- **`ownerless_since` (§16 A39, new — closes the G1 architecture-review gap).** TM-8 keeps every active tenant with ≥1 active `tenant_owner`, but that guard is enforced by **refusing** the mutation (`422 last_owner_removal`) — which only works when a human actor is on the request and can choose otherwise (admin removal P-8, suspend P-7, revoke P-28). The **identity-layer deletion path** (`I-5`, driven by a Keycloak `USER_DELETE` webhook, §15.2.2) is different: by the time O&M runs, the Keycloak identity is **already hard-deleted upstream**, so refusing is not an option — a `422` there would leave an `active` `tenant_owner` row for a `sub` that can no longer authenticate (a *ghost owner*, and O&M/Keycloak diverge with no reconciler). So on that path O&M **completes** the soft-delete and, if it just removed the tenant's last active owner, records `ownerless_since = now()` in the **same** `RunInTx` (TM-12) — a durable marker (never a silent orphan) that pages `platform_operator` (`iam_org_membership_tenant_ownerless` gauge + alert, §11.2) and is cleared when the operator reassigns ownership via **O-7** (`POST /api/v1/operator/tenants/:id/reassign-owner`, §5.4). Nullable, O&M-originated (not a Billing/Realm projection), and expected to be NULL for essentially every tenant — it exists only for the rare last-owner-deleted-in-Keycloak case. Single-step additive migration (nullable, no default, no backfill; §19.3).

**Tenant invariants:**

| # | Invariant |
|---|-----------|
| T-1 | `slug` is unique and immutable after creation (`uq_tenants_slug` + `trg_tenant_slug_immutable`). |
| T-2 | Every tenant always authenticates against a known realm. `realm_id` is never NULL or empty (`NOT NULL`, `CHECK (realm_id <> '')`); trial tenants default to `'trial'` (the shared realm), paid tenants get a dedicated provisioned realm name. Which case applies is determined by `realm_type` (§16 A22, T-6) — never by comparing `realm_id`'s value. |
| T-3 | `users.locale` is owned by User Profile. `tenants.default_locale` is owned by Org & Membership. Neither service writes the other's column. **Tenant currency is *not* an O&M column** — unlike the HLD's §7.3 sketch (which put `default_currency` on `tenants`), this LLD leaves currency to the **Billing** domain (pricing ownership, HLD §10.7; §16 A32(b)); O&M stores and serves `default_locale` only. |
| T-4 | Both trial states (`trial`, `trial_expired`) must carry `trial_ends_at IS NOT NULL` (`chk_trial_ends_at_required`) — `trial_expired` is derived from the expiry timestamp and the reactivation/grace/cleanup logic depends on it. |
| T-5 | Paid-status tenants (`active`/`past_due`/`cancelled`/`suspended`/`offboarded`) must have `subscription_started_at IS NOT NULL` (`chk_subscription_started_required`); both trial states (`trial`, `trial_expired`) are exempt — a never-converted trial has no paid-start. Set to `created_at` for direct-purchase tenants; set to `now()` for trial→active transitions. |
| T-6 | Dedicated realm names are globally unique. Enforced by the partial unique index `uq_tenants_realm_id_dedicated` (`CREATE UNIQUE INDEX uq_tenants_realm_id_dedicated ON tenants (realm_id) WHERE realm_type = 'dedicated'`, §4.2 / §16 A22) — driven by the explicit `realm_type` flag, not a string comparison against `realm_id`'s value; the shared realm is excluded regardless of what its `realm_id` happens to be named. **The predicate is `realm_type = 'dedicated'` only — it deliberately does NOT add `AND deleted_at IS NULL`, unlike the soft-delete-scoped partial indexes elsewhere** (`uq_tm_active_user`/`uq_dm_active_membership`, which drop `deleted_at IS NULL` specifically to let a user **rejoin** after a wipe). Tenant identity has no such rejoin: `uq_tenants_slug` is likewise a **full** `UNIQUE` with no `deleted_at` predicate, and a dedicated `realm_id` is slug-derived, so the two are consistent. Keeping soft-deleted rows *inside* the uniqueness scope is intentional — a soft-deleted-but-not-yet-hard-deleted tenant's Keycloak realm may still exist until the §15.5 offboarding / GDPR cleanup tears it down (T-7), so its `realm_id` must remain **reserved** during that window; releasing it early (as `AND deleted_at IS NULL` would) could let a new dedicated tenant claim a realm name that still resolves to a live Keycloak realm. A returning customer is always a **new** tenant with a new slug, so no legitimate reuse case needs the filter. |
| T-7 | Soft-deleted tenants (`deleted_at IS NOT NULL`) remain queryable for audit FK integrity until the GDPR cleanup job permanently removes dependent data. No tenant row is hard-deleted by application code. |
| T-8 | `licensed_seats > 0` always (`CHECK`); it is never zero or negative even for a not-yet-billed tenant (defaults to the trial allowance, 10). |
| T-9 | `feature_flags` (§16 A18) holds **only the per-tenant override delta**, never the plan's default entitlements and never a merged/effective snapshot. The effective set exposed to callers (I-8, `x-feature-flags`) is `planDefaults(plan) ⊕ feature_flags` (override-wins-per-key), computed at read time — where `planDefaults(plan)` is sourced from the `om:plans` cache (Catalog Service, ADR-0007 §4). A plan change (`TenantConverted`/`TenantPlanChanged`) never touches this column, so an operator-granted override is never silently clobbered or reset by an unrelated billing event. Writable only via `platform_operator` (O-4); no tenant-facing endpoint can set it. **A plan *catalog* change (`PlanCatalogChanged`) never touches it either (rev 2.39):** the consumer invalidates `om:plans` and the plan's cached I-8 projections (CACHE-11) instead of copying the new defaults in, so a grant Catalog removes from a plan disappears from every tenant on it. |
| T-10 | `mfa_freshness_seconds` (§16 A20) is always in `[60, 900]` (`CHECK`) and defaults to `300`. It gates every Approver-gated action (HLD §8.5) as Keycloak's `max_age`, never pushed to Keycloak's realm config. **Freshness of the value itself (§16 A52):** for the approver step-up, AuthZ Enrichment sources it from the **tenant-scoped cache `om:tenant`** (600 s TTL) — which `PATCH /tenants/:id` (P-2) **evicts on write** — so a change takes effect on the **next** request, with no per-user reconciliation lag. It is *also* echoed in the I-8 per-user response for convenience, but that per-user copy (frozen in the 300 s `om:memberships` snapshot, which P-2 does not evict) is **informational only, not the authoritative source for the gate** — this avoids a security-sensitive tightening being masked for up to 300 s by a stale per-user projection. A stale value is in any case never a security *bypass* (Keycloak independently enforces that MFA occurred); this rule makes a *tightening* promptly effective, not merely eventually. `tenant_owner`-only; every change is audit-logged (`TenantSettingChanged`), no bus event. |
| T-11 | `cancelled_at` (§16 A24) is non-NULL if and only if `status IN ('cancelled', 'offboarded')`, or `status = 'suspended' AND suspension_source = 'billing_lapse'` (`chk_cancelled_at_required` — refined by T-16 to carve out the operator-sourced suspend path, which never sets it). Set by `TenantSubscriptionCancelled`, cleared by `TenantReactivated` (both before offboarding only), retained through `offboarded` for audit. Drives the §15.5 grace-period (default 30 days) and retention-window (90 days total from `cancelled_at`) clocks for the paid-lapse `cancelled → suspended → offboarded` sequence. **CD-23 (TL decision 2026-10-15) confirmed timeline: Core suspends at `cancelled_at + 30 days` (SUBSCRIPTION_GRACE_DAYS=30, now in Helm values); Realm Provisioner offboards at `suspended_at + 60 days` (RP's RETENTION_DAYS=60). Total from cancellation: 90 days.** Core owns the first leg only; the 60-day second leg is RP-owned and must be changed there. An operator-suspended tenant is deliberately kept **out** of this clock (T-16). |
| T-16 | **`suspension_source` (new — resolves RP-11) distinguishes why a tenant is `suspended`.** Non-NULL if and only if `status = 'suspended'` (`chk_suspension_source_required`, two-directional, same lockstep discipline as `cancelled_at`/T-11). `'billing_lapse'` is the normal Billing-driven `cancelled → suspended` path (`cancelled_at` also set, T-11); a consumed `TenantSuspended` must carry `source` (BUG-14): an event without it, or with an empty or unknown value, is refused (`schema_violation`, straight to the DLQ; the handler refuses it too). `'operator'` is an administrative suspension (RP-14, §8.12 of the Realm Provisioner LLD) that can move `active`/`trial` **directly** to `suspended`, skipping the grace path entirely — for this path `cancelled_at` is deliberately left untouched (never auto-stamped) so the tenant does not enter the §15.5 grace/retention clock it was never actually billing-lapsed into. `chk_subscription_started_required` (T-5) exempts `suspended` from requiring `subscription_started_at`, specifically so an operator can suspend a never-converted trial tenant without a spurious paid-start timestamp. `TenantReactivated` clears `suspension_source` back to `NULL` unconditionally, alongside `cancelled_at` — regardless of which path led to `suspended`. **Corrected — the target status is derived, not hardcoded to `active`:** a tenant that was operator-suspended while still a never-converted trial (`subscription_started_at IS NULL`) returns to `'trial'`, not `'active'` — resolving to `'active'` would violate `chk_subscription_started_required`. A tenant that was ever paid (`subscription_started_at` set, from either the normal `billing_lapse` path or an operator-suspended-while-paid tenant) still resolves to `'active'`, unchanged. Caught by a real-Postgres integration test during implementation, not by inspection alone. **Confirmed by RP (§16 OQ-7):** the `TenantSuspended` payload field is named `source`, is present on every occurrence (RP's own lapse sweep, RP-C3, explicitly sends `source=billing_lapse`; RP-14 sends `source=operator`), and its value string matches this ENUM verbatim — no mapping/translation needed. There is no "default `billing_lapse` when absent" any more (BUG-14): RP confirmed it always sends the field, so an event without it is malformed. |
| T-19 | **`automation_principal_id` (rev 2.76).** `uuid NULL` (migration `000014_automation_principal_id`), the Keycloak service-account user UUID (sub) of the tenant's `platform-automation` principal; `NULL` until Realm Provisioner calls I-23. Written by I-23 only; never exposed in public API responses. I-8 uses it to return a synthetic `is_automation_principal:true` projection instead of `404` (AUTH-9: the principal has no `tenant_memberships` row). |
| T-18 | **`logo_key` (rev 2.73).** `text NULL` (migration `000013_tenant_logo_key`), the S3 object key of the tenant logo laid out `tenants/<tenant_id>/branding/logo-<uuid>`; `CHECK (logo_key IS NULL OR (length(logo_key) <= 512 AND logo_key LIKE 'tenants/' \|\| id::text \|\| '/branding/logo-%'))` so a row can never point at another tenant's object. Written only by P-37 after a HEAD (never through P-2), last writer wins (the touch trigger still bumps `record_version`). Kept across a plan downgrade; readers gate on the effective `custom_branding` (`branding_enabled`). The display name needs no column: it is `name`. |
| T-17 | **`residency_mode` (CD-37, TL decision 2026-10-15).** `text NOT NULL DEFAULT 'standard'` with `CHECK (residency_mode IN ('standard','strict'))`. Available on **all plans** — no plan/catalog gating. Only `tenant_owner` may change it (P-2, same auth gate as all other P-2 settings). AuthZ Enrichment injects the value as `x-residency-mode` on every authenticated request via the I-8 projection (`MembershipProjection.ResidencyMode`). Validated by the service layer (400 `invalid_residency_mode` on unknown values). Old+new values are included in the `TenantSettingChanged` audit entry (`"residency_mode": {"old":"standard","new":"strict"}`). Cache: `om:tenant:{id}` evicted on change (same as every P-2 setting). Included in `000000_initial_schema`. |
| T-12 | `keycloak_shard` (§16 A23) is the realm-placement key for the HLD §14.5 Phase-3 sharding plan — `text NOT NULL DEFAULT 'shard-0'`, matching HLD §7.3. It is a **Realm-Provisioner-owned projection** (like `realm_id`/`realm_type`, T-2/T-6): O&M **stores** it but never **assigns** it, and there is no shard-selection or shard-routing logic in this service. The Realm Provisioner sets it on dedicated-realm provisioning (`I-2`/`TenantRealmReady`, together with `realm_id`/`realm_type`); at MVP every tenant is `'shard-0'`. Carried from MVP purely so introducing `shard-1` later is a deployment+config change, not a schema migration. |
| T-13 | `ownerless_since` (§16 A39) is NULL for every tenant with an owner and is set to `now()` **only** by the TM-12 complete-and-escalate paths (I-5 removing, or I-4 suspending, the last active `tenant_owner`; the I-4 path is DEC-2). It is **cleared only by O-7** (operator owner-reassignment). A non-NULL value means the tenant currently has **zero** active owners and needs operator intervention — it is the durable backing for the `iam_org_membership_tenant_ownerless` alert (§11.2), so a transient set/clear must never be used for anything else. O&M-originated (not a Billing/Realm projection); no bus event is emitted for the state (escalation is via the metric/alert + audit log, deliberately avoiding a new HLD event-catalog entry, §16 A39). |
| T-14 | `trial_reactivation_count` (§16 A57) enforces the **one-time trial reactivation cap** (HLD Invariant TRIAL-5). `int NOT NULL DEFAULT 0`, bounded `CHECK (trial_reactivation_count BETWEEN 0 AND 1)`. It starts at 0 on trial signup, and O&M increments it to 1 when it applies a `TrialReactivated` (§15.4, §7.1) — so a tenant can be reactivated **at most once**. The one-time guarantee is layered: the reactivation link's **single-use signed token** (redeemed upstream by the Realm Provisioner) is the primary gate; O&M's counter check + this `CHECK` is the backstop that makes a second reactivation impossible to persist even under a double-click, redelivered `TrialReactivated`, or bug (the second apply would violate the `CHECK`, and `processed_events` dedups exact event replays). O&M-owned; advanced only by consuming `TrialReactivated`, never by an API write. |
| T-15 | `realm_sync_pending` (§16 A58) is the **durable realm-config reconciliation marker** for the Option-A (local-first, commit-then-call) write ordering of realm-affecting settings (`local_accounts_enabled`, §4.2). `boolean NOT NULL DEFAULT false`. It is set to `true` **only** when a P-2 write commits the setting to the `tenants` row but the inline synchronous Realm-Provisioner call (`PatchRealmConfig`, `PATCH /api/v1/internal/tenants/:id/realm-config` — F8, RP LLD v0.22 versioning) fails — in which case P-2 returns **`202 Accepted`** (not `200`) so the caller knows the realm mutation is unconfirmed. It is **cleared only by the `realm-config-sync` reconciler** (§13.1) once the idempotent `PatchRealmConfig` succeeds and Keycloak matches. A non-`false` value means O&M's stored setting and the Keycloak realm are **diverged**; because the divergence is security-relevant on the *disabling* direction (`local_accounts_enabled` → `false` — the DB says local login is off while the realm still permits it), the reconciler prioritises un-applied disables and the `iam_org_membership_realm_sync_pending`/`iam_org_membership_realm_sync_failed_total` alerts (§11.2) page when a row does not clear within its SLO. Directly mirrors `pending_invitations.kc_cleanup_pending` (§16 A34/PI-9), the other durable RP-convergence marker. O&M-owned; no bus event (`TenantUpdated` removed rev 0.3), every underlying change writes a `TenantSettingChanged` audit entry. |

**Seat-cap invariants (§16 A10, new):**

| # | Invariant |
|---|-----------|
| SEAT-1 | **Hard cap, enforced transactionally, against active members plus pending invitations.** `POST /api/v1/tenants/:id/members` (P-6) locks the tenant row (`SELECT ... FOR UPDATE` within `RunInTx`, CONS-4) and rejects with `409 seat_limit_reached` when `active tenant_memberships + pending_invitations(status='pending' AND expires_at > now())` is **at or above** `licensed_seats` — the HLD §8.2.2 "active users **plus pending invitations**" formula, and its "at or above" (not "equals") comparison, both now modeled exactly (§16 A11 closed the "pending" half that A10/rev 0.86 had left as a hardcoded `0`; PI-3). The lock prevents two concurrent invites from both reading a stale under-cap count and both committing past the cap (mirrors the existing seat-count example already cited by CONS-4 before this column existed). |
| SEAT-2 | **`licensed_seats` is a Billing projection — O&M never rejects an update to it.** Consistent with the read-only-from-O&M's-perspective treatment of `plan`/`subscription_status` (EVT-6, PAID-1): a projection cannot overrule its system of record. O&M always accepts whatever value Billing pushes (`TenantSeatsChanged`, §7.1/§18.6, new), even a **decrease** that puts the tenant over-cap. |
| SEAT-3 | **Retired (CD-54, LLD rev 2.49).** Prepaid seat model means overage cannot occur; member creation is blocked at SEAT-1 when `licensed_seats` are exhausted. `licensed_seats` reductions land only at renewal; Core never receives a value below seats in use (IAM-4). The `membership-billing-q` channel and the `TenantSeatOverageStarted`/`TenantSeatOverageResolved` events have been removed (IAM-1). |
| SEAT-4 | **O&M never originates `licensed_seats` — it only stores and enforces the cap.** The seat count always arrives via the Billing-owned update path (`TenantSeatsChanged`, §18.6); there is no O&M endpoint that lets a tenant admin set their own seat count. |
| SEAT-5 | **Retired (CD-54, LLD rev 2.49).** The `overage_since` column, `idx_tenants_seat_overage` index, `TenantSeatOverageStarted`/`TenantSeatOverageResolved` events, `SEAT_OVERAGE_GRACE_DAYS` env var, `seat-overage-reconcile` CronJob, and `membership-billing-q` channel are all removed. Overage cannot occur in the prepaid model (SEAT-3). |

**Worked examples — `licensed_seats` (purchased cap) vs. usage (`active + pending`) are two independent numbers.** The seat model is **pre-paid, per-tenant, no plan-tier quota** (§16 A10): `licensed_seats` is purely what the tenant bought (Billing-owned, SEAT-4), and usage is what they currently consume. The two only meet at SEAT-1's cap check.

- **A user leaves the tenant → the licensed count and the bill are unchanged; only usage drops.** The §15.2.2 removal cascade sets the membership `status='left'` + `deleted_at`, so it stops counting in SEAT-1's `active_memberships` term. `licensed_seats` is **not** decremented — leaving is not a purchase/refund, and O&M never originates the seat count (SEAT-4). Net effect: a seat is **freed within the existing cap** (headroom grows by one, `om:seat_usage` invalidated, the freed seat is immediately reusable by a new P-6 invite **with no purchase**). The tenant keeps paying for the same number of seats until it does an explicit Billing **downgrade** (`TenantSeatsChanged` with a lower number).
- **A seat downgrade below current usage is blocked at renewal by Billing (IAM-4).** Core never receives a `TenantSeatsChanged` with a value below the current in-use count; Billing enforces this gate at its own renewal logic. O&M accepts the decrease unconditionally (SEAT-2) for any value Billing sends.

**`GET /tenants/:id/seat-usage` (P-27) and its internal mirror are specified in §5.4 (new); enforcement detail for P-6 is in §5.4 alongside it.**

#### `tenant_departments`

```sql
CREATE TABLE tenant_departments (
  tenant_id      uuid NOT NULL,
  department_id  uuid NOT NULL,   -- external Catalog Service id; NOT a local FK target (see note below, ADR-0007 §4)
  is_active      boolean NOT NULL DEFAULT true,
  record_version bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, department_id),
  CONSTRAINT fk_td_tenant      FOREIGN KEY (tenant_id)     REFERENCES tenants(id)     ON DELETE CASCADE
  -- NOTE (ADR-0007 §4/§9): the former `fk_td_department FOREIGN KEY (department_id) REFERENCES departments(id)
  -- ON DELETE RESTRICT` is REMOVED — the `departments` catalog now lives in the Catalog Service, so a same-DB
  -- FK is no longer possible. Department existence + global-active validity is confirmed by an application-level
  -- check against the `om:departments` cache (Catalog-sourced read-through) on every activation/re-activation
  -- write (D-5); `department_id` still holds the Catalog department id (its PK value in the Catalog Service).
);

CREATE INDEX idx_tenant_departments_tenant     ON tenant_departments (tenant_id)     WHERE is_active = true;
-- Operator/analytics queries: "which tenants have FINANCE enabled?" — low write overhead, high operator value.
CREATE INDEX idx_tenant_departments_department ON tenant_departments (department_id) WHERE is_active = true;

CREATE TRIGGER trg_touch_tenant_departments
BEFORE UPDATE ON tenant_departments
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION touch_row();
```

**Notes:**

- Activates a catalog department for a specific tenant. A department is "visible" to a tenant only when the corresponding `tenant_departments` row exists with `is_active = true`.
- **`department_id` references the external Catalog Service catalog, not a local table (ADR-0007 §4/§9).** With `departments` extracted to the Catalog Service, the former DB FK `fk_td_department` is gone; instead the service layer validates the id against the **`om:departments` cache** (Catalog-sourced, 600 s-class TTL, last-known-good fallback) before any activation. This is the direct replacement for the lost Postgres-enforced FK, scoped to the write paths that set/re-activate a `tenant_departments` row.
- Seeded automatically when a new tenant is created: all seven system departments (ENGINEERING, DESIGN, PROCUREMENT, FINANCE, LEGAL, TENDER_BD, CONTRACTS) are activated in the same transaction as the `tenants` INSERT (their ids read from `om:departments`). TENDER_BD and CONTRACTS were added in Gap 10 so the Tender Service's core workflows are available on every new tenant.
- Deactivating a department (`is_active = false`) does not delete existing `dept_memberships` — users retain their memberships but the department is hidden from the tenant's department management UI.
- **D-5 enforcement (service layer):** before any `INSERT` into `tenant_departments` or any update that sets `tenant_departments.is_active = true`, the handler performs a pre-flight check **against the `om:departments` cache** (formerly a local `SELECT is_active FROM departments WHERE id = $department_id`; the cache is Catalog-sourced per ADR-0007 §4):

  ```
  lookup department_id in om:departments  ->  { exists, is_active }   (Catalog-sourced; miss → GET Catalog /internal/departments)
  ```

  The two checks apply at different layers:

  - `departments.is_active = false` (from `om:departments`) → `422 department_retired` — checked on **all** write paths: `tenant_departments` activation, `dept_memberships` creation, group/role mapping creation (the latter now in the Group Mapping Service). A globally retired department cannot be used for any purpose.
  - `tenant_departments.is_active = false` → `422 department_deactivated` — checked only when creating **downstream assignments** (`dept_memberships`) against an already-inactive tenant row. This check does **not** apply to `PATCH /api/v1/tenants/:id/departments/:dept_id` itself — that endpoint is precisely what sets `is_active`; blocking it on its own flag would prevent reactivation.

  ```json
  { "code": "department_retired",      "message": "Cannot assign to a globally retired department." }
  { "code": "department_deactivated",  "message": "Cannot assign to a department deactivated for this tenant." }
  ```

  Call sites: (1) any new `dept_memberships` INSERT; (2) the system seed at tenant creation (system departments are always globally active, so neither check fires in practice). `PATCH /api/v1/tenants/:id/departments/:dept_id` checks only the global `is_active` from `om:departments`, not `tenant_departments.is_active`.

- RLS enforced via `app.tenant_id` GUC (§4.3).

**Lifecycle independence (summary).** The membership lifecycle is **independent** of the department-activation lifecycle. Department deactivation affects **future assignments and visibility only** — it does **not** revoke existing memberships, which remain valid and auditable. (Detailed in TD-2, with the new-assignment block in TD-6.)

**`tenant_departments` invariants:**

| # | Invariant |
|---|-----------|
| TD-1 | A tenant may activate only departments that are globally active (`departments.is_active = true`, read from the `om:departments` cache, ADR-0007 §4). The service layer enforces this with a pre-flight check before any `INSERT` or re-activation, returning `422 department_retired` on violation (D-5). This is now an **application-level check against the Catalog-sourced cache**, replacing the former `fk_td_department` DB FK. |
| TD-2 | **Deactivation of a tenant department does not require (or cause) removal of existing memberships.** Setting `tenant_departments.is_active = false` retires the department for that tenant but leaves all existing `dept_memberships` intact: they **remain valid and auditable** and are **not** automatically revoked — the department is simply hidden from the tenant's department-management UI until reactivated. What deactivation *does* block is **new assignments**: no new `dept_memberships` may be created against a deactivated department (`422 department_deactivated`, see TD-6). This "membership survives, department hidden, no new assignments" behaviour is intentional and is enforced only at the service layer — there is deliberately **no hard FK-style prohibition** coupling department deactivation to membership removal, which keeps future cleanup and migration work unencumbered (the pre-flight "no active memberships" check at retirement is advisory, not transactional). |
| TD-3 | Every newly-created tenant is automatically seeded with all active system departments in the same `RunInTx` as the `tenants` INSERT. Seeding is idempotent (`ON CONFLICT DO NOTHING`). |
| TD-4 | A department is visible to a tenant only when `departments.is_active = true` (from `om:departments`) AND `tenant_departments.is_active = true`. Both conditions must hold — a globally retired department is not visible even if its `tenant_departments` row remains active. All tenant-facing department listing queries filter on both flags. |
| TD-5 | `tenant_departments` is tenant-scoped and protected by RLS (`app.tenant_id` GUC, §4.3). A tenant can only read and manage its own department activations. |
| TD-6 | A department is assignable (new `dept_memberships`) only when both conditions hold: `departments.is_active = true` (from `om:departments`) AND `tenant_departments.is_active = true`. The service layer checks both in order and returns distinct error codes depending on which layer blocks the assignment: `422 department_retired` if the global catalog entry is inactive; `422 department_deactivated` if the catalog is active but the tenant has deactivated it. |
| TD-7 | A tenant may have at most one activation record per department. Enforced by `PRIMARY KEY (tenant_id, department_id)`. Duplicate activation attempts return `409 department_already_activated`. Re-activating an existing inactive row uses `UPDATE … SET is_active = true` rather than a new `INSERT`. |
| TD-8 | A `tenant_departments` row cannot exist for a deleted tenant. Enforced by `CONSTRAINT fk_td_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE` — all `tenant_departments` rows are automatically removed when the parent `tenants` row is hard-deleted by the GDPR cleanup job. |
| TD-9 | `tenant_id` and `department_id` are immutable on a `tenant_departments` row — they define the row's identity (`PRIMARY KEY (tenant_id, department_id)`). Lifecycle transitions occur exclusively through updates to `is_active`. There is no reassignment operation; to change which department a tenant activates, the old row must be deactivated and a new row inserted. |
| TD-10 | Updates to `tenant_departments` use `record_version`-based optimistic locking. The handler issues `UPDATE … WHERE tenant_id = $1 AND department_id = $2 AND record_version = $expected`; if no row is matched, it returns `409 optimistic_lock_conflict`. `trg_touch_tenant_departments` increments `record_version` and sets `updated_at` on every successful update. Clients must re-fetch the row and retry with the current `record_version`. |

#### `tenant_memberships`

*(§16 A14: `top_role` was removed from this table in rev 0.98 — tenant-level role grants now live in the separate `tenant_roles` table below, since a user may hold multiple tenant-level roles simultaneously (HLD §5.6/§6.1/§6.3), which a single enum column cannot express. `tenant_memberships` now expresses membership **existence and lifecycle only** — whether a user belongs to the tenant and their `status` — independent of which role(s) they hold.)*

```sql
CREATE TABLE tenant_memberships (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id      uuid NOT NULL,
  user_id        uuid NOT NULL,
  status         membership_status NOT NULL DEFAULT 'active',
  record_version bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  deleted_at     timestamptz,
  CONSTRAINT fk_tm_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

-- Partial unique index: a user may belong to a tenant at most once among non-deleted rows.
-- Allows a new row for the same (tenant_id, user_id) after GDPR wipe (deleted_at IS NOT NULL).
CREATE UNIQUE INDEX uq_tm_active_user ON tenant_memberships (tenant_id, user_id) WHERE deleted_at IS NULL;

-- FK target for dept_memberships' composite FK (§16 A28): lets a child row's (tenant_id, user_id) be
-- pinned to the referenced membership's own (tenant_id, user_id), not just its id. Unique by virtue of
-- id being the PK (the extra columns are redundant for uniqueness but required so Postgres will accept
-- the trio as a foreign-key target). Non-partial ON PURPOSE — a dept_membership may reference a
-- membership regardless of the membership's deleted_at (the §15 cascade, not this FK, handles cleanup).
CREATE UNIQUE INDEX uq_tm_id_tenant_user ON tenant_memberships (id, tenant_id, user_id);

CREATE INDEX idx_tm_tenant_id     ON tenant_memberships (tenant_id) WHERE deleted_at IS NULL;
CREATE INDEX idx_tm_user_id       ON tenant_memberships (user_id)   WHERE deleted_at IS NULL;
CREATE INDEX idx_tm_status        ON tenant_memberships (tenant_id, status)   WHERE deleted_at IS NULL;
-- Keyset-pagination seek index for P-4 (GET /api/v1/tenants/:id/members): covers
-- WHERE tenant_id = $1 AND deleted_at IS NULL AND (created_at, id) > ($cursor) ORDER BY created_at, id
-- without a separate sort step (§16 A4, §5.4 P-4, §21.2).
CREATE INDEX idx_tm_tenant_created ON tenant_memberships (tenant_id, created_at, id) WHERE deleted_at IS NULL;

CREATE TRIGGER trg_touch_tenant_memberships
BEFORE UPDATE ON tenant_memberships
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION touch_row();
```

**Notes:**

- `user_id` is the Keycloak `sub` — exactly the same as `users.id` in the User Profile database. No FK across databases; referential integrity is maintained via the synchronous `DELETE /api/v1/internal/tenants/:t/users/:u` cascade path (§8.9, §15.2) invoked when a user is deleted in Keycloak.
- `uq_tm_active_user` is a partial unique index on `(tenant_id, user_id) WHERE deleted_at IS NULL`. This enforces at most one active membership per user per tenant while allowing a new row to be created if the same user rejoins after their prior membership was GDPR-wiped (`deleted_at IS NOT NULL`).
- This table carries **no role information**. Elevated tenant-level role grants (`tenant_owner`, `tenant_admin`, `tender_admin`; a user may hold several at once) live in `tenant_roles` (below). Department-level roles live in `dept_memberships`. `tenant_memberships` answers only "is this user a member of this tenant, and in what lifecycle state?" — and, per TR-7, an active row here *is itself* the `member` grant (there is no separate `member` role row).
- `status = 'left'` is the soft-state for a user who voluntarily left or was removed (still visible in audit); `deleted_at` is set for GDPR wipe.
- RLS enforced via `app.tenant_id` GUC.

**`tenant_memberships` invariants:**

| # | Invariant |
|---|-----------|
| TM-1 | A user may have at most one active membership per tenant. Enforced by partial unique index `uq_tm_active_user` on `(tenant_id, user_id) WHERE deleted_at IS NULL`. Status transitions are applied via `UPDATE` on the existing row. A new `INSERT` for the same `(tenant_id, user_id)` is permitted only after the prior row has been soft-deleted (GDPR wipe). |
| TM-2 | `user_id` is the Keycloak `sub` claim, identical to `users.id` in the User Profile database. There is no cross-database FK; referential integrity is maintained by the synchronous `DELETE /api/v1/internal/tenants/:t/users/:u` cascade path (§8.9, §15.2) on user deletion. |
| TM-3 | `tenant_memberships` carries **no role data** — it is existence-and-lifecycle only (`status`). Tenant-level role authorization lives exclusively in `tenant_roles` (TR-1, supports multiple simultaneous roles per user, §16 A14). Department-level authorization lives exclusively in `dept_memberships`. These are three independent dimensions: *is a member* (`tenant_memberships`), *holds which tenant-level role(s)* (`tenant_roles`), *holds which department-level role(s)* (`dept_memberships`). |
| TM-4 | `status = 'left'` preserves audit history when a user leaves or is removed. The membership row is retained; only `status` and `updated_at` change. Physical removal does not occur through normal member lifecycle operations. |
| TM-5 | `deleted_at` is reserved for GDPR user-wipe only and must not be used for normal member removal. Setting `deleted_at` via application code outside the GDPR cleanup job is a violation of this contract. Normal removal sets `status = 'left'`. |
| TM-6 | `tenant_memberships` is tenant-scoped and protected by RLS via `app.tenant_id` GUC (§4.3). A tenant can only read and manage its own membership rows. |
| TM-7 | Rows with `deleted_at IS NOT NULL` are logically deleted and excluded from all tenant-facing reads, authorization checks, and role resolution. All indexes on this table are partial (`WHERE deleted_at IS NULL`) to reflect this. Only the GDPR cleanup job and audit endpoints query across deleted rows. |
| TM-8 | An active tenant must always have at least one active `tenant_owner` grant: a `tenant_roles` row with `role_id` resolving to `tenant_owner` (via `om:roles:{tenant_id}` cache, ADR-0009), `deleted_at IS NULL`, whose `(tenant_id, user_id)` has a `tenant_memberships` row with `status = 'active', deleted_at IS NULL`. The service layer enforces this by **refusing** — before processing an **actor-initiated** membership removal (P-8), suspension (P-7), or a `tenant_owner` revocation via `PUT .../roles` (P-28), if the operation would leave zero active owners it returns `422 last_owner_removal`. **The check-and-act is serialized on the tenant row (TM-13) — a `SELECT … FOR UPDATE` on `tenants`, the same lock SEAT-1 uses** — because the owner grants are separate `tenant_roles` rows that per-row optimistic locking cannot co-guard; without it, two concurrent owner-removals could each pass and both commit, zeroing owners (§16 A44). **This refusal covers only the paths where a human actor is on the request and can choose otherwise** — it does **not** cover the identity-layer deletion path `I-5` (Keycloak `USER_DELETE`), where refusing is impossible because the identity is already gone; that case is handled by TM-12 (complete-and-escalate) instead of a `422`. This is a service-layer invariant; no DB constraint enforces it (it spans two tables). |
| TM-9 | Only memberships with `status = 'active'` participate in authorization checks, role resolution, and access decisions. Memberships with `status = 'left'` or `status = 'suspended'` are present for audit purposes only and grant no permissions — **regardless of which `tenant_roles` rows exist for that user**: a suspended user's role grants are left untouched in `tenant_roles` (nothing is deleted or changed there), but AuthZ Enrichment never reaches them because it filters on `tenant_memberships.status = 'active' AND deleted_at IS NULL` first (§5.4 I-8). No DB constraint enforces this; it is a service-layer convention that all read paths must honour. |
| TM-10 | All `UPDATE` operations on `tenant_memberships` (status transitions, soft-delete) use `record_version`-based optimistic locking: `UPDATE … WHERE id = $1 AND record_version = $2`. If no row is matched, the handler returns `409 optimistic_lock_conflict`. `trg_touch_tenant_memberships` increments `record_version` and sets `updated_at` on every successful update. Role grants/revocations are separate `tenant_roles` writes (TR-6) and do not touch `tenant_memberships` at all. |
| TM-11 | Memberships with `deleted_at IS NOT NULL` are immutable and cannot be reactivated. No status transitions or reinstatements are permitted via any API path. If the same user later rejoins the tenant, a new `tenant_memberships` row is created — the old row is not reused. Uniqueness is enforced only across non-deleted memberships via `uq_tm_active_user` (`WHERE deleted_at IS NULL`), which allows this. |
| TM-12 | **Last-owner deletion at the identity layer is completed-and-escalated, never refused (§16 A39).** On the `I-5` path (`DELETE /api/v1/internal/tenants/:id/members/:user_id`, driven by a Keycloak `USER_DELETE`), the identity is **already hard-deleted upstream**, so TM-8's `422` refusal is not available — refusing would leave an `active` `tenant_owner` row for a `sub` that can never authenticate (a *ghost owner*) and diverge O&M from Keycloak. Instead, when the I-5 cascade removes a user who was the tenant's **last** active `tenant_owner`, O&M **completes** the soft-delete and, in the **same** `RunInTx`, sets `tenants.ownerless_since = now()` (T-13), increments `iam_tenant_ownerless_total`, and emits a `tenant_ownerless_escalation` structured log (§11.4) — a durable, alerting escalation rather than a silent orphan. The `iam_org_membership_tenant_ownerless` gauge (§11.2) pages `platform_operator`, who restores an owner via **O-7** (`POST /api/v1/operator/tenants/:id/reassign-owner`), the only path that clears `ownerless_since`. Detection is post-cascade within the transaction: after the owner's `tenant_roles`/membership rows are soft-deleted, re-count active `tenant_owner` grants for the tenant; zero ⇒ set the marker. The actor-initiated paths (P-8/P-7/P-28) never reach this — they are refused up front by TM-8, serialized by TM-13. **I-4 likewise (DEC-2):** when Keycloak disables a user and I-4 suspends the last active `tenant_owner`, the suspend is completed, never refused; `ownerless_since` is set in the same transaction, `iam_org_membership_tenant_ownerless_escalated_total{reason="user_suspended"}` is incremented after commit, and `tenant_ownerless_escalation` is logged with reason `last_active_owner_suspended`. |
| TM-13 | **Owner-affecting mutations serialize on the tenant row (§16 A44).** Any operation that could reduce the active `tenant_owner` count — a P-8 removal, a P-7 suspend, or a P-28 reconcile that drops `tenant_owner` — takes **`SELECT … FOR UPDATE` on the `tenants` row** (the very lock SEAT-1 already uses for the seat cap) at the top of its `RunInTx`, then performs the TM-8 last-owner count-and-act **inside** that lock. This is required because the owner grants are **separate `tenant_roles` rows**: per-row `record_version` optimistic locking (CONC-1) cannot detect two concurrent removals of *different* owners, so without the tenant-row lock both could read "≥2 owners → safe" and both commit, leaving the tenant with **zero** active owners — a TOCTOU the optimistic-lock model silently misses. Under the lock, the second operation blocks until the first commits, then re-reads the reduced owner set and is correctly refused (`422 last_owner_removal`). **Defense-in-depth:** after the write applies, the same active-owner recount TM-12 uses runs on the actor paths too; a zero result — which the lock should make unreachable — sets `ownerless_since` and escalates (TM-12) rather than silently orphaning, so a future locking regression fails loud instead of dropping the invariant. The lock is per-tenant, on an already-transactional low-frequency admin path, so it adds negligible contention (it also serializes against a concurrent SEAT-1 invite on the same tenant, which is harmless). |

**Invariant M-1 (membership-status semantics — `active` / `suspended` / `left`).** The three `membership_status` values are distinct and non-interchangeable:

- **`active`** — the *only* status that contributes to authorization. Role resolution and AuthZ Enrichment consider active memberships exclusively (`status = 'active' AND deleted_at IS NULL`; §5.4 I-8, TM-9).
- **`suspended`** — a **temporary hold**. A suspended membership contributes **nothing** to authorization decisions (the same authz effect as no membership at all), yet it is **fully reactivable**: setting `status` back to `active` restores full authorization with no data loss, because the user's `tenant_roles` grants were never touched — they simply weren't being consulted while `status != 'active'` (TM-9). It exists for contractor access freezes, HR suspensions, and temporary organizational holds — the member has **not** departed. (Distinct from `deleted_at`, which is terminal per TM-11.)
- **`left`** — the user has voluntarily left or been removed; the row is retained for audit (TM-4). Not expected to be reactivated — a returning user is re-added as a fresh membership (and re-granted roles fresh in `tenant_roles`; TR-1 note).

In every non-`active` state the row remains **fully auditable**, and any `tenant_roles` rows for that user are **left exactly as they were** (not revoked, not modified) but are **informational only** — they must never be used for authorization while the membership is non-`active`. `suspended` and `left` are both excluded from all authorization paths; the difference between them is **intent and expected lifecycle**, not authz effect. This holds when a department is retired too (TD-2): existing memberships stay valid and auditable, and a member may be individually `suspended` without being marked `left`. Enforced as a service-layer convention (no DB constraint) that every read and write path must honour.

#### `tenant_roles`

*(New in rev 0.98, §16 A14. Reuses the `tenant_roles` name freed by the rev 0.97 `dept_role_labels` rename — this is now the table the HLD itself means by "`tenant_roles`," §7.3.)*

```sql
CREATE TABLE tenant_roles (
  id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id            uuid NOT NULL,
  user_id              uuid NOT NULL,
  tenant_membership_id uuid NOT NULL,   -- (§16 A31, rev 1.16) composite-FK anchor to the parent membership; mirrors dept_memberships (§16 A15/A28)
  role_id              uuid        NOT NULL,  -- Catalog role UUID (ADR-0009); validated app-side against om:roles cache
  granted_by           uuid NOT NULL,
  record_version       bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  deleted_at           timestamptz,
  CONSTRAINT fk_tnr_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE,
  -- Composite FK (§16 A31): a role grant cannot exist without a matching tenant_memberships row, and its
  -- (tenant_id, user_id) must equal that membership's own — the same pattern A28 applied to dept_memberships,
  -- targeting uq_tm_id_tenant_user (§4.2 tenant_memberships). Makes TR-3 DB-enforced, not service-only.
  CONSTRAINT fk_tnr_tenant_membership FOREIGN KEY (tenant_membership_id, tenant_id, user_id)
                                        REFERENCES tenant_memberships(id, tenant_id, user_id),
  CONSTRAINT chk_tr_role_id_not_nil CHECK (role_id != '00000000-0000-0000-0000-000000000000'::uuid)  -- replaces chk_tr_no_member; member role UUID never stored (TR-7)
);

-- Partial unique index: a user holds a given tenant-level role at most once per tenant among
-- non-revoked grants — but MAY simultaneously hold other role_id rows (multi-role, TR-1).
-- Mirrors the dept_memberships soft-delete-then-reinsert rejoin pattern.
CREATE UNIQUE INDEX uq_tenant_roles_user_role ON tenant_roles (tenant_id, user_id, role_id) WHERE deleted_at IS NULL;

CREATE INDEX idx_tenant_roles_tenant_user ON tenant_roles (tenant_id, user_id)   WHERE deleted_at IS NULL;
-- Serves TM-8's "at least one active tenant_owner" check.
CREATE INDEX idx_tenant_roles_role_id ON tenant_roles (tenant_id, role_id) WHERE deleted_at IS NULL;
CREATE INDEX idx_tenant_roles_membership  ON tenant_roles (tenant_membership_id);  -- (§16 A31) supports the fk_tnr_tenant_membership FK and membership-scoped role lookups

CREATE TRIGGER trg_touch_tenant_roles
BEFORE UPDATE ON tenant_roles
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION touch_row();
```

**Notes:**

- **Multiple rows per `(tenant_id, user_id)` are expected and normal** — a user may simultaneously hold `tenant_admin` and `tender_admin`, for example. This is the entire reason tenant-level roles are a separate table rather than a single enum column on `tenant_memberships` (HLD §5.6: "Tenant roles … multiple per user"; §6.1: "Stored in `tenant_roles` table; a user may hold multiple"; §6.3's worked example of a user holding `tenant_admin` plus per-department levels).
- `granted_by` is the Keycloak `sub` of the admin who granted the role — carried for audit, matching the HLD's own `tenant_roles` DDL (§7.3) exactly (`tenant_id, user_id, role, granted_by, granted_at`), extended here with this LLD's standard `record_version`/soft-delete/RLS scaffolding.
- Revoking a role **soft-deletes** the row (`deleted_at`); re-granting the same `role_id` later **inserts a new row** rather than reactivating the old one (consistent with `dept_memberships` — the partial unique index only constrains non-deleted rows, so this is never blocked).
- **`member` is never a row here (§16 A29, TR-7).** `tenant_roles` stores only the **elevated** grants — `tenant_owner`/`tenant_admin`/`tender_admin` (as Catalog role UUIDs, ADR-0009) — added via `PUT .../roles` (P-28) or seeded at provisioning (the trial owner's `tenant_owner`, §8.1). Being a plain member is expressed by an active `tenant_memberships` row, not by a role grant, so a newly-provisioned or newly-invited user with no elevated role simply has **zero** `tenant_roles` rows; I-8 injects `member` into the effective role set at read time whenever the membership is active. This is the single-source-of-truth model chosen in rev 1.10 (the earlier design wrote a redundant baseline `member` row alongside every membership — two facts encoding one truth, which could drift).
- RLS enforced via `app.tenant_id` GUC.

**`tenant_roles` invariants:**

| # | Invariant |
|---|-----------|
| TR-1 | A user may hold **multiple** tenant-level roles simultaneously within a tenant (e.g. `tenant_admin` **and** `tender_admin` on the same user) — per HLD §5.6/§6.1/§6.3. Nothing in the schema restricts a user to a single `role_id`; the only uniqueness constraint is per-`(tenant_id, user_id, role_id)` (TR-2), not per-`(tenant_id, user_id)`. |
| TR-2 | A user holds a given `role_id` **at most once** (per tenant) among non-revoked grants. Enforced by partial unique index `uq_tenant_roles_user_role ON (tenant_id, user_id, role_id) WHERE deleted_at IS NULL`. |
| TR-3 | A `tenant_roles` row is **meaningless without a `tenant_memberships` row** for the same `(tenant_id, user_id)` — role grants are not self-sufficient proof of membership. **Existence and the `(tenant_id, user_id)` match are now DB-enforced** by the composite FK `fk_tnr_tenant_membership FOREIGN KEY (tenant_membership_id, tenant_id, user_id) REFERENCES tenant_memberships(id, tenant_id, user_id)` (§16 A31, TR-8) — the same treatment `dept_memberships` got in A28 (this invariant previously claimed parity with `dept_memberships`' *old* service-layer-only enforcement, which A28 had already superseded). What remains service-layer is the **`status`** dimension: the FK proves a membership row exists and owns this user, not that it is `active` — AuthZ Enrichment still filters on `tenant_memberships.status = 'active' AND deleted_at IS NULL` first (TM-9) before consulting `tenant_roles`, since a role grant against a `suspended`/`left` membership is retained but inert (TM-9). |
| TR-4 | Granting or revoking a role emits `TenantRoleGranted` / `TenantRoleRevoked` (§7.3) with the specific `role_id` (uuid) and `role_name` (string) affected — never a bulk "roles changed" event with no detail, so downstream consumers (Audit Log Service) can reconstruct exactly which role changed and by whom. |
| TR-5 | Revoking a tenant's **last** `tenant_owner` grant is rejected — see TM-8 (the invariant is stated once, on `tenant_memberships`, since it is fundamentally a cross-table check: "does an active owner still exist for this tenant," not a property of a single `tenant_roles` row). |
| TR-6 | All mutations to `tenant_roles` (grant, revoke) use `record_version`-based optimistic locking on the affected row(s), same mechanics as every other `record_version` table in this LLD (CONC-1). `trg_touch_tenant_roles` increments `record_version` and sets `updated_at` on every successful update (a soft-delete is an `UPDATE`, so this covers revocation too). |
| TR-7 | **`member` is implicit, never persisted (§16 A29) — DB-enforced via `chk_tr_role_id_not_nil` (ADR-0009, rev 2.78).** Only the three **elevated** platform roles — `tenant_owner`, `tenant_admin`, `tender_admin` — are ever stored as `tenant_roles` rows (as Catalog role UUIDs); the member role UUID is barred by `chk_tr_role_id_not_nil CHECK (role_id != '00000000-0000-0000-0000-000000000000'::uuid)`, so it cannot be inserted even by a direct DB write or bad migration. Membership itself (an active `tenant_memberships` row, TM-9) *is* the `member` grant; there is no `member` row. The effective role set a consumer sees is `{member if the membership is active} ∪ {stored elevated grants}`, assembled at read time by I-8 (§6.2). Consequences: (1) a plain member has **zero** `tenant_roles` rows — this is valid, not a missing-baseline bug; (2) P-28 rejects the member role UUID as an assignable value (`400 invalid_role`), backstopped by `chk_tr_role_id_not_nil`; (3) a **group mapping** to `member` is likewise barred at the Group Mapping Service — `group_tenant_role_mappings` carries the parallel `chk_gtrm_no_member` (GTRM-6, now a Group Mapping Service invariant); (4) `member` as a platform role name is a Go constant (`domain.RoleMember`) resolved via the `om:roles:{tenant_id}` cache — the `tenant_role` ENUM is dropped by migration `000015_tenant_roles_role_id`. |
| TR-8 | **A role grant is DB-anchored to its membership (§16 A31, rev 1.16).** `tenant_membership_id uuid NOT NULL` plus the composite FK `fk_tnr_tenant_membership FOREIGN KEY (tenant_membership_id, tenant_id, user_id) REFERENCES tenant_memberships(id, tenant_id, user_id)` guarantee that (a) a `tenant_roles` row can never reference a non-existent membership, and (b) its `(tenant_id, user_id)` must equal the referenced membership's own — a grant can never drift onto a user/tenant that has no membership. This is the identical pattern and rationale as `dept_memberships.tenant_membership_id` (DM-4/A28), targeting the same non-partial `uq_tm_id_tenant_user` index, so it holds even against a soft-deleted parent membership (integrity, not lifecycle — TM-9 governs whether the grant is *consulted*). `tenant_id`/`user_id` are retained alongside (RLS reads `tenant_id` on-row; I-8 and `idx_tenant_roles_tenant_user` join on both) — the FK makes them consistent with the parent, it does not replace them. All three FK columns are `NOT NULL`, so `MATCH SIMPLE` enforces the full trio. |
| TR-9 | **User removal soft-deletes the user's `tenant_roles` grants in the same cascade (§16 A45).** When a membership ends via the §15.2.2 cascade (`status='left'`), the user's elevated `tenant_roles` grants are **soft-deleted** (`deleted_at=now()`) in the same `RunInTx` (step 1b) — symmetric with `dept_memberships` (and, in their own services, the relocated `tender_acl_entries`/`delegations`), which are also soft-deleted on their own cascade paths. They are **not** left `deleted_at IS NULL` and merely made inert by TM-9's active-membership filter: that older behavior left "active grants on a soft-deleted membership," made every read path depend on remembering the membership-status join, and contradicted TM-12's wording. Each revoked elevated grant emits `TenantRoleRevoked` (TR-4 per-role rule; audited explicitly, not silently). A plain member has no elevated grants, so nothing is revoked (TR-7, `member` is derived). Suspension is the deliberate exception (M-1): a `suspended` membership **retains** the grants (frozen, restored on reactivation), exactly as it retains `dept_memberships` (DM-1) — only a `left`/removed membership triggers this soft-delete. |

#### `dept_memberships`

```sql
CREATE TABLE dept_memberships (
  id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id             uuid NOT NULL,
  user_id               uuid NOT NULL,
  tenant_membership_id  uuid NOT NULL,
  department_id         uuid NOT NULL,   -- external Catalog Service id; global validity checked vs om:departments (no direct FK to departments; see note)
  role_level            dept_role NOT NULL,
  granted_by            uuid NOT NULL,   -- (§16 A32(e), rev 1.30) Keycloak sub of the admin who assigned the membership (audit); HLD §7.3 department_memberships.granted_by, parity with tenant_roles.granted_by. For JIT-provisioned rows (§8.5) this is the reserved system principal iam-system.
  record_version        bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at            timestamptz NOT NULL DEFAULT now(),
  updated_at            timestamptz NOT NULL DEFAULT now(),
  deleted_at            timestamptz,
  CONSTRAINT fk_dm_tenant_dept       FOREIGN KEY (tenant_id, department_id)
                                        REFERENCES tenant_departments(tenant_id, department_id),
  CONSTRAINT fk_dm_tenant            FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE,
  -- NOTE (ADR-0007 §4/§9): the former `fk_dm_department FOREIGN KEY (department_id) REFERENCES departments(id)
  -- ON DELETE RESTRICT` is REMOVED — `departments` is now the Catalog Service's table, so a same-DB FK is
  -- impossible. Intra-service integrity (the department is activated for this tenant) is still DB-enforced by
  -- `fk_dm_tenant_dept` → tenant_departments; the department's GLOBAL existence/active validity is confirmed by
  -- the service-layer check against the `om:departments` cache (D-5/DM-2), the same replacement used for
  -- tenant_departments.fk_td_department.
  -- Composite FK (§16 A28): pins this row's (tenant_id, user_id) to the SAME (tenant_id, user_id) as the
  -- referenced tenant_memberships row — not just "some membership exists." All three columns are NOT NULL,
  -- so MATCH SIMPLE enforces the full trio. Targets uq_tm_id_tenant_user (§4.2 tenant_memberships).
  CONSTRAINT fk_dm_tenant_membership FOREIGN KEY (tenant_membership_id, tenant_id, user_id)
                                        REFERENCES tenant_memberships(id, tenant_id, user_id)
);

-- Uniqueness across ACTIVE (non-deleted) rows only — matches tenant_memberships (uq_tm_active_user).
-- A GDPR-soft-deleted row (deleted_at IS NOT NULL) does NOT block the same user from later rejoining
-- the department; a new row is inserted. A full table-level UNIQUE would wrongly block that rejoin.
CREATE UNIQUE INDEX uq_dm_active_membership ON dept_memberships (tenant_id, user_id, department_id) WHERE deleted_at IS NULL;

CREATE INDEX idx_dm_tenant_user       ON dept_memberships (tenant_id, user_id)        WHERE deleted_at IS NULL;
CREATE INDEX idx_dm_tenant_dept       ON dept_memberships (tenant_id, department_id)  WHERE deleted_at IS NULL;
CREATE INDEX idx_dm_user_role         ON dept_memberships (user_id, role_level)       WHERE deleted_at IS NULL;
CREATE INDEX idx_dm_dept_role         ON dept_memberships (tenant_id, department_id, role_level) WHERE deleted_at IS NULL;
CREATE INDEX idx_dm_tenant_membership ON dept_memberships (tenant_membership_id);
```

**Notes:**

- `uq_dm_active_membership` — a **partial** unique index (`WHERE deleted_at IS NULL`) — enforces that a user holds exactly one role level per department per tenant **among active memberships**. To change a user's role in a department the service performs an `UPDATE`, not a delete-then-insert. It is deliberately a partial index rather than a table-level `UNIQUE (tenant_id, user_id, department_id)`: a GDPR-soft-deleted row (`deleted_at IS NOT NULL`) is retained for audit but must **not** block the same user from later **rejoining** that department. A full constraint would satisfy the tuple with the dead row and fail the re-`INSERT`. This mirrors `tenant_memberships` (`uq_tm_active_user`, TM-11) so rejoin behaviour is consistent across the membership model.
- The FK `FOREIGN KEY (tenant_id, department_id) REFERENCES tenant_departments(tenant_id, department_id)` ensures a `dept_membership` can only be created for a department that has been **activated for that tenant**. This closes the gap where a user could be added to a globally-registered department the tenant hasn't activated. (The department's *global* existence/active state is a Catalog concern, checked against `om:departments`; `tenant_departments` itself no longer FKs to `departments` post-decomposition, ADR-0007 §4.)
- **`department_id` references the external Catalog Service catalog, not a local table.** With `departments` extracted, the direct `fk_dm_department` FK is removed (see the DDL note). Global validity (`departments.is_active = true`) is checked at the service layer against `om:departments` (D-5/DM-2), and intra-service activation remains DB-enforced via `fk_dm_tenant_dept` → `tenant_departments`.
- **`tenant_membership_id` (§16 A15; strengthened to a composite FK in §16 A28)** anchors this row to its parent `tenant_memberships` row. `tenant_id`/`user_id` are **deliberately retained** as their own columns — RLS reads `tenant_id` directly (this LLD never routes RLS through a join), and `idx_dm_tenant_user` / the AuthZ hot-path queries need both — so they are **not** dropped in favour of `tenant_membership_id` alone; they stay for isolation and read performance. What changed in A28 is that their consistency with the parent is now **DB-guaranteed, not just service-guaranteed**: the FK is `FOREIGN KEY (tenant_membership_id, tenant_id, user_id) REFERENCES tenant_memberships(id, tenant_id, user_id)` (targeting `uq_tm_id_tenant_user`), so this row's `(tenant_id, user_id)` **must equal** the referenced membership's own `(tenant_id, user_id)` — a child row can neither reference a non-existent membership **nor** carry a `user_id`/`tenant_id` that disagrees with the membership it points at. (The earlier rev-0.99 note that this equality "cannot be enforced without a trigger" was imprecise — a **composite** FK to a widened unique key enforces cross-column equality declaratively, no trigger needed; the surrogate-`id`-only FK was simply the first, narrower step.) The target index `uq_tm_id_tenant_user` is non-partial by design, so the FK holds even against a soft-deleted parent membership (the §15 cascade cleans children; the FK's job is integrity, not lifecycle). This does **not** contradict A15's point that a direct FK on `(tenant_id, user_id)` alone is impossible — that pair's only uniqueness is the *partial* `uq_tm_active_user`, which a FK cannot target; the trio `(id, tenant_id, user_id)` is unique via the non-partial PK `id`, which is exactly why the composite form works where the two-column one couldn't.
- `idx_dm_dept_role` supports the AuthZ Enrichment hot path: "give me all users in `(tenant_id, department_id)` at `role_level = approver`" (for workflow assignee resolution).
- **`is_lead` — deliberately NOT modeled (§16 B4, resolved rev 1.56).** The HLD §7.3 `department_memberships` DDL carries an `is_lead boolean`, but the **Workflow Service confirmed it has no department-lead routing concept** (workflow-service-integration-sync; assignment is always by explicit assignee or a `(department, level)`-filtered eligible-candidate list, never a "lead"). With no consumer, the column would be dead schema, so it is omitted — matching how `effective_from`/`effective_until` were also excluded (A32(e)). A rev-1.51 addition of `is_lead` (option A) was **reverted** once the Workflow Service confirmation arrived (it had been based on a workflow doc that persisted the flag speculatively). See §16 B4.
- RLS enforced via `app.tenant_id` GUC.

**`dept_memberships` invariants:**

| # | Invariant |
|---|-----------|
| DM-1 | A `dept_membership` exists only for a user who holds a **non-deleted** `tenant_membership` in the same tenant. When a user's tenant membership ends (`status = 'left'` or GDPR soft-delete), **all** of that user's `dept_memberships` in the tenant are soft-deleted in the **same** operation (§8.9 reconciliation / §15 cascade), so an orphaned department membership — "tenant member removed but department memberships remain" — can never persist. Suspension is the deliberate exception: a `suspended` tenant membership **retains** the user's `dept_memberships` (frozen, not removed, so reactivation restores them; the parent membership's suspension already withholds all access per M-1/TM-9). **Existence** is now DB-enforced via `fk_dm_tenant_membership` (DM-4, §16 A15); the **cascade-on-end** behavior described here remains service-layer enforced (a FK alone cannot trigger a cascading soft-delete of sibling rows on `UPDATE deleted_at`, only block orphaning at `INSERT` time). |
| DM-2 | A **new** `dept_membership` may be created only for a user whose `tenant_membership` in that tenant is `status = 'active'`. A `suspended`, `left`, or absent tenant membership cannot receive new department assignments — the service rejects the write (`422 member_not_active`). DM-2 gates creation; DM-1 governs continued existence and cleanup. `fk_dm_tenant_membership` (DM-4) blocks an absent membership at the DB level too, but **cannot** distinguish `active` from `suspended`/`left` (the FK only proves the row exists, not its `status`) — that distinction remains service-layer enforced, same as before. |
| DM-3 | A user holds at most **one active** role level per department per tenant, enforced by the partial unique index `uq_dm_active_membership` (`WHERE deleted_at IS NULL`). Role changes are `UPDATE`s, not delete-then-insert; a soft-deleted row does not block the user re-joining that department later (mirrors `tenant_memberships` TM-11). |
| DM-4 | A `dept_membership` **cannot be created** for a `user_id`/`tenant_id` that does not match an existing `tenant_memberships` row — enforced by the **composite** `fk_dm_tenant_membership FOREIGN KEY (tenant_membership_id, tenant_id, user_id) REFERENCES tenant_memberships(id, tenant_id, user_id)` (§16 A15 established the existence half; §16 A28 widened it to also pin `(tenant_id, user_id)`). Two things are now DB-guaranteed, not just service-guaranteed: (1) the row can never point at a `tenant_membership_id` that doesn't exist, and (2) its `(tenant_id, user_id)` **must equal** the referenced membership's own `(tenant_id, user_id)` — a child row can never carry a `user_id` that disagrees with the membership it anchors to (closing the cross-row-consistency gap rev 0.99 had left as service-layer-only). All three FK columns are `NOT NULL`, so `MATCH SIMPLE` enforces the full trio (no partial-null escape). What the FK still cannot express — the parent membership's **`status`** (`active` vs `suspended`/`left`) — remains service-layer enforced (DM-2): the FK proves the membership exists and owns this user, not that it is currently active. |
| DM-5 | **`granted_by` is required on every dept membership (§16 A32(e), HLD §7.3).** `granted_by uuid NOT NULL` records who assigned the membership, for audit — parity with `tenant_roles.granted_by` (TR notes). It is carried for audit only, **never** consulted in an authorization decision (mirrors DRL-2). Admin assignments (P-10) carry the calling admin's `sub`; **JIT-provisioned** rows (§8.5 SAML group resolution, I-10) and acceptance-applied `initial_dept_mappings` (§8.10 I-3) carry the reserved system principal `iam-system` (`…00a1`), distinguishing automated from admin-originated grants in the trail — the same convention the Group Mapping Service uses for JIT `tenant_roles` grants. |

#### `dept_role_labels`

*(Renamed from `tenant_roles` in rev 0.97 — see §16 A13; that name was then reused in rev 0.98 for the actual tenant-level-role grant table, §16 A14. Despite this table's old name, it has never held tenant-level roles; it only labels the three `dept_role` rungs. Tenant-level roles — `tenant_owner`/`tenant_admin`/`tender_admin`/`member` — live on the `tenant_roles` table (one row per grant, multiple roles per user supported), typed with the separate `tenant_role` ENUM.)*

```sql
CREATE TABLE dept_role_labels (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id           uuid NOT NULL,
  role_code           dept_role NOT NULL,
  display_name        text NOT NULL,
  record_version      bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uq_dept_role_labels UNIQUE (tenant_id, role_code),
  CONSTRAINT fk_drl_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE
);

CREATE INDEX idx_dept_role_labels_tenant ON dept_role_labels (tenant_id);
```

**Notes:**

- One row per `(tenant, role_code)` triple — exactly three rows per tenant (`preparator`, `reviewer`, `approver`), seeded when the tenant is created.
- `display_name` is the tenant-visible label — e.g. "Senior Author" instead of "Preparator". The internal `role_code` is always the ENUM.
- **`dept_role_labels` holds presentation data only** — `role_code` (the authorization identity) and `display_name` (the tenant label). It carries **no** group→role mapping: the Keycloak-group → role relationship is owned **exclusively** by the **Group Mapping Service**'s `group_dept_role_mappings` table (renamed from `group_role_mappings`, §16 A25; §16 A9, resolved). The former `keycloak_group_name` column (and its `uq_tr_group_name` index) were **removed** as a duplicate source of truth — the JIT resolver reads the Group Mapping Service (§8 JIT flow via I-10), never this table. This also enables the many-groups-per-role case (`Finance-Reviewer`, `Finance-QA`, `Finance-Signoff` → `reviewer`) that a single per-role column could not express.
- RLS enforced via `app.tenant_id` GUC.

**`dept_role_labels` invariants:**

| # | Invariant |
|---|-----------|
| DRL-1 | A tenant has **exactly one** `dept_role_labels` row per `dept_role` value (`preparator`, `reviewer`, `approver`) — three rows per tenant. Enforced by `uq_dept_role_labels UNIQUE (tenant_id, role_code)` plus idempotent seeding (`ON CONFLICT DO NOTHING`) in the same `RunInTx` as the `tenants` INSERT. Rows are never added or removed through normal operation; only `display_name` is mutable. |
| DRL-2 | `display_name` is **presentation only** and must never be used for authorization, routing, or any decision logic. `role_code` (the `dept_role` ENUM) is the sole authorization identity; `display_name` is a tenant-customisable label (e.g. "Senior Author" for `preparator`) surfaced in the UI only. |
| DRL-3 | `dept_role_labels` carries **no** group→role mapping. The Keycloak-group → role relationship is owned **exclusively** by the Group Mapping Service's `group_dept_role_mappings` (renamed from `group_role_mappings`, §16 A25; single source of truth, §16 A9 resolved), which supports many groups per role. `dept_role_labels` holds only `role_code` (authorization identity) and `display_name` (presentation). |

#### `pending_invitations` (new, §16 A11)

*(New in rev 1.08, §16 A11. Models the HLD's own `pending_invitations` table (§7.3) and the two-step invite→accept flow (§8.2.2) this LLD previously skipped — P-6 used to add a user directly to `tenant_memberships`, so the "active users **plus** pending invitations" seat-cap formula (HLD §8.2.2) degenerated to "active only" and `seat-usage.pending_invitations` was hardcoded `0`. This table is the staging area between an admin's invite and the invited user's completion of Keycloak onboarding; the real `tenant_memberships` row is created only on acceptance, via the Event Consumer's synchronous I-3 call — see §8.10.)*

```sql
CREATE TABLE pending_invitations (
  id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id              uuid NOT NULL,
  email                  citext NOT NULL,                       -- case-insensitive; the HLD uses citext here too (§7.3)
  full_name              text NOT NULL CHECK (full_name <> ''),
  initial_tenant_roles   uuid[] NOT NULL DEFAULT '{}',   -- Catalog role UUIDs to grant on acceptance (ADR-0009); uuid[] (not tenant_role[] — that ENUM is dropped by migration 000015)
  initial_dept_mappings  jsonb NOT NULL DEFAULT '[]',           -- [{department_id, level}]; applied as dept_memberships on acceptance
  invited_by             uuid NOT NULL,                         -- Keycloak sub of the inviting admin (audit)
  keycloak_user_id       uuid,                                  -- set once Realm Provisioner creates the invited user (§8.10 step 2); NULL until then
  status                 invitation_status NOT NULL DEFAULT 'pending',  -- pending | accepted | expired | revoked (§4.1)
  expires_at             timestamptz NOT NULL,                  -- single-use action-link expiry — 7 days from invite (HLD §8.2.2 step 4)
  accepted_at            timestamptz,
  kc_cleanup_pending     boolean NOT NULL DEFAULT false,        -- (§16 A34, new) durable saga-compensation marker: true = this row's not-yet-activated keycloak_user_id must be deleted at the Realm Provisioner but the delete hasn't confirmed. The invitation-kc-cleanup reconciler (§13.1) converges it (PI-9). Set on revoke (P-31), on expiry, and on the invite seat-lost-race. Cleared once RP DeleteUser succeeds.
  record_version         bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT fk_pi_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE,
  -- accepted_at ⟺ status='accepted', written as two explicit one-directional CHECKs (equivalent to the
  -- single biconditional (status='accepted') = (accepted_at IS NOT NULL); split for readability, rev 1.15):
  CONSTRAINT chk_pi_accepted_at_only_if_accepted CHECK (accepted_at IS NULL OR status = 'accepted'),  -- accepted_at set ⇒ status must be 'accepted' (bars revoked/expired/pending rows carrying an accepted_at)
  CONSTRAINT chk_pi_accepted_requires_at         CHECK (status <> 'accepted' OR accepted_at IS NOT NULL)  -- status='accepted' ⇒ accepted_at must be set (bars an accepted row with no timestamp)
);

-- At most ONE outstanding (pending) invitation per (tenant, email). A partial unique index — NOT the HLD's
-- plain UNIQUE (tenant_id, email) — so that once a prior invitation reaches a terminal state
-- (accepted/expired/revoked) the same email can be re-invited (a new row). The plain table-level UNIQUE the
-- HLD sketches would permanently block re-inviting any address whose first invite expired, which is wrong;
-- this mirrors the identical soft-terminal-then-reinsert pattern already used by uq_tm_active_user /
-- uq_tenant_roles_active.
CREATE UNIQUE INDEX uq_pi_pending ON pending_invitations (tenant_id, email) WHERE status = 'pending';

-- Serves the SEAT-1 pending-count (active + pending) and the P-30 list; only pending rows are ever counted/listed.
CREATE INDEX idx_pi_tenant_pending ON pending_invitations (tenant_id) WHERE status = 'pending';
-- Serves the invitation-expiry CronJob's sweep (§13.1): pending rows past expires_at.
CREATE INDEX idx_pi_expiry ON pending_invitations (expires_at) WHERE status = 'pending';
-- Serves acceptance lookup by Keycloak sub on the I-3 path (§8.10 step 5): match the arriving user to their pending row.
CREATE INDEX idx_pi_keycloak_user ON pending_invitations (keycloak_user_id) WHERE status = 'pending';
-- Serves the invitation-kc-cleanup reconciler's sweep (§13.1, §16 A34, PI-9): rows whose Keycloak user still needs deleting.
CREATE INDEX idx_pi_kc_cleanup ON pending_invitations (id) WHERE kc_cleanup_pending;

CREATE TRIGGER trg_touch_pending_invitations
BEFORE UPDATE ON pending_invitations
FOR EACH ROW
WHEN (OLD.* IS DISTINCT FROM NEW.*)
EXECUTE FUNCTION touch_row();
```

**Notes:**

- **This table stages an invitation; it is not a membership.** A `pending` row means "an invite has been sent and a seat is reserved for it," not "this user is a member." The `tenant_memberships` row (which itself is the `member` grant, TR-7 — no separate `member` row) and any elevated `initial_tenant_roles`/`initial_dept_mappings` are created only on **acceptance** — when the invited user finishes Keycloak's email-verify → password → MFA flow and the Event Consumer relays the resulting `REGISTER` webhook to O&M via I-3 (§8.10). This keeps the split-brain window closed: a seat is held from invite time (so the cap can't be over-subscribed) but a non-onboarded user never appears in any authorization path (I-8 reads `tenant_memberships`, which has no row yet).
- **`email` is `citext`** (matching the HLD) so `Alice@x.com` and `alice@x.com` collide under `uq_pi_pending` — you cannot send two pending invites to the same address under different casing.
- **`initial_tenant_roles`/`initial_dept_mappings` are the queued grants.** They are applied atomically inside the acceptance transaction (§8.10 step 5), not at invite time — until the user actually onboards, they hold no roles or department memberships. `initial_dept_mappings` uses `jsonb` (not a child table) deliberately: it is a transient, write-once staging payload consumed exactly once on acceptance, never queried relationally, so a normalized child table would be over-engineering for data that lives only until acceptance.
- **`keycloak_user_id` is set after invite, not at insert.** Per HLD §8.2.2 the Realm Provisioner creates the Keycloak user (`email_verified=false`, required actions) as part of the invite; O&M records the returned `sub` here so the later acceptance webhook can be matched back to this row (`idx_pi_keycloak_user`). If email match is used as a fallback, it is scoped to `(tenant_id, email, status='pending')`.
- **Expiry is passive for seat-counting, actively swept for tidiness** — see PI-5. SEAT-1 counts `status='pending' AND expires_at > now()`, so an expired-but-unswept row never holds a seat even before the CronJob runs; the `invitation-expiry` CronJob (§13.1) exists only to move such rows to the terminal `expired` state and emit the metric, not to make the cap correct.
- **`accepted_at` is bound to `status` both ways (PI-2), via two explicit CHECKs.** `chk_pi_accepted_at_only_if_accepted` (`accepted_at IS NULL OR status = 'accepted'`) bars a `revoked`/`expired`/`pending` row from carrying a non-null `accepted_at`; `chk_pi_accepted_requires_at` (`status <> 'accepted' OR accepted_at IS NOT NULL`) bars an `accepted` row from missing its timestamp. Together they are the biconditional "`accepted_at` is non-null **iff** the invitation was accepted" (rev 1.15 split the equivalent single `CHECK ((status='accepted') = (accepted_at IS NOT NULL))` into these two named implications for readability — same enforcement, no behavior change). The acceptance flip (§8.10, PI-4) sets both together in one `UPDATE`; revoke/expire touch neither. Same lockstep discipline as `chk_cancelled_at_required` (T-11).
- **No soft-delete column.** Unlike most tables here, `pending_invitations` has no `deleted_at`: terminal states are expressed by `status` (`accepted`/`expired`/`revoked`), and terminal rows are retained for audit (a revoked or expired invitation is useful history), pruned by the same retention policy as other operational tables (§15.7) rather than a GDPR soft-delete cascade — an invitation is not itself PII-bearing user data (it holds an email + name, scrubbed on tenant offboarding via the `fk_pi_tenant … ON DELETE CASCADE`).
- RLS enforced via `app.tenant_id` GUC.

**`pending_invitations` invariants (§16 A11, new):**

| # | Invariant |
|---|-----------|
| PI-1 | **At most one outstanding invitation per `(tenant_id, email)`.** Enforced by the partial unique index `uq_pi_pending … WHERE status = 'pending'`. Once an invitation reaches a terminal state (`accepted`/`expired`/`revoked`) the same email may be re-invited — a **new** row is inserted, the terminal one is retained for audit (mirrors TM-11 / TR-2's soft-terminal-then-reinsert pattern). A second invite while one is still `pending` returns `409 invitation_already_exists`. |
| PI-2 | **`status` lifecycle is `pending → {accepted, expired, revoked}`; all three targets are terminal.** No transition out of a terminal state, and no direct `expired ↔ revoked` moves. Re-inviting is a new row, never a resurrection of a terminal one (mirrors PAID-1's terminal-state discipline). `accepted_at` is set iff `status = 'accepted'` (enforced by the two CHECKs `chk_pi_accepted_at_only_if_accepted` + `chk_pi_accepted_requires_at`, which together form the biconditional). |
| PI-3 | **A `pending`, unexpired invitation occupies a seat exactly like an active member.** SEAT-1's cap count is `active tenant_memberships + pending_invitations WHERE status='pending' AND expires_at > now()` — the HLD §8.2.2 "active users **plus** pending invitations" formula, now fully modeled (this is the "pending" term A10/rev 0.86 left as a hardcoded `0`). Acceptance does **not** double-count: the same transaction that inserts the `tenant_memberships` row flips the invitation to `accepted` (off `pending`), so the seat is continuously held but counted once — first as pending, then as active. |
| PI-4 | **Acceptance is synchronous-API-driven, not event-driven inbound** (consistent with EVT-2). When the invited user completes Keycloak onboarding, the Event Consumer relays the `REGISTER` webhook to O&M's I-3 (`POST /api/v1/internal/tenants/:id/members`). I-3, inside one `RunInTx`: matches the `pending` invitation (by `keycloak_user_id`, falling back to `(tenant_id, email)`), flips it to `accepted` (`accepted_at = now()`), inserts the `tenant_memberships` row (which *is* the `member` grant — no separate `member` row, TR-7/§16 A29), and applies the **elevated** `initial_tenant_roles` / `initial_dept_mappings` — emitting one `TenantRoleGranted` per elevated role and one `DepartmentMembershipGranted` per department via the outbox (EVT-10). If **no** matching pending row exists (e.g. federated-JIT provisioning, or the trial-owner's own provisioning), I-3 behaves exactly as before this change — a plain membership add — so the acceptance branch is purely additive. **I-3's `201` body additively carries `invited_by` (the inviting admin's Keycloak sub, `pending_invitations.invited_by`) when — and only when — this call accepted an invitation (C-IAM-2); the Event Consumer forwards it to User Profile `POST /internal/users` as `invited_by`. It is omitted on plain add and on an idempotent replay (`409 member_already_exists`), so it is advisory, never a gate.** |
| PI-5 | **Expiry is passive for correctness, swept for tidiness — and durably schedules Keycloak-side cleanup.** SEAT-1 counts only `expires_at > now()` pending rows, so an expired invitation stops holding a seat the instant it passes `expires_at`, whether or not the sweep has run. The `invitation-expiry` CronJob (`cmd/reconciler/jobs/invitation_expiry.go`, §13.1) moves past-`expires_at` `pending` rows to `status='expired'` **and sets `kc_cleanup_pending=true`** in the same `UPDATE`, so the never-activated Keycloak user is durably scheduled for deletion by the `invitation-kc-cleanup` reconciler (PI-9) — an expired invite's shell account is not left orphaned. Increments nothing tracked in `business.go` today (`iam_invitations_expired_total` does not exist, §11.2). *(A prior revision of this invariant found and flagged the flag-not-set gap; it has since been fixed in code — the fix is covered by `TestReconciler_InvitationExpiry_FlipsPastExpiresAt`'s `kc_cleanup_pending` assertions.)* |
| PI-6 | **Revocation (P-31) frees the seat and durably schedules Keycloak-user cleanup.** Revoking a `pending` invitation flips it to `status='revoked'` **and sets `kc_cleanup_pending=true`** in the same tx; a best-effort compensating Realm-Provisioner `DeleteUser` is attempted inline, and — crucially — if it fails (or the pod dies) the durable `kc_cleanup_pending` marker means the `invitation-kc-cleanup` reconciler (PI-9) still converges the delete, so a half-provisioned account is never left behind (a strict improvement over a best-effort-only delete). Revoking an already-terminal (`accepted`/`expired`/`revoked`) invitation is rejected — an `accepted` invitation is now a real membership and must be removed via P-8, not un-invited. |
| PI-7 | **No SNS event for the invitation lifecycle.** Invite / revoke / expire write an **AL-5 audit entry** (`invitation.created` / `invitation.revoked` / `invitation.expired` — the same audit-only mechanism as P-2's `config.tenant_setting.changed`, §4.2), enqueued into `pending_audit_entries` in the same transaction as the status change (platform-audit outbox, rev 2.50; delivered at-least-once, an Audit Log outage never fails the request), never a bus event: the HLD §9.4 event catalog defines no invitation event type, and EVT-11 forbids emitting undeclared types. The onboarding-completion notification the HLD calls for (§8.2.2 step 8) rides the **existing** `TenantRoleGranted` / `DepartmentMembershipGranted` events emitted at acceptance (PI-4), which the Notification Service already consumes (HLD §9.4) — so no new event is needed to satisfy that step. |
| PI-8 | **Optimistic locking via `record_version`** (CONC-1), same mechanics as every other `record_version` table: revoke and the expiry sweep both `UPDATE … WHERE id = $1 AND record_version = $2`; `trg_touch_pending_invitations` bumps the version and `updated_at`. The acceptance flip (PI-4) runs inside I-3's `RunInTx` and re-reads the row `FOR UPDATE`, so a concurrent revoke-vs-accept race resolves deterministically to one winner. |
| PI-9 | **Keycloak-user cleanup is durably reconciled, not best-effort (§16 A34).** The invite saga (§8.10) creates a Keycloak user at the Realm Provisioner *before* the O&M transaction (call-then-transact, CONS-2); every path that must undo that — **revoke** (PI-6), **expiry** (PI-5), and the **seat lost-race** at invite — records `kc_cleanup_pending=true` on a **committed** `pending_invitations` row: `InvitationService.Revoke` → `SetKCCleanupPending`; `invitation_expiry.go`'s bulk `UPDATE` sets both `status='expired'` and the flag together; and `InvitationService.Invite`'s lost-race branch commits a terminal `revoked` row carrying the already-created `keycloak_user_id` (rather than rolling back and losing the reference) and then calls `SetKCCleanupPending` on it in the same transaction — see §8.10's extended note for why this needs a real concurrency test (two racing `Invite` calls) to exercise, since the cheap outside-the-tx preflight check alone never reaches this branch. The `invitation-kc-cleanup` reconciler (§13.1) sweeps `WHERE kc_cleanup_pending` (idx_pi_kc_cleanup), calls the idempotent RP `DeleteUser`, and clears the flag on success; a persistently-failing row would surface via `iam_invite_kc_cleanup_failed_total`/`iam_invite_kc_cleanup_pending`, though neither metric currently exists in `business.go` (§11.2 Phase-6 gap). This is the same **durable-reconciliation** posture as `local_accounts_enabled`'s `realm_sync_pending` (§4.2) — an inline best-effort delete alone would orphan a Keycloak user if the pod died or RP was down at that instant (the gap this closes); the durable marker guarantees eventual convergence. `kc_cleanup_pending` is set only by O&M's own compensation paths, never by an external event. *(A prior revision of this invariant found that expiry and the lost-race path didn't actually set the flag — both have since been fixed in code; see `TestInvite_SeatCapLostRace_CommitsDurableCleanupRow` and `TestReconciler_InvitationExpiry_FlipsPastExpiresAt`.)* |
| PI-11 | **Per-email re-invite cooldown (§16 A41).** A new invite to `(tenant_id, email)` is refused with `429 reinvite_too_soon` if the most recent `pending_invitations` row for that pair was created within `INVITE_REINVITE_COOLDOWN_MINUTES` (default 60, §12). Because a revoke (PI-6) or expiry (PI-5) frees the seat immediately, `uq_pi_pending`/SEAT-1 alone do **not** stop an admin from repeatedly re-inviting the same address (email-bombing) or churning invite→revoke→re-invite (Realm-Provisioner create/delete thrash); the cooldown bounds both. Checked in P-6 **pre-flight, before the Realm Provisioner call** (§5.4 step 1a), so a refused invite creates **no** Keycloak user and sends **no** email. Advisory/best-effort (a pre-flight race may admit a couple extra) — it is an abuse-mitigation guard, not a correctness gate; the hard seat cap (SEAT-1) remains transactional. Every refusal increments `iam_org_membership_invite_throttled_total{reason="cooldown"}`. **A revoke keeps the email while the cooldown can still match it** — the `invitation-expiry` CronJob erases a revoked row's PII once `created_at` is older than the cooldown (rev 2.53); otherwise the PII erase on revoke would defeat this guard. |
| PI-12 | **Per-tenant invite rate limit (§16 A41).** A tenant may create at most `INVITE_MAX_PER_TENANT_PER_HOUR` invitations (default 200, §12) in any rolling hour, counted over `pending_invitations.created_at`; beyond that, P-6 refuses with `429 invite_rate_limited`. This is a **churn/RP-thrash ceiling** set generously above legitimate bulk onboarding — it is **not** the seat bound (SEAT-1 caps concurrent active+pending at `licensed_seats`); it specifically caps the *rate of creation* so a compromised/misbehaving admin token can't drive unbounded Realm-Provisioner account churn or email volume. Checked in P-6 pre-flight before the RP call (§5.4 step 1a); advisory/best-effort, same rationale as PI-11. Refusals increment `iam_org_membership_invite_throttled_total{reason="rate_limit"}`; a sustained rate alerts (§11.2). |
| PI-10 | **Acceptance (I-3) is idempotent under webhook redelivery (§16 A37).** Acceptance is applied by the Event Consumer's **synchronous** call to I-3 on the Keycloak `REGISTER` webhook (PI-4) — a synchronous API call, **not** one of O&M's SQS consumers, so `processed_events` (EVT-4) does **not** cover it, and Keycloak/webhook redelivery can call I-3 more than once for the same user. This is safe by construction, not by luck: the acceptance branch matches the `pending` invitation `FOR UPDATE` and flips it to `accepted` in the same tx (PI-4), so a redelivery finds **no `pending` row** and takes the plain-add branch, where the `tenant_memberships` insert hits `uq_tm_active_user` and returns `409 member_already_exists` — no duplicate membership, and the queued `initial_tenant_roles`/`initial_dept_mappings` are applied **exactly once** (bound to the single pending→accepted flip, never re-applied). Recommended belt-and-braces: the Event Consumer passes the webhook's Keycloak `event_id` so I-3 can additionally dedup on `processed_events` like the SQS paths, making the no-op explicit rather than relying on the uniqueness-constraint bounce. |

#### `pending_tenant_events` (new, rev 2.41 — EVT-18, CD-50)

Lifecycle and billing events that reached the consumer before their tenant row existed. `iam.tenant.events` and `billing.events` are unordered, so a direct-paid signup's `TenantRealmReady` / `DirectPaidSignup` / `TenantConverted` from RP-2 routinely arrive before the Signup BFF's I-1. The consumer parks the envelope here and acknowledges it; I-1 replays the tenant's parked events in `occurred_at` order right after creating the row, and the `parked-events-replay` CronJob backstops it (§7.5 EVT-18).

```sql
CREATE TABLE pending_tenant_events (
  event_id    uuid        NOT NULL PRIMARY KEY,  -- envelope id (same key as processed_events)
  tenant_id   uuid        NOT NULL,              -- no FK: the tenants row does not exist yet
  event_type  text        NOT NULL,
  occurred_at timestamptz NOT NULL,              -- envelope time; replay order
  envelope    jsonb       NOT NULL,              -- the envelope exactly as consumed
  parked_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_pte_tenant_order ON pending_tenant_events (tenant_id, occurred_at, event_id);
CREATE INDEX idx_pte_parked_at    ON pending_tenant_events (parked_at);
-- ENABLE + FORCE RLS, tenant_isolation on app.tenant_id, REVOKE ALL FROM PUBLIC;
-- org_membership_app: SELECT, INSERT, DELETE; admin_readonly: SELECT.
```

Tenant-scoped like every domain table (RLS-1): the consumer parks and I-1 replays under the tenant's own GUC; only the CronJob's tenant listing and the stale gauge read across tenants, on the BYPASSRLS `sysPool`. No `record_version` — rows are only inserted and deleted. A row is deleted (claimed) in the same transaction that applies it, so a replay is exactly-once per parked row; a duplicate delivery of an already-parked event is a no-op (`ON CONFLICT (event_id) DO NOTHING`, and `processed_events` already holds its id).

#### `processed_events`

Composite PK `(event_id, consumer)`, `processed_at`, batched-delete pruning at 8-day retention. Read and written only through platform-events' `pkg/inbox` (`inbox.Store.Process` claims, `inbox.Store.Prune` prunes — §9.2 IDEMP-2), so `event_id` is `uuid`, the shape the inbox requires (every envelope ID is a UUID v7; `inbox.Store` rejects anything else).

```sql
CREATE TABLE processed_events (
  event_id     uuid NOT NULL,
  consumer     text NOT NULL,
  processed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (event_id, consumer)
);

CREATE INDEX idx_processed_events_prune ON processed_events (processed_at);
```

**Retention safety invariant (PE-1).** The dedup retention **must strictly exceed the maximum *main-queue* message lifetime of any broker whose events are deduplicated via `processed_events`** — otherwise an *in-window* duplicate (normal SQS redelivery, a retry storm, a visibility-timeout re-drive on the main queue) could be redelivered *after* its dedup record has been pruned and be processed twice. IAM's SQS queues retain messages for **7 days** (the SQS main-queue message-lifetime cap, HLD §9.3); the `processed_events` retention is therefore **8 days** — so `8 d > 7 d` (strictly greater) and the invariant holds for the main-queue path. **Scope note (§16 A63):** this bound governs the *main-queue* lifetime only, **not** the DLQ. A message can dwell in a `<queue>-dlq` up to 14 days and be **redriven** near that edge, i.e. *after* the 8-day dedup row is pruned — that beyond-window case is **not** covered by `processed_events` retention and is not meant to be. It is instead made safe by **value-level idempotency** (double-*delivery* is possible, double-*effect* is not): **IDEMP-4 / §16 A43**, backed by **EVT-14** (stale lifecycle-event skip), **PI-10** (acceptance idempotency), and **IDEMP-3** (membership UPSERT convergence). So `processed_events` is Layer 1 (cheap in-window dedup, bounded `8 d > 7 d`); the value-level guards are Layer 2 (correctness for out-of-window / DLQ-redrive duplicates). Raising the dedup window to cover the 14-day DLQ tail would be ≥15 days; the design deliberately chooses `8 d` + Layer 2 instead. Pruning is `inbox.Store.Prune` per consumer — batched deletes of rows with `processed_at` older than 8 days (`PROCESSED_EVENTS_TTL_DAYS`), looped until a short batch (`processed-events-prune` CronJob, §13.1) — driven by `idx_processed_events_prune`. **Reconciliation with HLD §9.3:** the HLD states dedup is "pruned after 7 days (SQS message lifetime cap)" — i.e. it sets the dedup retention *equal* to the 7-day SQS lifetime. That equal-7/7 case is the exact boundary this invariant closes (a message redelivered right at the lifetime cap could coincide with pruning), so this LLD deliberately refines the dedup retention to **8 days**; the HLD §9.3 figure should be updated to match (SQS lifetime = 7 d, dedup retention = 8 d). **If the SQS retention is ever raised** (SQS permits up to 14 days), the `processed_events` retention must be raised in lockstep to stay strictly greater — the two settings are coupled and must be changed together.

#### `rls_violation_log`

An **eleventh table**, not one of the ten domain tables — a sampled security-audit trail, not application state. Written only by `log_rls_violation()` (below), called from inside `rls_check_tenant()` on every RLS policy check.

```sql
CREATE TABLE rls_violation_log (
  id               bigserial   PRIMARY KEY,
  table_name       text        NOT NULL,
  row_tenant_id    uuid,
  app_tenant_id    uuid,
  violation_type   text        NOT NULL,   -- 'missing_or_invalid_guc' | 'cross_tenant_access'
  user_id          uuid,
  session_role     text        DEFAULT SESSION_USER,
  client_addr      inet        DEFAULT inet_client_addr(),
  application_name text        DEFAULT current_setting('application_name', true),
  query_text       text,
  occurred_at      timestamptz NOT NULL DEFAULT now()
);
```

`log_rls_violation()` is a **1%-sampled**, self-error-swallowing `INSERT` — a logging failure can never abort the caller's transaction. RLS itself is **disabled** on this table (`DISABLE ROW LEVEL SECURITY` / `NO FORCE ROW LEVEL SECURITY`) so the logger cannot recurse into its own policy check. This is the concrete mechanism behind **Layer 3** (§10, §20.7's "audit-tagged cross-tenant detection") and behind the `rls_violation_log` references elsewhere in this document (§10, §13, §15.7). **No automated pruning exists for this table today** — see §15.7 for the correction to that retention claim.

### 4.3 Row-Level Security

Per HLD §7.2 (Layer 2), every tenant-scoped table carries an RLS policy keyed on the `app.tenant_id` GUC. The same `rls_check_tenant` SECURITY DEFINER function and `rls_violation_log` table (§4.2) approach is used, with the identical fail-closed semantics (missing GUC → 0 rows; malformed GUC → 0 rows; cross-tenant write → `WITH CHECK` violation). `rls_check_tenant` reads the GUC via a small helper, `app_tenant_id()` — also `SECURITY DEFINER` — which wraps `current_setting('app.tenant_id', true)::uuid` in a `BEGIN ... EXCEPTION WHEN OTHERS THEN RETURN NULL` block, so a malformed (non-UUID) GUC value fails closed to `NULL` (0 rows) rather than raising an error that could otherwise be caught and worked around by a caller.

Tables with RLS enabled and `FORCE ROW LEVEL SECURITY` (scoped to the retained tenant-scoped tables after the decomposition — the group-mapping, delegation, and tender-ACL tables that used to appear here left with their services, ADR-0007):

```sql
ALTER TABLE tenants              ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_departments   ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_memberships   ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_roles         ENABLE ROW LEVEL SECURITY;
ALTER TABLE dept_memberships     ENABLE ROW LEVEL SECURITY;
ALTER TABLE dept_role_labels     ENABLE ROW LEVEL SECURITY;
ALTER TABLE pending_invitations  ENABLE ROW LEVEL SECURITY;
ALTER TABLE pending_tenant_events ENABLE ROW LEVEL SECURITY;   -- 000000
ALTER TABLE pending_audit_entries ENABLE ROW LEVEL SECURITY;   -- 000000: platform-audit's library-owned outbox table (rev 2.50)

-- FORCE on all
ALTER TABLE tenants              FORCE ROW LEVEL SECURITY;
-- ... (identical FORCE statements for all above)

-- DEFAULT DENY
REVOKE ALL ON tenants             FROM PUBLIC;
REVOKE ALL ON tenant_departments  FROM PUBLIC;
-- ... (all tenant-scoped tables)

-- Policy on each tenant-scoped table — BOTH clauses route through
-- rls_check_tenant (not a raw current_setting() comparison), so every
-- read AND write hits the same sampled-violation-logging path (§4.3):
CREATE POLICY tenant_isolation ON tenant_memberships
  USING      (rls_check_tenant(tenant_id, 'tenant_memberships'))
  WITH CHECK (rls_check_tenant(tenant_id, 'tenant_memberships'));
-- ... identical policies for all tenant-scoped tables
```

**Special case — `tenants` table RLS.** The `tenants` table itself has `tenant_id = id` (the row's PK is its own tenant ID). The RLS policy on `tenants` uses `id` as the GUC-match column, still through `rls_check_tenant` on both clauses:

```sql
CREATE POLICY tenant_isolation ON tenants
  USING      (rls_check_tenant(id, 'tenants'))
  WITH CHECK (rls_check_tenant(id, 'tenants'));
```

This means a caller can only read or write the `tenants` row for their own tenant — enforced at the DB level. The Realm Provisioner and operator tooling use the `org_membership_migrator` role (which has `BYPASSRLS`) for cross-tenant administrative reads.

**Tables without RLS:**

- `processed_events` — operational table, no `tenant_id`; accessed only under the service role.

*(Post-decomposition note: the previous entries for `departments` and `plans` are gone — those global catalogs are no longer in this database; they moved to the Catalog Service, which owns their access control. See the end-of-§4 relocation note.)*

**`platform_operator` role.** Operator-level writes (cross-tenant admin queries, owner reassignment O-7, feature-flag overrides O-4) use the `platform_operator` top-level role, validated in the service layer from `rc.Roles`. The DB role (`org_membership_app`) is unchanged — the service-layer check is the enforcement point for operator actions. (System-department and plan-catalog operator writes moved to the Catalog Service, ADR-0007 §4.)

**Provisioning writes and the RLS actor.** Internal provisioning endpoints (§5.3 #I-1 through #I-5) are called by the Event Consumer and Realm Provisioner with the **target tenant's** `x-tenant-id` and the reserved system principal `x-user-id` (`…00a1`, "iam-system"). This sets `GUCSet{UserID: system, TenantID: target}` so the INSERT's `WITH CHECK` passes for the new row. The system principal is accepted only on `/api/v1/internal/*` routes.

**Row-Level Security invariants:**

| # | Invariant |
|---|-----------|
| RLS-1 | Every tenant-scoped table (all those in the `ENABLE` list above, including `pending_invitations`, §16 A11) runs under `ENABLE` **+ `FORCE ROW LEVEL SECURITY`**, `REVOKE ALL … FROM PUBLIC` (default-deny), and a `tenant_isolation` policy — a **fail-closed** tenant-isolation posture (HLD §7.2 Layer 2). CI verifies `rowsecurity = true AND forcerls = true` for all of them (§4.4). Only `processed_events` is exempt — it carries no `tenant_id` and is controlled at the service/role layer (`trial_signup_ledger` is deliberately cross-tenant, CR-4). platform-audit's library-owned `pending_audit_entries` gets the same treatment from `000000_initial_schema` (rev 2.50), so `TestRLS_Case1` expects 9 FORCE-RLS tables. *(Pre-decomposition this clause also named `departments`; that global catalog moved to the Catalog Service and is no longer in this DB, so `processed_events` is now the sole exempt table here.)* |
| RLS-2 | A **missing or malformed `app.tenant_id`** GUC yields **zero rows** on read and permits **no writes**. Both the policy `USING` (`rls_check_tenant`) and `WITH CHECK` evaluate against `current_setting('app.tenant_id', true)`, which is `NULL` when unset/invalid → no row matches. Fail-closed by construction, not by application convention. |
| RLS-3 | Cross-tenant `INSERT`/`UPDATE` are rejected by the policy `WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid)` — a row whose `tenant_id` differs from the caller's bound tenant cannot be written (on `tenants`, the check is on `id`). |
| RLS-4 | Administrative **cross-tenant** access is available **only** through a role holding `BYPASSRLS` — `org_membership_migrator` (Realm Provisioner / operator tooling / migrations). The application role `org_membership_app` does **not** hold `BYPASSRLS` (CI-verified, §4.4). Operator *domain* actions (e.g. system-department writes) go through the service-layer `platform_operator` role check, not a DB bypass. |
| RLS-5 | Internal provisioning requests (§5.3 #I-1..#I-5) execute under the reserved **system principal** (`x-user-id = …00a1`, "iam-system") **and the target tenant's** `x-tenant-id`, so `GUCSet{UserID: system, TenantID: target}` makes the new row's `WITH CHECK` pass. On `/internal/tenants/:id/*` the target tenant is the path `:id` (IAPI-6); on I-1 it is `x-tenant-id`. The system principal is accepted **only** on `/api/v1/internal/*` routes — it never widens access on tenant-facing routes. |
| RLS-6 | **The `app.tenant_id` GUC is bound *transaction-locally* on every checkout — it can never leak across a PgBouncer-pooled backend (§16 A47).** The service runs under **PgBouncer transaction pooling** (§3), so a backend connection is returned to the pool at each transaction boundary and reused by a **different** request — possibly a different tenant. The GUC is therefore set with **`set_config('app.tenant_id', …, is_local => true)` (i.e. `SET LOCAL` semantics)**, which PostgreSQL **auto-resets at `COMMIT`/`ROLLBACK`** — it is **never** set at session scope (plain `SET`), which would persist on the backend and bleed one tenant's context into the next tenant's statement on that connection (a cross-tenant breach — the worst failure this system can have). This is enforced uniformly by `pgcommon.GUCSetFromContext` (§3), which binds the context tenant on **every** checkout: **writes** via `RunInTx`, and **reads too** — every read path (the I-8 hot path §6.2, P-4 list reads, all `pg.Query` calls) executes its statement inside a GUC-bound transaction/checkout, so a bare non-transactional query that could inherit a stale session GUC **does not exist** in this service. This closes the gap RLS-2 does not: RLS-2 fails **closed** on an *unset/malformed* GUC (0 rows), but the dangerous case under pooling is a *stale-but-valid* GUC from a prior tenant, which transaction-local scoping makes structurally impossible. **Verified**, not assumed: the §14.5 cross-tenant-no-leak test (Case 5) exercises exactly the pooled-reuse path (tenant A tx → return connection → tenant B tx on the same backend → B sees zero of A's rows and cannot write as A). CI additionally greps for a session-scoped `SET app.tenant_id` (non-`LOCAL`) as a forbidden pattern. |

### 4.4 Migrations

Forward-only, additive; column drops split across two releases. `postgres.MigrateSchema(ctx, dsn, log)` applies platform-events' outbox schema first (`outbox.ApplySchema` — `outbox_events`, `outbox_dead_letters`, left as the library defines them), then platform-audit's (`auditoutbox.ApplySchema` — `pending_audit_entries`, tracked in `platform_audit_schema_migrations`, rev 2.50), then the domain migrations (`RunMigrations`, a pgcommon `migrate.Runner` over the embedded `migrations/`), whose GRANTs on the outbox tables need them to exist; both run over the direct `MIGRATION_DATABASE_URL` under the runner's advisory lock. It runs once per release in the `cmd/migrate` Helm hook Job (§13.1); `cmd/server` runs it at startup only when `RUN_MIGRATIONS` is unset or true (local dev, tests). `migrate.ErrMigrationDirty` and `ErrVersionNotInSource` are wrapped with the next step to take (repair-and-force, or deploy the newer image / run the down migration). On-disk migrations: `000000_initial_schema` — the end-state consolidated before first deployment (§19.1) — `000011_plan_last_event_at` (rev 2.62), `000012_trial_plan` (rev 2.65), `000013_tenant_logo_key` (adds `tenants.logo_key text` with the `tenants_logo_key_scoped` CHECK, rev 2.73), and `000014_automation_principal_id` (adds `tenants.automation_principal_id uuid NULL` with partial index `idx_tenants_automation_principal_id`, rev 2.76), and `000015_tenant_roles_role_id` (drops `tenant_roles.role_code` and the `tenant_role` Postgres enum; adds `role_id uuid NOT NULL` with `uq_tenant_roles_user_role` partial index and `chk_tr_role_id_not_nil`; changes `pending_invitations.initial_tenant_roles` from `tenant_role[]` to `uuid[]` — ADR-0009 Option C, rev 2.78). It includes every table, constraint, index, trigger, RLS policy, and grant (CD-37 residency_mode, CD-50 pending_tenant_events, CR-4 trial_signup_ledger, MIG-10 migrator grants, MIG-8 audit_outbox RLS, MIG-11 sequence grants, BL-OQ-2 seats_last_event_at). New schema changes append numbered migrations after `000000`; the first is `000011_plan_last_event_at` (adds `tenants.plan_last_event_at`, the EVT-14 plan watermark, rev 2.62), numbered after the squashed `000001`–`000010` so no reused version number can be mistaken for an applied one. `org_membership_migrator` has `BYPASSRLS`. Same CI verification queries apply (no `BYPASSRLS` on `org_membership_app`, all tenant-scoped tables have `rowsecurity = true AND forcerls = true`).

**Decomposition drops (originally migrations 000013–000016, dev-stage; now folded into the single consolidated `000000_initial_schema` migration, §19.1).** The decomposition applied four table-group drops, in dev-stage where **nothing is deployed** — so they were **outright `DROP TABLE` / `DROP TYPE` statements, not the MIG-1 expand/contract split** (that discipline exists to protect a running deployment during rollout; with no live data or replicas there was no rollout to protect). Described below by their original incremental numbering for historical clarity — those numbers were squashed into `000000_initial_schema` and no longer exist as separate files on disk (see §19.1). Note: `000013` was subsequently reused for the live `000013_tenant_logo_key` migration (rev 2.73); the decomposition migration with that number was squashed and is not on disk:

- **000013 — Catalog extraction.** Drops `plans` and `departments` (and the `branding_level` ENUM); converts `tenants.plan`'s FK to the ENUM + `om:plans` app-level check and `tenant_departments`/`dept_memberships`' department FKs to `om:departments` app-level checks (ADR-0007 §4). Catalog Service now owns these tables (`iam-lld-catalog-service.md`).
- **000014 — Group Mapping extraction.** Drops `group_dept_role_mappings`, `group_tenant_role_mappings`, `group_dept_mappings` (Group Mapping Service, `iam-lld-group-mapping-service.md`).
- **000015 — Tender ACL extraction.** Drops `tender_acl_entries` (and the `tender_acl_level` ENUM); Tender ACL Service (`iam-lld-tender-acl-service.md`).
- **000016 — Delegation extraction.** Drops `delegations` (and the `delegation_scope` / `delegation_status` ENUMs) plus the `tenants.delegation_max_duration_days` / `delegation_review_window_days` columns; Delegation Service (ADR-0008, `iam-lld-delegation-service.md`).

In a post-deployment world these would follow ADR-0007 §12's `NOT VALID`→`VALIDATE`→cut-reads→soak→drop sequence; the dev-stage build collapses that to a single drop per group because there is no traffic to keep serving. The MIG invariants below still govern all **future** (post-launch) migrations, and the historical examples they cite (e.g. `idx_delegations_ends_at` in MIG-9a, `uq_tae_active_entry` in MIG-8) describe migrations that predate these drops.

**Migration invariants:**

| # | Invariant |
|---|-----------|
| MIG-1 | Schema migrations are **forward-only** and additive. A **destructive** change (column/table drop, type narrowing) is performed in a **separate, later release** — only after application code no longer reads or writes the object. This is the split-migration pattern applied to, e.g., the `tenant_roles.keycloak_group_name` removal (rev 0.22). *(The decomposition's four table-group drops are the dev-stage exception noted above — single-step drops, now folded into `000000_initial_schema`, §19.1.)* |
| MIG-2 | The **outbox** schema (`outbox.ApplySchema`) is applied **before** the **business** migrations (`RunMigrations`), both inside `postgres.MigrateSchema` (the `cmd/migrate` hook Job, or startup when `RUN_MIGRATIONS` is true). Ordering is fixed so the outbox tables exist before the domain migrations' GRANTs on them run. Since rev 2.50 platform-audit's `auditoutbox.ApplySchema` runs between the two, so `000000_initial_schema` finds `pending_audit_entries` (it fails otherwise). *(Corrected rev 2.18 — this row previously stated the reverse order, which the code does not use.)* |
| MIG-3 | **Only** `org_membership_migrator` holds `BYPASSRLS`. No other role — in particular the runtime application role `org_membership_app` — is granted it (CI-enforced counterpart of RLS-4). |
| MIG-4 | CI verifies that **every tenant-scoped table** retains `rowsecurity = true AND forcerls = true` (the durable check behind RLS-1). A migration that leaves a tenant-scoped table without FORCE RLS fails the pipeline. |
| MIG-5 | CI verifies that `org_membership_app` does **not** possess `BYPASSRLS`. A migration or grant that would confer it fails the pipeline (the enforcement gate behind MIG-3 / RLS-4). |
| MIG-6 | **Backward-compatible during rollout.** Every migration must be compatible with the **currently-deployed** application version for the duration of the rollout — the new schema works with old replicas, and the new code works with the pre-migration schema. This "expand" discipline is what makes MIG-1's split (add now, drop later) safe. |
| MIG-7 | **No blocking rewrites or long locks in production.** A migration must not require a full table rewrite or hold a long-lived exclusive lock (e.g. no `ADD COLUMN … DEFAULT <volatile>` rewrite on large tables, no bare `CREATE INDEX` on a hot table); such changes are decomposed into online-safe steps. |
| MIG-8 | **UNIQUE via concurrent index, then constraint.** A new `UNIQUE` constraint is introduced by `CREATE UNIQUE INDEX CONCURRENTLY` (non-transactional, no write lock) in one release, then promoted with `ALTER TABLE … ADD CONSTRAINT … USING INDEX` in a subsequent release — never a bare in-transaction `ADD CONSTRAINT UNIQUE` that locks the table. (Applies to the partial unique indexes such as `uq_dm_active_membership`; the `uq_tae_active_entry` example predates the Tender ACL extraction.) |
| MIG-9a | **Changing a partial index's `WHERE` predicate is a drop-and-recreate, never an `ALTER INDEX`** (Postgres has no in-place predicate change). This applied historically to `idx_delegations_ends_at` gaining `deleted_at IS NULL` (a migration that predates the Delegation extraction, 000016): `CREATE INDEX CONCURRENTLY idx_delegations_ends_at_new ON delegations (ends_at) WHERE deleted_at IS NULL AND status='active' AND ends_at IS NOT NULL;` then `DROP INDEX CONCURRENTLY idx_delegations_ends_at;` then rename the new one — both steps `CONCURRENTLY` so the expiry job's query plan never loses index coverage mid-migration (the old index keeps serving reads until the new one is confirmed built and valid). The predicate-change discipline itself still governs the retained tables' partial indexes. |
| MIG-9b | **Adding a `FOREIGN KEY` or a `CHECK` constraint to an already-populated table is `NOT VALID` first, `VALIDATE CONSTRAINT` second** — never a bare in-transaction `ADD CONSTRAINT` on a non-empty table, which takes a full table-scanning lock. Postgres supports `NOT VALID` identically for both constraint kinds: `ADD CONSTRAINT ... NOT VALID` adds the constraint instantly (new rows are checked immediately; existing rows are not yet verified) and `ALTER TABLE ... VALIDATE CONSTRAINT ...` in a following step scans existing rows under a lighter lock that doesn't block concurrent writes. Applies to `dept_memberships.fk_dm_tenant_membership` (§16 A15, a `FOREIGN KEY`) and `tenants.chk_cancelled_at_required` (§16 A24, a `CHECK`). |
| MIG-9 | **Mixed-replica serviceability.** A rolling deployment must remain fully serviceable while **old and new replicas run concurrently** against the migrated schema — a direct corollary of MIG-6; no migration step may break in-flight requests on not-yet-upgraded pods. |
| MIG-10 | **The sysPool role holds the privileges it uses, owner or not.** `org_membership_migrator` backs the BYPASSRLS sysPool (PUB-1, I-16, reconcilers, exporters). BYPASSRLS skips policies, not privileges, so when another role runs the migrations the migrator needs explicit grants. `000000_initial_schema` grants them per table, only on tables the migrator does not own: DML on each, SELECT only on `rls_violation_log` (the audit trail stays writable by `log_rls_violation()` alone), and nothing on `schema_migrations`. Sequences are covered by MIG-11. Default privileges give later tables made by the migrating role the same DML; a migration adding an audit-style table revokes what the sysPool must not have. A grant that cannot be made fails the migration; it is never skipped silently. The local compose migrates as the migrator, so it owns the schema (rev 2.46). `000000_initial_schema` also grants the migrator `SELECT, INSERT, UPDATE, DELETE` on platform-audit's `pending_audit_entries` the same way (no exception handler): the audit runner drains on the sysPool and the invitation-expiry CronJob enqueues on it (rev 2.50). |
| MIG-11 | **The runtime roles can draw from every sequence they use, owner or not.** Keyed outbox enqueues call `nextval('outbox_events_ordering_seq')` (platform-events migration 010) inside the business transaction. `000009_outbox_sequence_grants` grants `USAGE, SELECT` on it to `org_membership_app` and `org_membership_migrator`, each only when it is not the owner, and sets default privileges so sequences the migrating role creates later get the same. No `UPDATE` (`setval`). A grant that cannot be made fails the migration; only an absent sequence (an out-of-order dev bootstrap — `cmd/migrate` always applies the platform-events schema first) is skipped with a NOTICE. The default privilege also covers any later `serial`/`bigserial` sequence, so a migration adding an audit-style table whose sequence the app role must not draw from revokes it explicitly (as MIG-10 does for tables). The postgres test harness grants no sequences itself, so a missing grant fails CI (rev 2.52). |

### 4.5 Triggers — `updated_at` and optimistic-lock version

The same `touch_row()` function and `BEFORE UPDATE … WHEN (OLD.* IS DISTINCT FROM NEW.*)` trigger pattern is applied to all domain tables with `record_version` (scoped here to the retained tables — the triggers on the extracted group-mapping/delegation/tender-ACL tables left with their services):

```sql
CREATE OR REPLACE FUNCTION touch_row() RETURNS trigger AS $$
BEGIN
  NEW.updated_at     := now();
  NEW.record_version := OLD.record_version + 1;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_touch_tenants          BEFORE UPDATE ON tenants             FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();
CREATE TRIGGER trg_touch_tenant_dept      BEFORE UPDATE ON tenant_departments  FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();
CREATE TRIGGER trg_touch_tenant_mem       BEFORE UPDATE ON tenant_memberships  FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();
CREATE TRIGGER trg_touch_dept_mem         BEFORE UPDATE ON dept_memberships    FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();
CREATE TRIGGER trg_touch_dept_role_labels BEFORE UPDATE ON dept_role_labels    FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();
CREATE TRIGGER trg_touch_pending_invitations BEFORE UPDATE ON pending_invitations FOR EACH ROW WHEN (OLD.* IS DISTINCT FROM NEW.*) EXECUTE FUNCTION touch_row();  -- §16 A11
```

*(`tenant_roles`' trigger `trg_touch_tenant_roles` is defined inline in its own §4.2 block, as before. The triggers `trg_touch_gdrm` / `trg_touch_gtrm` / `trg_touch_gdm` / `trg_touch_delegations` / `trg_touch_tender_acl` are removed from this service — those tables were extracted, migrations 000014–000016.)*

`processed_events` does not carry `record_version` and is excluded.

**Trigger invariants:**

| # | Invariant |
|---|-----------|
| TRG-1 | Every table that carries `record_version` (all such tables in §4.2/§4.5, including `tenant_roles` whose trigger is defined inline in its own block and `pending_invitations`, §16 A11) **must** have a `touch_row()` `BEFORE UPDATE` trigger, and application code **must never** set or increment `record_version` itself — the trigger owns it (`NEW.record_version := OLD.record_version + 1`). The optimistic-lock `UPDATE … WHERE id = $1 AND record_version = $2` **reads** the version in the `WHERE` clause but never writes it in `SET`. |
| TRG-2 | On trigger-managed tables, `updated_at` and `record_version` are **database-managed** and **not client-controlled**: any client-supplied value for these two columns is overwritten by `touch_row()`. |
| TRG-3 | A **no-op `UPDATE`** (where `OLD.* IS NOT DISTINCT FROM NEW.*`) does **not** change `updated_at` or `record_version`, because the trigger's `WHEN (OLD.* IS DISTINCT FROM NEW.*)` clause suppresses it. Version/timestamp churn — and spurious optimistic-lock conflicts for concurrent readers — occur only on a genuine change. |

### Tables and invariants relocated by the decomposition

The four extractions (ADR-0007 `01-hld-delta-decomposition.md`; ADR-0008 `02-hld-delta-delegation.md`) removed seven tables from this service. They are **not silently deleted** — each, with its DDL, notes, and invariant family, now lives in its new owning service's LLD. This table is the trace so a reader of a pre-decomposition rev can find where each went:

| Dropped table | Migration | New owning service (LLD) | Invariant families relocated |
|---|---|---|---|
| `plans` | 000013 | **Catalog Service** (`iam-lld-catalog-service.md`, Document 2) | `PLAN-*` (plan catalog, PLAN-1/PLAN-4/PLAN-6, …) — note PLAN-6's `effective = planDefaults(plan) ⊕ tenants.feature_flags` merge rule is preserved; only `planDefaults`'s source became a cached read-through (`om:plans`), and `tenants.feature_flags` itself **stays on `tenants`** (ADR-0007 §4.1) |
| `departments` | 000013 | **Catalog Service** (`iam-lld-catalog-service.md`, Document 2) | global-department-catalog invariants (`is_system`/`is_active`, `chk_system_department_active`); the tenant-scoped join `tenant_departments` and its `TD-*` invariants **remain here** |
| `group_dept_role_mappings` | 000014 | **Group Mapping Service** (`iam-lld-group-mapping-service.md`, Document 3) | `GDRM-*` |
| `group_tenant_role_mappings` | 000014 | **Group Mapping Service** (`iam-lld-group-mapping-service.md`, Document 3) | `GTRM-*` (incl. `GTRM-6`/`chk_gtrm_no_member`, the parallel to TR-7's `chk_tr_no_member`) |
| `group_dept_mappings` | 000014 | **Group Mapping Service** (`iam-lld-group-mapping-service.md`, Document 3) | `GDM-*` |
| `tender_acl_entries` | 000015 | **Tender ACL Service** (`iam-lld-tender-acl-service.md`, Document 4) | `TAE-*` (incl. the grant-time membership check that replaced `fk_tae_tenant_membership`, ADR-0007 §9) |
| `delegations` | 000016 | **Delegation Service** (`iam-lld-delegation-service.md`, ADR-0008) | `DEL-1..DEL-14`; the per-tenant delegation settings (`delegation_max_duration_days`/`delegation_review_window_days`, formerly `tenants` columns) move to the Delegation Service's `delegation_tenant_settings` (ADR-0008 §2.1) |

**Dropped ENUMs** (§4.1): `branding_level` → Catalog Service; `tender_acl_level` → Tender ACL Service; `delegation_scope`, `delegation_status` → Delegation Service. **Retained shared ENUMs** `tenant_role` / `dept_role` still type both this service's columns and (independently, in their own schemas) columns on the relocated group-mapping tables; `tenant_plan` is retained as the bound on `tenants.plan`.

---
## 5. API Contract

**Endpoint-count reconciliation (post-extraction audit).** This LLD documents the Org & Membership (Core) service **after four service extractions**. The catalogue below is the *retained* surface; the arithmetic from the rev ~1.71 monolith is stated here so the count is auditable against ADR-0007 (`01-hld-delta-decomposition.md`) and ADR-0008 (`02-hld-delta-delegation.md`).

| Stage | Public | Internal (active) | Operator | Public (unauth.) | Undocumented | Total |
|---|---|---|---|---|---|---|
| **Monolith (rev ~1.71)** | 33 (P-1…P-33) | 12 (I-1…I-14, less retired I-6/I-7) | 7 (O-1…O-7) | 0 | 2 (`GET /api/v1/departments[/:id]`) | **~54** |
| **After ADR-0007** (Catalog + Group Mapping + Tender ACL waves) | 25 | 11 | 2 | 0 | 0 | **38** |
| **After ADR-0008** (Delegation wave) | 20 | 11 | 2 | 0 | 0 | **33** |
| **+ I-15** (new grant-time membership-existence check) | 20 | 12 | 2 | 0 | 0 | **34** |
| **+ P-34** (new MFA-reset trigger, §16 OQ-8/F6) | 21 | 12 | 2 | 0 | 0 | **35** |
| **+ I-16** (new subscription-lapse bulk read, §16 OQ-9/RP-C3) | 21 | 13 | 2 | 0 | 0 | **36** |
| **+ PUB-1** (new public, pre-login, unauthenticated tenant/realm resolution endpoint, IAM HLD §8.2.7) | 21 | 13 | 2 | 1 | 0 | **37** |
| **+ I-17** (tenant plan-context read for Entitlements Service, CD-13) | 21 | 14 | 2 | 1 | 0 | **38** |
| **+ I-18** (plan-change pre-flight check for Billing, CD-20) | 21 | 15 | 2 | 1 | 0 | **39** |
| **+ I-19** (assignee eligibility read for the Workflow Services, rev 2.30) | 21 | 16 | 2 | 1 | 0 | **40** |
| **+ P-35** (caller's own session context for the frontend SDK, rev 2.43) | 22 | 16 | 2 | 1 | 0 | **41** |

- **ADR-0007 removes 16:** Operator **O-1/O-2/O-3/O-5/O-6** (→ Catalog `iam-catalog-admin`) and the **2 undocumented `GET /api/v1/departments[/:id]` global reads** (→ Catalog); Public **P-14/P-15/P-16/P-17/P-29** (→ Group Mapping `iam-group-mapping`); Public **P-21/P-22/P-23** and Internal **I-12** (→ Tender ACL `iam-tender-acl`). `54 − 16 = 38`.
- **ADR-0008 removes 5 endpoint IDs** — Public **P-18/P-19/P-20/P-32/P-33** (→ Delegation `iam-delegation`) — **plus 2 internal delegation cron entry points** (delegation-expiry / review-sweep sweepers, not catalogue endpoints and so not in the ID count) **plus the two delegation-policy fields** `delegation_max_duration_days`/`delegation_review_window_days` dropped from **P-1/P-2** and from I-8 (the backing `tenants` columns move to the Delegation Service's `delegation_tenant_settings`, ADR-0008 §2.2/DLG-6/7). `38 − 5 = 33`. (This matches ADR-0008 §2.4's own "Core drops to **33** endpoint IDs.")
- **This LLD adds 1:** Internal **I-15** `GET /api/v1/internal/tenants/:id/members/:user_id/exists` — the grant-time membership-existence check the extracted Tender ACL and Delegation services consume in place of the composite membership FKs they lost across the DB split (ADR-0007 §6.5, ADR-0008 §6.3). `33 + 1 = 34`.
- **This revision adds 1 more:** Public **P-34** `POST /api/v1/tenants/:id/members/:user_id/reset-mfa` — the O&M-side trigger for RP-9 (§16 OQ-8, F6 of the RP↔O&M alignment review), confirmed O&M-owned by RP and previously held pending scheduling. `34 + 1 = 35`.
- **And 1 more still:** Internal **I-16** `GET /api/v1/internal/subscription-lapses` — the bulk read RP's own subscription-lapse sweep (RP-C3) polls in place of tracking `cancelled_at` itself (§16 OQ-9). `35 + 1 = 36`.
- **And 1 more still, outside the three-prefix model entirely:** Public-unauthenticated **PUB-1** `GET /api/v1/public/tenants/resolve` (§5.1/§5.4) — the pre-login tenant/realm-resolution lookup IAM HLD §8.2.7 (v1.49) assigns to Org & Membership, closing the previously-unstated realm-discovery gap in the HLD's §8.2.3/§8.2.4 login flows. `36 + 1 = 37`.
- **And 2 more (rev 2.21):** Internal **I-17** `GET /api/v1/internal/tenants/:id/plan-context` (Entitlements Service plan-context read, CD-13) and **I-18** `GET /api/v1/internal/tenants/:id/plan-change-check` (Billing SSO-downgrade pre-check, CD-20). `37 + 2 = 39`.
- **And 1 more (rev 2.30):** Internal **I-19** `GET /api/v1/internal/tenants/:id/members/:user_id/eligibility` (Workflow Services assignee eligibility read). `39 + 1 = 40`.
- **And 1 more (rev 2.72):** Internal **I-21** `GET /api/v1/internal/tenants/:id/members` (Notification member-id list). The live total is now 46.
- **And 2 more (rev 2.73):** Public **P-36** `POST /api/v1/tenants/:id/branding/logo/presign` and **P-37** `POST /api/v1/tenants/:id/branding/logo/confirm` (tenant logo upload). The live total is now 48.
- **And 3 more (rev 2.71):** Operator **O-8** `GET /api/v1/operator/tenants`, **O-9** `GET /api/v1/operator/tenants/:id/feature-flags` and **O-10** `GET /api/v1/operator/tenants/:id/members` (read-only operator-console routes). The rev 2.43 arithmetic below is unchanged; the live total at this revision is 44 retained routes plus I-20 = 45.
- **And 1 more (rev 2.33/2.44):** Internal **CR-4** `POST /api/v1/internal/trial-eligibility` (Signup BFF pre-signup email-hash gate). The live total is now 46.
- **After rev 2.72 (I-21), rev 2.73 (P-36, P-37):** Live total is 46 + 1 + 2 = **49**.
- **After rev 2.76 (I-23):** Live total is 49 + 1 = **50**.
- **With I-22 (owner contact) and the role-members read (`GET /api/v1/internal/tenants/:id/roles/:role_id/members`, ADR-0009):** Live total is 50 + 2 = **52**.
- **And 1 more (rev 2.43):** Public **P-35** `GET /api/v1/me/session-context` (the signed-in user's own tenant context, for the frontend SDK). `40 + 1 = 41`.

**Net retained Core public/internal/operator/public-unauthenticated endpoint-ID count = 35 + I-16 + PUB-1 + I-17 + I-18 + I-19 + P-35 + I-20 + O-8 + O-9 + O-10 + I-21 + P-36 + P-37 + CR-4 + I-23 + I-22 + role members = 52.** Retired IDs **I-6/I-7** (§16 A26) remain in the catalogue as struck-through historical rows and are not counted among active endpoints; extracted IDs are deleted, not renumbered — surviving IDs keep their monolith numbers.

> **Discrepancy noted (source-instruction conflict):** the extraction brief simultaneously lists **O-2** among the endpoints Catalog took *and*, in a §5.4 aside, asked its spec be retained. O-2 (`PATCH /api/v1/operator/departments/:id`) edits the **global `departments` catalog**, which is wholly owned by the Catalog Service after ADR-0007; the reconciliation above (and ADR-0008 §2.4's `38` baseline, which already excludes it) both treat O-2 as **removed**. Keeping an O-2 spec while removing O-2 from the catalogue would leave an orphaned spec for an endpoint Core no longer serves. **O-2 is therefore removed from both §5.3 and §5.4.** If Catalog genuinely left department-catalog writes in Core (it did not, per ADR-0007 §5), this is a one-line re-add.

### 5.1 Conventions

- All routes under `/api/v1`. Internal routes under `/api/v1/internal`. Breaking changes ship under `/api/v2`. The endpoint catalogue (§5.3) and specs write paths **in full** (`/api/v1/...`) so every row is unambiguous and copy-paste-exact.
- Every route runs behind `gincommon.ObservabilityMiddlewares` (panic recovery → request ID → tracing → correlation headers → metrics → logging → the 30s request deadline, innermost) and `NormalizeAuthErrors`; the `/api/v1` group adds `gincommon.ProtectedMiddlewares` (`RequireAuth → ContextMiddleware`), `GUCBridgeMiddleware` and `RequireJSONContentType` (415 `unsupported_media_type`), then per-prefix gates (`RequireActiveTenant`/active-member on `/tenants`, `RequireActiveTenant` on `/me` (P-35 checks membership status itself, §5.4), `RequireOperatorRole` on `/operator`, `RequireInternalCaller` on `/internal` — iam-system on every route, commercial-system on I-11/I-17/I-18, llm-system on I-8, notification-system on I-21/I-17/I-9/I-8, ingestion-system on I-17, token-issuer-system on I-17/I-8). PUB-1 and the `/healthz`/`/readyz` probes are registered outside the protected group; `/metrics` is on its own `METRICS_PORT` listener. Request bodies are capped at 1 MB.
- Service **trusts gateway-injected headers** `x-user-id`, `x-tenant-id`, `x-tenant-roles` under mesh mTLS. No JWT parsing.

**Four route prefixes with distinct auth models:**

| Prefix | Callers | Auth mechanism | Gateway routing |
|--------|---------|---------------|-----------------|
| `/api/v1/*` | Authenticated tenant users | Gateway injects `x-user-id`, `x-tenant-id`, `x-tenant-roles` from validated JWT | Public Envoy |
| `/api/v1/me/*` (rev 2.43, P-35 only) | Authenticated tenant users, about themselves | Same as `/api/v1/*`; the route takes no tenant/user parameter at all — the caller **is** `x-tenant-id`/`x-user-id` (API-1) | Public Envoy, same route and gateway policy (JWT + `ext_authz`) as `/api/v1/*` — the chart's `PathPrefix /api/v1` HTTPRoute already covers it |
| `/api/v1/internal/*` | In-mesh services only (Realm Provisioner, Event Consumer, LLM Service, Signup BFF; **plus the extracted Tender ACL and Delegation services, which call I-15**) | Mesh mTLS + NetworkPolicy; no JWT required; `x-tenant-id` set to target tenant | Internal Envoy only; NetworkPolicy blocks external access |
| `/api/v1/operator/*` | Human operators / operator tooling | Gateway validates JWT, asserts `platform_operator` Keycloak role, injects `x-tenant-roles: platform_operator` | Separate gateway route; requires `platform_operator` role claim in token |
| `/api/v1/public/*` (new, PUB-1 only, §8.2.7) | Anonymous, pre-authentication browser | **None.** No JWT, no gateway-injected headers of any kind — the request carries no identity because none exists yet | Public Envoy, routed straight past `ext_authz`/AuthZ Enrichment — the same carve-out already granted to Keycloak's own `/auth`/`/token` (IAM HLD §4.2) |
- Content type `application/json`. Timestamps RFC 3339 UTC. Errors via `gincommon.ErrorResponse`.
- **Input validation**: `slug` against regex; `default_locale` and `locale` against BCP-47; `role_level` and `role_code` against ENUM values; all UUIDs must be valid v4/v7. *(Removed post-extraction: the `scope` ENUM check — delegation, → `iam-delegation`; the `access_level`/`tender_acl_level` ENUM check and P-22's `expires_at`/`reason` rules — tender ACL, → `iam-tender-acl`.)*
- Mutation responses include `record_version` and `updated_at` for optimistic-lock round-tripping.

**API invariants:**

| # | Invariant |
|---|-----------|
| API-1 | The service **never trusts `tenant_id`, `user_id`, or role information supplied in the request body**. Identity and authority come **exclusively** from the gateway-injected headers `x-tenant-id`, `x-user-id`, `x-tenant-roles` (under mesh mTLS) and the derived request context — the service does no JWT parsing. Any such field appearing in a body is ignored for authorization, RLS scoping (`app.tenant_id` GUC), and row ownership. |
| API-2 | On tenant-facing (`/api/v1/*`) and operator routes, a tenant identifier in the **URL path or body** (e.g. `/api/v1/tenants/:id`) is **never** the authority — the effective tenant is always the header-derived `x-tenant-id` bound to `app.tenant_id`. A path value that disagrees is rejected `403 INSUFFICIENT_ROLE` by `RequirePathTenantMatch` on the `/tenants/:id` route group before any query (rev 2.32), and could not widen access regardless: RLS returns zero rows on read and `WITH CHECK` rejects on write (RLS-2/RLS-3). **`/api/v1/internal/tenants/:id/*` is the exception (IAPI-6, rev 2.31): there the path tenant is authoritative.** Both the path and `x-tenant-id` are set by the same trusted in-mesh caller there, so trusting the path grants nothing the header did not, while trusting the header turned a caller's header bug into a silent wrong answer. Internal routes without a path tenant keep `x-tenant-id` (I-1, I-16); I-8 binds `?tenant_id=`. |
| API-3 | Mutations are optimistic-lock guarded: the client round-trips `record_version` (from the prior read/response), the handler applies `… WHERE id = $1 AND record_version = $2`, and a mismatch returns `409 optimistic_lock_conflict`. `record_version` / `updated_at` are DB-managed (TRG-1/TRG-2); a client cannot set them directly. |

### 5.2 Authorization rules per route

**Tenant-level reads** (membership list, department list) are available to any authenticated member of that tenant. **Tenant admin actions** (add/remove users, change roles, department activation) require `tenant_admin` or `tenant_owner`. *(Group-mapping configuration, tender-ACL management, and delegation create/cancel authorization rules moved out with their endpoints — to `iam-group-mapping`, `iam-tender-acl`, and `iam-delegation` respectively.)*

**Internal routes** (`/api/v1/internal/*`) are reachable only from in-mesh service callers (NetworkPolicy blocks all external access). The system principal (`…00a1`) is accepted only on internal routes. **I-15** is additionally reached by the extracted Tender ACL and Delegation services on their grant-time write paths.

**Operator routes** (`/api/v1/operator/*`) are for human operators using the admin portal or CLI tooling. The gateway validates their JWT and asserts the `platform_operator` Keycloak role before forwarding. The service reads `rc.Roles` and enforces `platform_operator` at the handler level — no request reaches the DB layer without this check passing. The DB role remains `org_membership_app`; authorization is service-layer only.

**Public, unauthenticated routes** (`/api/v1/public/*`, currently PUB-1 only) require **no** authentication and authorize nothing tenant- or user-scoped — there is no tenant or user yet to scope to. See §5.3/§5.4 for the endpoint and PUBRES-1/PUBRES-2 for what keeps this safe (input trust, anti-enumeration).

**Authorization invariants:**

| # | Invariant |
|---|-----------|
| AUTH-1 | Tenant-level **read** operations (membership/department listings, tenant details) require an **active** `tenant_membership` in the **target** tenant. A `suspended`/`left` membership grants no read access (M-1/TM-9), and cross-tenant reads are impossible under RLS (RLS-2/RLS-3). |
| AUTH-2 | Tenant-**administrative** mutations (add/remove users, change roles, department activation) require `tenant_admin` **or** `tenant_owner`. **Exception (rev 2.58, HLD §6.4):** granting or revoking `tenant_owner` or `tenant_admin` — via P-28, or `initial_tenant_roles` on P-6 — requires `tenant_owner`, and so does suspending or reactivating (P-7), removing (P-8), resolving a blocked removal or demotion for (P-26), or resetting the MFA of (P-34) a member who currently holds either role; otherwise `403 insufficient_role`. |
| AUTH-5 | The reserved **system principal** (`iam-system`, `…00a1`) is accepted **only** on `/api/v1/internal/*` routes; it is rejected on tenant-facing and operator routes and never widens access (RLS-5). |
| AUTH-6 | All `/api/v1/operator/*` routes require the `platform_operator` role, enforced at the **handler layer** (`rc.Roles`) **before any database interaction** — no operator request reaches the DB without the check passing. The DB role stays `org_membership_app`; there is no DB-level privilege escalation for operators. |
| AUTH-8 | **Privilege reduction triggers an active-session revocation, backstopped by a documented TTL bound (§16 A46).** A P-7 suspend, a P-8 tenant removal, or a P-28 reconcile that revokes an elevated role **commits its O&M state change first** (that change is authoritative and immediate for O&M's own authz: I-8 filters on active membership / current grants, and the `om:memberships` key is evicted post-commit), then makes a **best-effort, fail-open** call to the Realm Provisioner to revoke the user's Keycloak sessions + tokens for the tenant realm (`RevokeUserSessions`, §18.3), so a still-live token can't outlast the change. It is deliberately **not** a hard synchronous dependency (a security freeze must never be blockable behind an RP outage — same posture as the suspend delegate-impact check, WFI-13): on RP `5xx`/timeout the change still stands, `iam_auth_session_revoke_failed_total` is incremented (§11.2), and the **guaranteed** cutoff falls back to the TTL bound — **≤ the Keycloak access-token lifetime + the 300 s `om:memberships` cache TTL** — after which no downstream can still see the stale privilege. The active revocation is a **latency optimization** over that floor, not a new correctness dependency; the floor is the same eventual-consistency bound the platform already lives with, now stated explicitly. Keycloak **hard-deletion** (the I-5 user-delete path) already kills sessions at the identity layer (§15.2.2 "all active sessions expire"), so that path needs no extra call. (Durably-reconciled revocation — a `realm_sync_pending`-style marker — is a possible future tightening if the threat model needs sub-TTL *guaranteed* cutoff; deferred, since the TTL floor already bounds exposure.) |
| AUTH-7 | **`platform_operator` authority is not gated on the gateway alone (§16 C1) — but of the layers below, only (2) is verified as actually enforced by this repo today.** **(1) network** — the intent is that operator routes be served only on a separate operator ingress, unreachable from the public tenant Envoy; **this is not currently modeled in `deploy/helm/`** (§10.2) — the chart's one `NetworkPolicy` ingress rule covers the whole service port with no operator/public split, so this layer is an operational expectation to confirm with the platform team, not a guarantee this repo enforces. **(2) handler** — `platform_operator` is re-checked from `rc.Roles` before any DB access (`RequireOperatorRole`, AUTH-6) — this is real, verified, and holds regardless of network path. **(3) header hygiene at the gateway** — the boundary O&M *depends on but does not itself enforce*: the gateway **strips any client-supplied `x-tenant-roles`/`x-user-id`/`x-tenant-id` headers** and sets them **only** from validated JWT claims, sourcing `platform_operator` **only** from the operator IdP/realm — a gateway/platform-security configuration confirmed by that team against this written contract, not something O&M's own code or Helm chart can verify. **Practically, (2) is the layer actually standing guard today**; (1) and (3) are contract expectations on other teams/infrastructure that this repo has not itself codified. |
| AUTH-9 | **Service-account subjects are non-members and non-grantable — the O&M half of the reserved-principal guarantee (HLD §5.8/§6.1/§11.7, Realm Provisioner §2.5/RP-17, Token Service).** The per-tenant automation principal (the `platform-automation`, `service_account`-typed Keycloak client) is minted directly by the Realm Provisioner and **never flows through this service's invite/registration paths** (P-6, I-3), so it acquires **no `tenant_memberships` row**. Because every role grant carries a composite FK to `tenant_memberships` (`fk_tnr_tenant_membership` on `tenant_roles` (TR-8), `fk_dm_tenant_membership` on `dept_memberships` (DM-4) — "grant cannot exist without membership"), a non-member principal is **structurally unable to hold any tenant-level or department-level role** — no `tenant_admin`/`tender_admin`/`approver`, and no tenant-admin action can grant it one. As defense-in-depth, the membership-create (P-6/I-3) and role-grant (P-10/P-28) handlers additionally **reject a subject that resolves to a `service_account`-typed Keycloak principal** with `403 service_account_not_grantable` before any write. The "automation can never approve, and a tenant cannot raise it" guarantee is thus enforced by the principal's *type* plus the membership FK, never by a configuration value. |

*(Retired at this revision: **AUTH-3** — tender-ACL management authorization moved to `iam-tender-acl`; **AUTH-4** — delegation self-service/cancel authorization moved to `iam-delegation`. IDs are not reused.)*

### 5.3 Endpoint catalogue

#### Public routes

| # | Method & path | Purpose | AuthZ | Cached |
|---|---|---|---|---|
| P-1 | `GET /api/v1/tenants/:id` | Tenant details (name, `display_name` (same as `name`), slug, `logo_key` (S3 key, null when none, kept across a downgrade), `branding_enabled` (effective `custom_branding` ≠ none: hide the logo when false), plan, locale, `mfa_freshness_seconds`; `read_only_until` for a cancelled tenant, rev 2.58; branding fields rev 2.73). `Cache-Control: no-store` | same-tenant member | yes |
| P-2 | `PATCH /api/v1/tenants/:id` | Update tenant name, locale, local_accounts_enabled, `mfa_freshness_seconds` (§16 A20) | tenant_owner | invalidates |
| P-3 | `GET /api/v1/tenants/:id/departments` | List active departments for tenant | same-tenant member | yes |
| P-4 | `GET /api/v1/tenants/:id/members` | List tenant members (name, role, status) — **cursor-paginated** (§5.4 P-4, §16 A4) | same-tenant member | no — the CACHE-10 page-1 cache was never built; `om:members:{tenant}:50` is invalidation-only |
| P-5 | `GET /api/v1/tenants/:id/members/:user_id` | Single member record | same-tenant member | yes |
| P-6 | `POST /api/v1/tenants/:id/members` | **Invite** a user (two-step invite→accept, §16 A11): stages a `pending_invitations` row + Realm-Provisioner user creation, returns `202`; membership is created on acceptance (I-3, §8.10). **Gated by the seat hard cap** over active **+ pending** (§4.2 SEAT-1, §16 A10/A11); `409 seat_limit_reached` at/above `licensed_seats` | tenant_admin/owner | invalidates seat-usage |
| P-7 | `PATCH /api/v1/tenants/:id/members/:user_id` | Suspend/reactivate a membership (`status` only — role grants moved to P-28, §16 A14) | tenant_admin/owner; suspending or reactivating a `tenant_owner`/`tenant_admin` is owner-only (rev 2.58) | invalidates |
| P-8 | `DELETE /api/v1/tenants/:id/members/:user_id` | Remove user from tenant (soft) — **gated by the delegate-impact pre-check** (§8.8, §16 C2); `409 workflow_resolution_required` if the user is delegate on active workflows | tenant_admin/owner; removing a `tenant_owner`/`tenant_admin` is owner-only (rev 2.58) | invalidates |
| P-9 | `GET /api/v1/tenants/:id/departments/:dept_id/members` | List dept members at each role level | same-tenant member | yes |
| P-10 | `PUT /api/v1/tenants/:id/departments/:dept_id/members/:user_id` | Assign user to department at role level. **A `role_level` decrease is gated by the department-scoped delegate-impact check** (§8.8.4, WFI-9/WFI-12); promotions are never gated | tenant_admin/owner | invalidates |
| P-11 | `DELETE /api/v1/tenants/:id/departments/:dept_id/members/:user_id` | Remove user from department — **gated by the department-scoped delegate-impact check** (§8.8.4); `409 workflow_resolution_required` if the user is delegate on a `scope='department'` delegation for this department with active workflows | tenant_admin/owner | invalidates |
| P-12 | `GET /api/v1/tenants/:id/roles` | List tenant role catalog | same-tenant member | yes |
| P-13 | `PATCH /api/v1/tenants/:id/roles/:role_code` | Update the role's `display_name` (presentation label — the only mutable field, DRL-1; operates on `dept_role_labels`) | tenant_admin/owner | invalidates |
| P-24 | `POST /api/v1/tenants/:id/departments` | Activate a global-catalog department for this tenant (creates the `tenant_departments` row, `is_active=true`) | tenant_admin/owner | invalidates |
| P-25 | `PATCH /api/v1/tenants/:id/departments/:dept_id` | Deactivate (`is_active=false`) or reactivate (`is_active=true`) the tenant's department activation | tenant_admin/owner | invalidates |
| P-26 | `POST /api/v1/tenants/:id/users/:user_id/removal-resolution` | Resolve a blocked removal, demotion, or department removal — `replace_delegate` or `stop_workflows` (§8.8.3/§8.8.4) | tenant_admin/owner; owner-only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58) | invalidates |
| P-27 | `GET /api/v1/tenants/:id/seat-usage` | Active-user count, `licensed_seats` (§5.4, §16 A10) | tenant_admin/owner | yes (short TTL) |
| P-28 | `PUT /api/v1/tenants/:id/members/:user_id/roles` | Full-replacement reconcile of a user's tenant-level roles — supports multiple simultaneous roles (§5.4, §16 A14); `422 last_owner_removal` if it would leave zero active `tenant_owner`s | tenant_admin/owner; a delta in `tenant_owner`/`tenant_admin` is owner-only (AUTH-2, rev 2.58) | invalidates |
| P-30 | `GET /api/v1/tenants/:id/invitations` | List outstanding (pending) invitations for the tenant — complements `seat-usage`'s `pending_invitations` count (§5.4, §16 A11); `?include_terminal=true` for an audit view | tenant_admin/owner | no (small, fast-changing set) |
| P-31 | `DELETE /api/v1/tenants/:id/invitations/:invitation_id` | Revoke a still-pending invitation — frees the seat and deletes the not-yet-activated Keycloak user (§5.4, PI-6, §16 A11); `404 invitation_not_found` if already terminal | tenant_admin/owner | invalidates seat-usage |
| P-34 | `POST /api/v1/tenants/:id/members/:user_id/reset-mfa` | Reset a member's MFA — clears TOTP/WebAuthn credentials via the Realm Provisioner (RP-9), forcing re-enrollment on next login (§16 OQ-8/F6). **Fail-closed**: an RP outage returns `503 realm_provisioner_unavailable`, never a silent no-op. Emits `MFAReset` (§7.3) for the Audit Log consumer | tenant_admin/owner; owner-only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58) | no |
| P-35 | `GET /api/v1/me/session-context` | The signed-in user's own tenant context — `roles`, `departments`, `plan`, `feature_flags`, `read_only` exactly as AuthZ Enrichment injects them, plus `mfa_freshness_seconds`, `locale`, `slug` (rev 2.45) and `read_only_until` (cancelled tenants only, rev 2.58) — for the frontend SDK (§5.4, rev 2.43). No parameters: the caller is `x-tenant-id`/`x-user-id` | any active member (self only, by construction) | yes — reads `om:memberships` (I-8) + `om:tenant`; no key of its own |
| P-36 | `POST /api/v1/tenants/:id/branding/logo/presign` | **Tenant logo upload, step 1 (rev 2.73).** Body `{content_type, byte_size}`; `image/png`\|`image/jpeg` only (rev 2.75; webp and SVG refused), 1..1 048 576 bytes. Branding readers (Notification etc.) show the logo only when I-17 `branding_enabled && logo_key != null`. Returns `{upload_url, object_key, expires_in}`: a presigned S3 PUT for a fresh `tenants/<tenant_id>/branding/logo-<uuid>`, signed for that exact Content-Type and length. `400 invalid_content_type`/`invalid_byte_size`; `403 insufficient_role`; `403 feature_not_entitled` (effective `custom_branding` is `none`); `503 catalog_unavailable`/`dependency_unavailable` | tenant_owner, tenant_admin | no |
| P-37 | `POST /api/v1/tenants/:id/branding/logo/confirm` | **Tenant logo upload, step 2 (rev 2.73).** Body `{object_key}` (the key P-36 returned). HEADs the object (exists, allowed type, ≤ 1 MB), writes `tenants.logo_key`, emits `TenantSettingChanged(setting=logo_key)` and the `config.tenant_setting.changed` audit entry in one transaction, evicts `om:tenant:{tenant}`, deletes the replaced object (best effort). Returns the tenant (`TenantResponse`, 200; a replay for the current logo is a no-op). `400 invalid_object_key`; `403` as P-36; `422 logo_object_not_found`/`invalid_logo_object` | tenant_owner, tenant_admin | invalidates |

*Removed from Public (extracted): **P-14/P-15/P-16/P-17/P-29** group-mappings → `iam-group-mapping`; **P-18/P-19/P-20/P-32/P-33** delegations → `iam-delegation`; **P-21/P-22/P-23** tender ACL → `iam-tender-acl`.*

#### Internal routes

| # | Method & path | Caller | Purpose | Cached |
|---|---|---|---|---|
| I-1 | `POST /api/v1/internal/tenants` | Realm Provisioner / Signup BFF | Provision a new tenant row | invalidates |
| I-2 | `PATCH /api/v1/internal/tenants/:id` | Realm Provisioner | Set `realm_id`, `realm_type='dedicated'` (§16 A22), and `keycloak_shard` (§16 A23, T-12) after dedicated realm provisioning — all together | invalidates |
| I-3 | `POST /api/v1/internal/tenants/:id/members` | Event Consumer | Add user membership from Keycloak `REGISTER` event — now also the **invitation-acceptance** path (§16 A11, §8.10): if a matching `pending_invitations` row exists, flips it to `accepted` and applies the queued `initial_tenant_roles`/`initial_dept_mappings` in the same tx (PI-4); plain add otherwise | invalidates |
| I-4 | `PATCH /api/v1/internal/tenants/:id/members/:user_id` | Event Consumer | Update membership `status` from a Keycloak lifecycle event; tenant-role changes from Keycloak realm-role events reconcile via the same internal path as P-28 (§16 A14) | invalidates |
| I-5 | `DELETE /api/v1/internal/tenants/:id/members/:user_id` | Event Consumer | Soft-delete membership (user deleted in Keycloak) — **not** gated by the delegate-impact pre-check (DEC-1): the identity is already deleted upstream, so `ProvisioningService.DeleteMember` completes the cascade and makes no Workflow call (TM-12) | invalidates |
| ~~I-6~~ | ~~`POST /api/v1/internal/tenants/:id/quotas/:type/increment`~~ | — | **Retired (§16 A26).** Metered quota tracking is out of scope for Org & Membership (HLD §10.6: "IAM does not count tokens or requests itself"); this endpoint moves to the Usage & Metering Service's own API. ID left retired, not reused or renumbered. | — |
| ~~I-7~~ | ~~`GET /api/v1/internal/tenants/:id/quotas`~~ | — | **Retired (§16 A26).** Same rationale as I-6 — quota-state reads belong to Usage & Metering, not O&M. | — |
| I-8 | `GET /api/v1/internal/users/:id/memberships` | **AuthZ Enrichment (hot path)**; LLM Workers (`llm-system`, principal re-read per section, rev 2.69); Notification router (`notification-system`, rev 2.74); Platform Token Issuer (`token-issuer-system`, rev 2.79) | Full membership context for header injection — **four-table join** since the `delegations` extraction (§5.4, ADR-0008 §14). **Rev 2.76:** when no membership row exists, checks `tenants.automation_principal_id`; returns `{is_automation_principal:true, roles:[], departments:[], feature_flags:[]}` for the automation caller instead of 404 (AUTH-9 — no membership row by design). **Fresh read (rev 2.79, IAPI-7):** with `Cache-Control: no-cache` the answer comes from the database with no cache and carries `X-Read-Consistency: fresh`. | yes (Valkey) |
| I-9 | `GET /api/v1/internal/tenants/:id/locale` | LLM Service; Notification router (`notification-system`, rev 2.74) | Tenant default locale for system prompt assembly | yes |
| I-10 | `POST /api/v1/internal/tenants/:id/dept-memberships` | Event Consumer | Apply SAML group assertion → dept memberships **and additively grant matched tenant-level roles** (§8.5, GTRM-4). **Group→role/dept resolution now sourced from the Group Mapping Service** (`POST /internal/tenants/:id/group-resolution`, results cached under `om:grm`/`om:gdm`/`om:gtrm`, 600 s TTL) rather than local mapping-table `SELECT`s (ADR-0007 §6.2); Core still **writes** `dept_memberships`/`tenant_roles` and emits the same `DepartmentMembershipGranted`/`TenantRoleGranted` events | invalidates |
| I-11 | `GET /api/v1/internal/tenants/:id/seat-usage` | Billing Service | Same data/handler as P-27 — Billing's pre-check before committing a seat-count reduction (HLD §8.10.5/§16 A10) | yes (short TTL) |
| I-13 | `POST /api/v1/internal/tenants/:id/tenders/:tender_id/assignee-override` | **Workflow Service** | **Assignee-override validate-and-emit** (§16 A55/A32(d)): the Workflow Service's call to have O&M **authorize + validate** a node reassignment and, on success, **emit `TenderAssigneeOverridden`** (§7.3). Body `{ new_user_id, department_id, required_level, actor_id }` — the node's required `(department, level)` is supplied by Workflow (O&M does not know node requirements). O&M checks the **actor holds `tender_admin`, `tenant_admin`, or `tenant_owner`** (`403 insufficient_role` otherwise — Tender HLD §10.3 v0.10, TND-Q4 confirmed 2026-11-04) and the **new assignee is an active member holding `required_level` in `department_id`** (`422 assignee_ineligible` otherwise, §16 A62); on pass it emits the event (outbox) and returns `200 {eligible:true}`. **O&M persists nothing** — the `assignee_overrides` record is Workflow-execution state the Workflow Service owns (§2.2, A32(d), OVR-1). *Not extracted: this is an event-emit, not the tender-ACL table.* | emits event; no persistence |
| I-14 | `GET /api/v1/internal/tenants/:id/mfa-freshness` | **AuthZ Enrichment** | **(§16 A72) — closes AuthZ Enrichment's `§16 AE-16`.** Modeled directly on **I-9**'s shape: a lightweight, tenant-scoped internal GET reading the `om:tenant` cache (cache-miss falls through to Postgres, CACHE-9) and returning `{ mfa_freshness_seconds }`. This is the **authoritative** read path for the Approver step-up gate — distinct from `I-8`'s informational passthrough copy of the same field, which rides a 300 s per-user snapshot `P-2` does not evict (§16 A52/T-10) and so is unsuitable for a security-relevant freshness check. No new cache key, no new invalidation — `P-2`'s existing `om:tenant` eviction on write already keeps this current. | yes (via `om:tenant`) |
| **I-15** | `GET /api/v1/internal/tenants/:id/members/:user_id/exists` | **Tender ACL Service · Delegation Service (×2)** | **Grant-time membership-existence check (new, §5.4).** Returns `{ active, tenant_membership_id }` for the `(tenant, user)` pair — `active:true` with the membership id when an active `tenant_memberships` row exists, `active:false` (id `null`) otherwise. Replaces the composite membership FKs the extracted services lost across the physical DB split: the **Tender ACL Service** calls it once at grant time (P-22-equivalent) to populate `tender_acl_entries.tenant_membership_id` (ADR-0007 §6.5, sibling `iam-lld-tender-acl-service.md` §7.6.2); the **Delegation Service** calls it **twice** — once per delegation party — to populate `delegations.{delegator,delegate}_membership_id` (ADR-0008 §6.3). Write-path only; never on I-8, I-12, or any authorization hot path. | yes (short TTL) |
| **I-16** | `GET /api/v1/internal/subscription-lapses` | **Realm Provisioner (RP-C3)** | **Bulk subscription-lapse read (new, §16 OQ-9/RP-C3).** Returns every tenant with `status='cancelled'` whose `cancelled_at` is older than `SUBSCRIPTION_GRACE_DAYS` (default 30, §12) — `{ tenants: [{ tenant_id, realm_id, realm_type, cancelled_at }] }`. RP's own lapse sweep polls this in place of tracking cancellation timestamps itself, since O&M's `iam.tenant.events` production carries no cancellation data. Cross-tenant by design — the **only** internal route not scoped under `/tenants/:id`, and the only one served against the BYPASSRLS `sysPool` rather than the RLS-scoped app pool (same pool the reconciler jobs and business-metric exporters already use). O&M computes the grace-period math so the rule is single-sourced. Self-idempotent: a tenant RP has suspended drops off the next poll on its own. | no (cross-tenant; not cacheable per-tenant) |
| **I-17** | `GET /api/v1/internal/tenants/:id/plan-context` | **Entitlements Service; Notification router (`notification-system`, rev 2.74); LLM Ingestion Service (`ingestion-system`, rev 2.77 — I4, erasure check)**; Platform Token Issuer (`token-issuer-system`, rev 2.79) | **Tenant plan-context read (new, CD-13).** Returns `{tenant_id, slug, display_name, logo_key, plan, status, licensed_seats, feature_flags, residency_mode, record_version}` (`slug`, `display_name`, `logo_key` added in rev 2.72 for Notification, C-IAM-6; `logo_key` is the S3 key of the tenant logo, `null` when none, since rev 2.73; `branding_enabled` (rev 2.73) is the effective `custom_branding` ≠ none and readers must not show `logo_key` when it is `false`) + `trial_ends_at` (**only** when `status ∈ {trial, trial_expired}`; key omitted otherwise) from the `om:tenant` cache (same cache key P-2 evicts). `feature_flags[]` is the per-tenant operator override delta (O-4); `commercial-entitlements` merges it with the plan baseline to form the effective feature set (plan defaults ∪ tenant delta, sorted/deduped). Changes made via O-4 propagate to `commercial-entitlements` via `TenantSettingChanged` on `iam.tenant.events` → `tenant-entitlements-q`, triggering a Recompute. Entitlements calls this on every `billing.events` / `iam.tenant.events` event it consumes to re-derive the effective entitlement set, since I-8 is per-user and P-1 is tenant-facing. Response is always current-state (cache-through on miss). Auth: `RequireInternalCaller()` — iam-system (all internal routes) and commercial-system (CD-19, rev 2.24). **Fresh read (rev 2.79, IAPI-7):** with `Cache-Control: no-cache` the answer comes from the database with no cache and carries `X-Read-Consistency: fresh`. | yes (via existing `om:tenant:{tenant}` key, 600 s TTL) |
| **I-18** | `GET /api/v1/internal/tenants/:id/plan-change-check?target_plan=` | **Billing Service** | **Plan-change pre-flight check (CD-20, rev 2.22).** Returns `{allowed, blockers[]}` where each blocker is `{code, detail}`. Current blocker: `sso_idp_configured` — the tenant has ≥1 IdP in its Keycloak realm and `target_plan` drops SSO. IdP count fetched from Realm Provisioner RP-11 `GET /api/v1/internal/tenants/:id/realm` via `port.RealmIDPReader.GetIDPCount`. **Fail-closed:** any RP error (transport, non-2xx including 404, unparseable body) → `503 realm_provisioner_unavailable`; never a silent allow. `target_plan` missing or unknown → `400 invalid_target_plan`. Unknown tenant → `404 tenant_not_found`. 2-second context timeout on the RP call. Billing must call this before committing any downgrade and re-run it when a period-end scheduled downgrade fires. Auth: `RequireInternalCaller()` — iam-system (all internal routes) and commercial-system (Billing namespace, CD-19, rev 2.24). | no |
| **I-19** | `GET /api/v1/internal/tenants/:id/members/:user_id/eligibility?department_id=&required_level=` | **Workflow Definition Service · Workflow Execution Service** | **Assignee eligibility read (new, rev 2.30).** May the user hold a task that needs `required_level` in `department_id`? Returns `{tenant_id, user_id, department_id, required_level, eligible, reason, role_level}`. `eligible` iff the membership is `active`, the department is active for the tenant, and the held level satisfies `required_level` (**preparator < reviewer < approver**, owned by O&M — same rule as I-13). `reason` ∈ `not_member`\|`member_not_active`\|`department_not_active`\|`not_in_department`\|`level_insufficient` (omitted when eligible); `role_level` is the held level when there is one. Never 404; 400 `validation_error` on a malformed id/level; 503 on DB outage (never read as not-eligible). **Uncached** (Postgres, not `om:memberships`); the path `:id` is the RLS tenant. Callers: Definition at template publish (≤ 8 parallel per publish), Execution per proposed assignee at instance start with overrides, admin override, reassignment, and per active assignment on a delegation reroute. `iam-system` only. | read-only |
| **I-20** | `GET /api/v1/internal/tenants/:id/departments` | **Tender Service** | **Department list (service-to-service)** (TND-OM-P3): the Tender Service's department-name lookup for workflow node assignment (Tender HLD §14.1). Returns `{items:[{department_id, code, name, is_system, is_active, record_version}]}` — only `is_active=true` rows (server-side filter via `ListActiveForTenant`, which calls `tenantDepts.ListActive` to avoid N+1 catalog lookups on discarded inactive rows). Uncached (Postgres via app pool, RLS-scoped); path `:id` bound as the RLS tenant via `BindPathTenant` (tenantScoped group, IAPI-6). `iam-system` only. Metric: `iam_org_membership_department_list_total{result=success\|error}`. Istio (CD-19): `tenderCaller` namespace rule — `GET */departments` with `notPaths: [/api/v1/tenants/*]`. NetworkPolicy: `tender-app` namespace admitted to API port (pod label `app.kubernetes.io/name: tender-service` required by Istio). CD-19 access-matrix test (`test/helm/access_matrix_test.go`, build tag helm) pins `wantTenderOps`. | read-only |
| **I-21** | `GET /api/v1/internal/tenants/:id/members?role_id=&department_id=&status=active&cursor=&limit=` | **Notification Router** | **Active member ids by tenant role or department (rev 2.72, Notification C-IAM-5; updated rev 2.78 ADR-0009).** Returns `{items:[{user_id}], next_cursor?}` ordered by `user_id`. At most one of `role_id` (Catalog role UUID, ADR-0009) and `department_id`; neither = every active member; both → `400 conflicting_member_filters`; unknown or nil UUID → `400 invalid_role_id`; `status` other than `active` → `400 invalid_status_filter`; `404 tenant_not_found`. Suspended and left members are never listed. Cached as the whole tenant roster under `om:roster:{tenant}` (60 s), evicted by every membership, tenant-role and dept-membership write. Path `:id` bound as the RLS tenant (IAPI-6). `notification-system` principal (rev 2.74; `iam-system` also passes); Istio `notificationCallers` rule `GET */members` with `notPaths` `/api/v1/tenants/*`, `/api/v1/operator/*`. |
| **I-22** | `GET /api/v1/internal/tenants/:id/owner-contact` | **Tender Service** | user_ids of the tenant's active `tenant_owner` holders. `iam-system` only. | no |
| **I-23** | `PUT /api/v1/internal/tenants/:id/automation-principal` | **Realm Provisioner** | **Register automation principal sub (rev 2.76, §6.2.3.10).** Body `{keycloak_sub: uuid}` — the Keycloak SA user UUID of the tenant's `platform-automation` principal. Idempotent; a re-mint with a new sub just overwrites. Realm Provisioner calls this after every `mintPlatformAutomation` succeeds (RP-1/RP-2/RP-3/RP-4); fail-open — a failure logs a warning but never blocks provisioning. `204` on success; `404 tenant_not_found`. `iam-system` only. | no |
| — | `GET /api/v1/internal/tenants/:id/roles/:role_id/members` | **Notification Router · Tender Service** | Users holding the given Catalog role UUID in the tenant (ADR-0009). | no |

**Internal API invariants:**

| # | Invariant |
|---|-----------|
| IAPI-1 | All `/api/v1/internal/*` routes are callable **only** by mTLS-authenticated in-mesh services (Realm Provisioner, Event Consumer, LLM Service, Signup BFF — **I-1 only, admitted per pod as `bff/bff-signup`, §10.2**; **and, for I-15, the Tender ACL and Delegation services**; **and, for I-8 only, the LLM Workers as `llm-system`, §10.2, rev 2.69**; **and the Notification router as `notification-system` on I-21, I-17, I-9 and I-8, rev 2.74**; **and the LLM Ingestion Service as `ingestion-system` on I-17 only, rev 2.77**; **and the Platform Token Issuer as `token-issuer-system` on I-17 and I-8 only, rev 2.79**) and are **inaccessible from external networks** — the internal Envoy + NetworkPolicy block all external ingress; no JWT is required or parsed. |
| IAPI-2 | The reserved **system principal** (`iam-system`, `…00a1`) may appear **only** on internal routes; it is rejected on tenant-facing and operator routes (= AUTH-5 / RLS-5). |
| IAPI-3 | Internal **provisioning** routes execute under the **target tenant's** context (the path `:id` on `/internal/tenants/:id/*`, IAPI-6; `x-tenant-id` on I-1) and remain subject to RLS `WITH CHECK` — a provisioning write cannot create or mutate a row outside the target tenant (RLS-5). Internal routes are trusted for *authentication* (mTLS), never exempt from *tenant isolation*. |
| IAPI-5 | **I-8 (`GET /api/v1/internal/users/:id/memberships`) is the authoritative source of membership context** consumed by AuthZ Enrichment to build the downstream `x-*` identity headers (HLD §8.3). Its response shape is a contract with the gateway; changes are versioned, not breaking. |
| IAPI-7 | **Fresh reads (rev 2.79).** I-17 and I-8 answer `Cache-Control: no-cache` from the database, bypassing every cache, and mark that answer — and only that answer — `X-Read-Consistency: fresh` (CACHE-12). Any caller admitted on the route may ask. A caller that requires freshness must refuse an unmarked answer. |
| IAPI-6 | **The path tenant is the tenant on every `/api/v1/internal/tenants/:id/*` route** (rev 2.31). `BindPathTenant`, registered on that route group only, validates `:id` (400 `invalid_uuid`) and binds it as `app.tenant_id` and `RequestContext.TenantID` (`requestctx.WithTenant`) before the handler; the caller's user, roles, client IP and user agent are unchanged. When `x-tenant-id` differs, the path still wins: WARN `tenant_header_path_mismatch` is logged and `iam_org_membership_tenant_header_path_mismatch_total{route,method,action}` counted; with `STRICT_TENANT_PATH_VALIDATION=true` the request is instead rejected with `400 TENANT_MISMATCH` (RFC 9457, `{base}/iam/tenant-mismatch`) and the handler never runs. Routes whose `:id` is not a tenant stay outside the group (I-8 binds its `?tenant_id=`). `TestInternalTenantRoutes_AllBindPathTenant` calls every registered `/internal/tenants/:id/*` route and fails CI for one registered outside the group. |

*Removed from Internal (extracted): **I-12** service-to-service tender-ACL check → `iam-tender-acl`.*

#### Operator routes

| # | Method & path | Caller | Purpose | Cached |
|---|---|---|---|---|
| O-4 | `PATCH /api/v1/operator/tenants/:id/feature-flags` | Platform Operator | Full-replacement of a tenant's `feature_flags` override delta — custom Enterprise-deal entitlements (§16 A18). **Writes `tenants.feature_flags`**, the one per-tenant entitlement override Core still owns | invalidates |
| O-7 | `POST /api/v1/operator/tenants/:id/reassign-owner` | Platform Operator | **Recover an ownerless tenant** — grant `tenant_owner` to an existing active member and clear `ownerless_since`; the only path that resolves the TM-12 escalation (§16 A39) | invalidates |
| O-8 | `GET /api/v1/operator/tenants` | Platform Operator | **List and search tenants** for the operator console (O3 tenant picker, O4 ownerless list): `id, slug, name, plan, status, ownerless_since, created_at`; filters `status`, `plan`, `ownerless=true`, `q`; cursor-paginated. Cross-tenant, read through the BYPASSRLS sysPool (rev 2.71) | no |
| O-9 | `GET /api/v1/operator/tenants/:id/feature-flags` | Platform Operator | **Read one tenant's feature-flag override delta** and its `record_version` — the read beside O-4, which replaces the whole delta (rev 2.71) | no |
| O-10 | `GET /api/v1/operator/tenants/:id/members` | Platform Operator | **List a tenant's active members** (`user_id`, `roles`) for the O-7 picker; no display data (rev 2.71) | no |

*Removed from Operator (extracted → Catalog `iam-catalog-admin`): **O-1** add global department, **O-2** update global department, **O-3** delete-blocked stub, **O-5** read plan catalog, **O-6** edit plan tier. Global-department and plan-catalog administration are wholly Catalog's after ADR-0007 §5.*

**Operator invariants:**

| # | Invariant |
|---|-----------|
| OP-6 | Only the `platform_operator` role may write `tenants.feature_flags` (O-4, §16 A18); no tenant-facing endpoint can set or clear an override, even for `tenant_owner` (T-9). **CD-2 (TL decision 2026-10-15): boolean overrides stay in Core (`tenants.feature_flags`, O-4); numeric overrides (seat/quota limits) live in Entitlements (Catalog Service); NULL plan limit = unlimited per Catalog CAT-D6. No move.** **CD-2 audit-trail audit (2026-10-15 — reporting only, not implementing):** What EXISTS: (1) optimistic locking (CONC-1 via `record_version`); (2) allowlist + scalar-type validation; (3) `om:tenant` cache + membership-projection cache eviction for all active members. What is MISSING and has NOT been implemented (deferred to a future phase): (i) `reason` field — O-4 accepts no `reason` in the request body and stores none anywhere; (ii) `actor` recorded on the DB write — the `feature_flags` column itself has no `last_changed_by` column; (iii) `expiry` — no `feature_flags_expires_at` column exists; (iv) audit log entry — **closed in rev 2.51** (decision 2026-11-17): O-4 enqueues AL-5 `config.tenant_setting.changed` in its transaction (see O-4 Effect). Gaps (i)–(iii) remain documented for the TL; implementing them is NOT part of CD-2. |

*(Retired at this revision: **OP-1/OP-2/OP-3/OP-4/OP-5** — global-catalog-department invariants moved with O-1/O-2/O-3 to `iam-catalog-admin`; **OP-7** — plan-catalog-edit invariant moved with O-5/O-6. Core retains only OP-6, which governs the `tenants.feature_flags` write it still owns.)*

#### Public, unauthenticated routes (new — IAM HLD §8.2.7, v1.49)

| # | Method & path | Purpose | AuthZ | Cached |
|---|---|---|---|---|
| PUB-1 | `GET /api/v1/public/tenants/resolve` | Pre-login tenant/realm resolution — given an email or company slug, returns which Keycloak realm the frontend should redirect to (closes the realm-discovery gap in the HLD's §8.2.3/§8.2.4 login flows, IAM HLD §8.2.7) | **none** — reachable by an anonymous, pre-authentication browser; bypasses `ext_authz`/AuthZ Enrichment entirely, the same bypass Envoy grants Keycloak's own `/auth`/`/token` (IAM HLD §4.2) | no — deliberately uncached, see §5.4/§6.1 |

**Public-unauthenticated invariants:**

| # | Invariant |
|---|-----------|
| PUBRES-1 | A `/api/v1/public/*` handler reads `identifier` from the query string only — never a body, never a header — and never trusts or echoes a client-supplied `tenant_id`/`realm`. The response's `realm`/`tenant_id` are looked up server-side from `tenants.slug`/`tenants.realm_id`/`tenants.realm_type` (and `pending_invitations.email` for a pending invitee, §16 OQ-11); nothing in the request can widen or redirect the lookup. |
| PUBRES-2 | **Anti-enumeration is structural, not best-effort.** PUB-1 returns `200` for both a match and a no-match, with an identical response envelope shape (`{found, realm, strategy, tenant_id?}` vs. `{found: false}`) and constant-time lookup — never a `404`, never a timing tell. This mirrors the existing enumeration-prevention posture for signup/login (IAM HLD §11.4) and is verified by a dedicated timing/shape contract test (§14.3), not left to code review alone. |
| PUBRES-3 | PUB-1 is rate-limited **at the gateway**, separately from P-6's invite throttling (PI-11/PI-12) — 20 requests per IP per hour, escalating to a CAPTCHA challenge after repeated no-match responses from the same IP (IAM HLD §8.2.7/§11.4). O&M's own handler applies no additional per-tenant or per-user rate limit — there is no tenant or user yet to key one on. **Where each half lives (rev 2.43):** the per-IP limit is in this chart (`ingress.publicResolve`, an Envoy Gateway BackendTrafficPolicy with a `sourceCIDR` `Distinct` global rule per address family, `20`/`Hour` by default, §10.2). The CAPTCHA escalation **cannot** be done in Envoy (no challenge mechanism; the no-match signal is in the response body) and belongs in the WAF in front of the load balancer — an AWS WAF rate-based rule on this path with a `CHALLENGE`/`CAPTCHA` action — an infra item tracked at §16 OQ-10. |
| PUBRES-4 | A matched **trial** (shared-realm) tenant's response includes a `tenant_id` hint (required by Keycloak's shared-`trial`-realm login to scope correctly, IAM HLD §8.2.7) — a matched **dedicated**-realm (paid) tenant's response never includes `tenant_id`, since the realm name (`tenant-<slug>`) alone is sufficient and paid-tenant `tenant_id`s are not otherwise exposed pre-login. This asymmetry is deliberate, not an oversight (§16 OQ-10). |

*New at this revision. Not one of the three pre-existing prefixes (§5.1) — added as a fourth, since none of `/api/v1/*`, `/api/v1/internal/*`, or `/api/v1/operator/*` fit a route with no identity context at all.*

### 5.4 Key endpoint specifications

#### (O-4) `PATCH /api/v1/operator/tenants/:id/feature-flags` — per-tenant entitlement override (§16 A18)

**Auth:** `platform_operator` Keycloak role required (asserted by gateway; re-checked via `rc.Roles` in handler, OP-6). No tenant-facing role can call this endpoint.

Closes a real gap: this LLD had no mechanism to grant a tenant a custom entitlement (SSO, extra token quota, custom branding) outside its plan tier, even though the HLD requires exactly this for Enterprise deals (§6.6, §7.3 `tenants.feature_flags`). Follows the same **full-replacement** convention as P-28 — the request body is the tenant's complete override delta going forward, not a per-key patch, so the stored state is always fully described by the last successful call (no partial-merge ambiguity to reason about later).

**Request body:**

```jsonc
// PATCH /api/v1/operator/tenants/{id}/feature-flags
{
  "record_version": 4,                    // required — current tenants.record_version from GET /api/v1/tenants/:id
  "feature_flags": {                      // required — the complete override delta; replaces the stored value entirely
    "sso_enabled": true,
    "custom_branding": "logo"
  }
}
```

**Field rules:**
- `record_version` — required, same optimistic-lock contract as every other `PATCH` in this LLD (§4.5): `UPDATE … WHERE id = $1 AND record_version = $2`; no row matched → `409 optimistic_lock_conflict`.
- `feature_flags` — required, a JSON object (may be `{}` to clear all overrides — this is the supported way to remove every override, not a `DELETE`). Keys are validated against a fixed allow-list of known flag names (`400 unknown_feature_flag`) — this prevents silent typos (`"sso_enable"` vs `"sso_enabled"`) from being stored as a no-op override that looks configured but is never read by anything. The allow-list is the same set the service-layer plan-defaults map can produce, kept in sync at code-review time (no DB-level enum, since this is a JSON blob by design — HLD §7.3 uses the same `jsonb` shape for the same reason: the flag set evolves without a migration). The allow-list includes `require_mfa_all_users` — the HLD's plan feature matrix (§6.6) lists MFA as "configurable; can mandate all users" for Enterprise (versus the default per-role requirement, §6.5/HLD §6.5: Approvers and admins only) — but **setting this flag here only changes what `require_mfa_all_users` *reads as*; it does not itself enforce anything.** See §16 **A21** (open): actually mandating MFA for every existing member requires assigning Keycloak's `requires-mfa` realm role to users who don't already hold it via an Approver/admin grant, which is a **bulk, tenant-wide Realm Provisioner fan-out** this LLD has no mechanism for today (the existing per-user `requires-mfa` assignment, HLD §8.2.6, is triggered one user at a time by a role/level grant, never in bulk). Storing the flag is in scope here; wiring its enforcement is not.
- This endpoint **replaces the whole delta** — a caller who wants to add one flag to an existing override set must `GET /api/v1/tenants/:id` first (which returns the resolved tenant including `feature_flags`, P-1) and submit the full merged object back. There is no separate "add one flag" call, matching P-28's established full-replacement shape.

**Response:**

```jsonc
// 200 OK
{ "tenant_id": "acme-uuid", "feature_flags": { "sso_enabled": true, "custom_branding": "logo" }, "record_version": 5 }
```

Each value must be a **scalar** (`boolean`/`string`/`number`) — a nested object or array is rejected with `400 invalid_feature_value` (§16 A19/PLAN-6(d)), because the effective-set merge is a flat per-key replacement, not a recursive deep-merge; permitting nested values would reintroduce cross-service merge ambiguity. (The same scalar-value rule is applied by the Catalog Service's plan-`feature_set` edit, the extracted O-6.)

**Response codes:** `200 OK` · `400 unknown_feature_flag` (a key not in the allow-list) · `400 invalid_feature_value` (a non-scalar value, PLAN-6(d)) · `404 tenant_not_found` · `409 optimistic_lock_conflict`.

**Effect:** writes `tenants.feature_flags` and commits a `TenantSettingChanged` audit-log entry (same mechanism as `local_accounts_enabled`, §4.2; implemented in rev 2.51 as AL-5 `config.tenant_setting.changed` enqueued in the O-4 transaction — feature flags are tenant configuration that materially alters application behaviour, so every flag created, enabled, disabled, modified or removed is audited) — and emits `TenantSettingChanged` on `iam.tenant.events` in the same transaction (EVT-11; consumed by AuthZ Enrichment), no `plan` change, `status` untouched. The next I-8 read reflects the new effective set at once: after commit O-4 evicts `om:tenant:{tenant}` and, best effort, every active member's `om:memberships:{tenant}:{user}` (listed from Postgres, no Valkey `SCAN`); a failed eviction falls back to the 300 s TTL. The **effective** entitlement set is `planDefaults(tenants.plan) ⊕ tenants.feature_flags`, where `planDefaults` is sourced from the Catalog Service's `om:plans` catalog cache (ADR-0007 §6.3) and a per-tenant override always wins for the same key.

---

#### (O-7) `POST /api/v1/operator/tenants/:id/reassign-owner` — recover an ownerless tenant (§16 A39)

**Auth:** `platform_operator` Keycloak role required (asserted by gateway; re-checked via `rc.Roles` in handler, AUTH-6). No tenant-facing role can call this endpoint — by construction: a tenant that has hit this state has **zero** active owners, so there is no `tenant_owner`/`tenant_admin` who could self-serve a recovery, which is exactly why it is operator-only.

This is the **sole** resolution path for the TM-12 last-owner-deletion escalation: when the I-5 identity-layer cascade removes a tenant's last active `tenant_owner`, it sets `tenants.ownerless_since` (T-13) and pages `platform_operator` (§11.2). The operator restores governance by granting `tenant_owner` to an existing active member.

**Request body:**

```jsonc
// POST /api/v1/operator/tenants/{id}/reassign-owner
{ "user_id": "<uuid>" }   // required — the active member to promote to tenant_owner
```

**Handler sequence** (`RunInTx`):

```text
1. Load the tenant FOR UPDATE; 404 tenant_not_found if absent, 409 if soft-deleted (offboarded — no recovery).
2. Validate user_id is an ACTIVE member of THIS tenant (tenant_memberships.status='active', deleted_at IS NULL);
   otherwise 422 invalid_owner_candidate. (A non-member cannot be made owner here — add them first via the
   normal invite flow; O-7 only promotes an existing member, mirroring P-28's "active membership" precondition.)
3. Grant tenant_owner: INSERT tenant_roles (tenant_id, user_id, tenant_membership_id, role_id=<tenant_owner Catalog role UUID>,
   granted_by=<operator principal>) ON CONFLICT (uq_tenant_roles_active) DO NOTHING;  -- idempotent (re-run safe)
4. Clear the marker: UPDATE tenants SET ownerless_since = NULL WHERE id = $tenant;     -- exits the escalation
5. outbox.Enqueue(TenantRoleGranted{role_id:<uuid>, role_name:'tenant_owner', actor_id:<operator>})    -- existing event (TR-4)
6. COMMIT; then DEL om:memberships:{tenant}:{user_id}.
```

**Response codes:** `200 OK` (returns `{tenant_id, user_id, roles:["tenant_owner", …], ownerless_since:null}` — **implemented**: `roles` is the promoted user's full active elevated set, via `OperatorService.ActiveRoleCodes`, not just the newly-granted role; `ownerless_since` is echoed as `null`, guaranteed by step 4's unconditional clear in the same tx) · `404 tenant_not_found` · `409 tenant_offboarded` (terminal, PAID-1 — no recovery) · `422 invalid_owner_candidate` (the `user_id` is not an active member of this tenant).

**Effect / invariants:** reuses the existing `TenantRoleGranted` event (no new bus event, TR-4), so Audit Log, AuthZ Enrichment, and Notification all react exactly as they do to any owner grant. Because step 3 is `ON CONFLICT DO NOTHING` and step 4 is an unconditional clear, O-7 is **idempotent** — a double-submit or retry converges on the same state (member is owner, `ownerless_since` NULL). O-7 is the **only** writer that clears `ownerless_since` (T-13). It does **not** un-delete the departed owner's rows (TM-11 immutability holds); it installs a **new** owner. If the tenant has **no** active members at all (the last owner was also the last member), step 2 fails `422 invalid_owner_candidate` for every candidate — the operator must first re-establish a member through the normal provisioning/invite path, then call O-7; this is called out so the operator isn't left guessing.

---

#### (O-8) `GET /api/v1/operator/tenants` — list and search tenants (operator console, rev 2.71)

**Auth:** `platform_operator` (AUTH-6, as O-4/O-7). The route has no path tenant, so AuthZ Enrichment must still send a syntactically valid `x-tenant-id`; send the nil UUID `00000000-0000-0000-0000-000000000000`, the same sentinel Realm Provisioner uses for I-16 (gincommon's `RequireAuth` rejects a missing header on every `/api/v1` route).

**Query:** `status` (`trial|active|past_due|cancelled|suspended|trial_expired|offboarded`; `offboarded` is accepted but always empty, see below), `plan` (lower-case token, ≤ 32), `ownerless=true` (only tenants with `ownerless_since` set, the O4 list; `false` or absent = no filter), `q` (case-insensitive substring of `slug` or `name`, ≤ 100 chars, `%` and `_` are literal), `limit` (1..100, default 50), `cursor` (opaque, from the previous page).

**Behaviour:** live tenants only (`deleted_at IS NULL`; an offboarded tenant is soft-deleted and not listed), ordered by `(created_at, id)`, keyset-paginated like P-4. Read through the BYPASSRLS **sysPool** (`port.OperatorTenantReader`, implemented by the same `TenantRepository` bound to `sysPool`), never the RLS-scoped app pool, which would silently narrow it to one row; with `SYSTEM_DATABASE_URL` unset (dev) the list is RLS-filtered, as for I-16 and PUB-1. Every filter is a bound parameter.

**Response:** `200 {items:[{id, slug, name, plan, status, ownerless_since (null when none), created_at}], next_cursor?}`. **Errors:** `400 invalid_status_filter | invalid_plan_filter | invalid_ownerless_filter | invalid_query | invalid_limit | invalid_cursor` · `403`. Read-only: no event, no audit entry, no cache.

#### (O-9) `GET /api/v1/operator/tenants/:id/feature-flags` — read the override delta (rev 2.71)

**Auth:** `platform_operator`; the path tenant is the RLS tenant (RLS-6), as O-4. **Response:** `200 {tenant_id, feature_flags (always an object, {} when none), record_version, updated_at}`. `record_version` is the value O-4 requires, so an operator who has no tenant token (P-1 is closed to them) reads, edits and PATCHes without guessing. **Errors:** `400 invalid_uuid` · `403` · `404 tenant_not_found` (unknown or offboarded).

#### (O-10) `GET /api/v1/operator/tenants/:id/members` — list active members (rev 2.71)

**Auth:** `platform_operator`; path tenant bound as the RLS tenant. **Query:** `limit` (1..100, default 50), `cursor` (the P-4 keyset cursor). **Response:** `200 {items:[{user_id, roles:[...]}], next_cursor?}`; `roles` is the member's tenant roles with the derived `member` always present (TR-7). Only **active** members are listed (suspended are skipped; one page is filled across repository pages, bounded to 10, and `next_cursor` always resumes after the last row read, so a stretch of suspended members can yield a short or empty page that still carries a cursor). **No display name or email:** O&M stores none, and User Profile's `users:batch` is tenant-scoped, so the console must show `user_id` or resolve names through its own means. **Errors:** `400 invalid_uuid | invalid_limit | invalid_cursor` · `403` · `404 tenant_not_found`.

**Optimistic locking and audit of the operator writes (rev 2.71 answer to the console's questions).** O-4 requires `record_version` (`409 optimistic_lock_conflict` on mismatch) and is audited as AL-5 `config.tenant_setting.changed` (actor `user`, id = the operator's platform-realm `sub`; metadata carries only the changed flags with old and new values). O-7 takes **no** `record_version`: it is idempotent by construction, so there is no lost update to prevent. O-7's audit record is the Audit Log's own consumption of `TenantRoleGranted` (`membership.role.granted`, actor `user`, id = the operator `sub`, `actor_id` in the payload); that bus event carries no IP or user agent, unlike the O-4 entry. Neither entry carries a field marking the actor as a platform operator; a console or E7 screen that must label it can use the fact that the actor id is not a member of the tenant.

---

#### (P-6) `POST /api/v1/tenants/:id/members` — invite (two-step invite→accept, §16 A11; seat-cap §16 A10)

**Auth:** `tenant_admin` or `tenant_owner` (AUTH-2); `initial_tenant_roles` containing `tenant_owner` or `tenant_admin` requires `tenant_owner` — else `403 insufficient_role`, checked before any lookup or RP call (rev 2.58, HLD §6.4).

**What this endpoint does now (§16 A11).** P-6 no longer adds a user **directly** to `tenant_memberships`. Per HLD §8.2.2, it **stages an invitation**: it creates a `pending_invitations` row, asks the Realm Provisioner to create the invited Keycloak user (which sends the invitation email), and returns — the real membership is materialised later, on acceptance, via the Event Consumer's I-3 call (§8.10, PI-4). The URL and auth are unchanged; the response changes from `201 Created {membership}` to `202 Accepted {invitation}`, since no membership exists yet. (This is coordinated with the admin-UI caller — see the §19 rollout note.)

**Request body:** `{ email, full_name, initial_tenant_roles?, initial_dept_mappings? }` (HLD §8.2.2 step 1).

**Handler sequence** (external call first, then transact — the same call-then-transact discipline as `port.WorkflowClient`/`port.RealmProvisionerClient`, CONS-2/WFI-7):

```text
0. Owner gate (rev 2.58): initial_tenant_roles ∋ tenant_owner/tenant_admin and caller ∌ tenant_owner → 403 insufficient_role (no RP call).
1. Pre-flight (no lock): reject 409 member_already_exists if an active tenant_memberships row already
   exists for this email's user; reject 409 invitation_already_exists if a pending invitation already
   exists for (tenant_id, email) (PI-1, uq_pi_pending).

1a. THROTTLE — abuse guards, checked HERE (before the RP call) so a refused invite creates NO Keycloak
    user and sends NO email (§16 A41, PI-11/PI-12). Both are cheap reads over pending_invitations
    (terminal rows retained 90 days, §15.7), advisory/best-effort (a pre-flight race may let a couple
    extra through — the hard seat cap in step 3 is the only correctness gate):
      • Per-email re-invite cooldown (PI-11): reject 429 reinvite_too_soon if the most recent invitation
        for (tenant_id, email) was created within INVITE_REINVITE_COOLDOWN_MINUTES (default 60, §12) —
        i.e. SELECT max(created_at) ... WHERE tenant_id=$1 AND email=$2  > now() - cooldown. Bounds the
        invite→revoke→re-invite loop and email-bombing a single address (revoke frees the seat instantly,
        so SEAT-1 alone doesn't stop repeat sends).
      • Per-tenant invite rate limit (PI-12): reject 429 invite_rate_limited if
        (SELECT count(*) FROM pending_invitations WHERE tenant_id=$1 AND created_at > now() - interval '1 hour')
        >= INVITE_MAX_PER_TENANT_PER_HOUR (default 200, §12) — a churn/RP-thrash ceiling, generously above
        legitimate bulk onboarding; the seat cap (SEAT-1) remains the hard bound on concurrent seats.
      Every refusal here increments iam_org_membership_invite_throttled_total{reason} (§11.2). No RP call, no email.

2. Call Realm Provisioner: POST /api/v1/internal/tenants/:id/users {email, full_name, required_actions, tenant_slug}
   (tenant_slug, rev 2.43: RP-5 builds the invitation email's https://app.bcbpsolutions.com/t/<slug>/ link
   from it — required by RP-5 (max 63). It is tenants.slug (immutable, T-1; 3–63 chars by I-1's rule)
   from the row the step-1 seat pre-check already reads — no extra query; always sent.)
   (path corrected — F8 of the RP↔O&M alignment review: RP LLD v0.22 versions all internal routes under
   /api/v1/internal; this LLD's own prose had never actually matched the client's real path even before
   that alignment. `required_actions` is computed by O&M and applied verbatim by RP — F5, resolved: RP
   has no visibility into `initial_tenant_roles`/`initial_dept_mappings`, so it cannot decide
   CONFIGURE_TOTP itself; only O&M, which holds this invite's role/dept-mapping data, can)
   → creates the Keycloak user (email_verified=false, [VERIFY_EMAIL, UPDATE_PASSWORD], +CONFIGURE_TOTP
   if initial mappings include an Approver level or a tenant_admin/owner role — HLD §8.2.2 step 3) and
   sends the invitation email (single-use link, 7-day expiry). Returns keycloak_user_id. (§18.3)

3. RunInTx:
     SELECT licensed_seats FROM tenants WHERE id = $1 FOR UPDATE;          -- serialize concurrent invites
     -- SEAT-1: active members + pending, unexpired invitations (HLD §8.2.2 "active + pending"):
     SELECT
       (SELECT count(*) FROM tenant_memberships
          WHERE tenant_id = $1 AND deleted_at IS NULL AND status = 'active')      -- idx_tm_status (§21.5)
       + (SELECT count(*) FROM pending_invitations
          WHERE tenant_id = $1 AND status = 'pending' AND expires_at > now());    -- idx_pi_tenant_pending
     -- HLD §8.2.2 comparison is "at or above", not "equals":
     --   if (active + pending) >= licensed_seats → the seat is lost. DO NOT rollback-and-lose the Keycloak
     --      user created in step 2 (that would orphan it with no durable record). Instead INSERT a terminal
     --      row: pending_invitations (status='revoked', keycloak_user_id from step 2, kc_cleanup_pending=true),
     --      COMMIT, return 409 seat_limit_reached. The revoked row holds NO seat (SEAT-1 counts only 'pending'),
     --      and its kc_cleanup_pending marker durably schedules the RP DeleteUser via the reconciler (PI-9/§13.1);
     --      a best-effort inline DeleteUser may also run, but the marker is what guarantees convergence (F2).
     --   else → INSERT pending_invitations (status='pending', kc_cleanup_pending=false, expires_at = now() + 7 days,
     --          keycloak_user_id from step 2, initial_tenant_roles/initial_dept_mappings from the body),
     --          enqueue the invitation.created AL-5 entry into pending_audit_entries (PI-7, no bus event, rev 2.50), COMMIT.
```

The lost-race path keeps the Keycloak user and the O&M invitation consistent by **durably recording** the orphan (a committed `revoked` row with `kc_cleanup_pending=true`) rather than rolling back and losing the reference — the `invitation-kc-cleanup` reconciler (PI-9/§13.1) then guarantees the RP `DeleteUser` eventually lands even if the inline attempt or the pod fails, the same durable-reconciliation posture as the `local_accounts_enabled`/`realm_sync_pending` mechanism (§4.2, §16 A34/F2). A half-provisioned Keycloak account is thus never left behind, even under partial failure. The `FOR UPDATE` lock serialises concurrent invites so two can't both read an under-cap count and both commit past the cap (SEAT-1). *(This durable-commit behavior requires genuine concurrency to exercise — the cheap outside-the-tx preflight check alone rejects an already-exhausted cap before any Keycloak user is even created, so it never reaches this branch; see `TestInvite_SeatCapLostRace_CommitsDurableCleanupRow`, which drives two real concurrent `Invite` calls to prove the loser's row survives.)*

**Response codes:** `202 Accepted {invitation_id, email, status: "pending", expires_at}` (invitation staged) · `403 insufficient_role` (caller not `tenant_owner` and `initial_tenant_roles` includes `tenant_owner`/`tenant_admin`, rev 2.58) · `409 member_already_exists` (already an active member) · `409 invitation_already_exists` (a pending invite for this email already exists, PI-1) · `429 reinvite_too_soon` (per-email cooldown, PI-11 — body includes `retry_after_seconds`) · `429 invite_rate_limited` (per-tenant hourly cap, PI-12 — body includes `retry_after_seconds`) · `409 seat_limit_reached` (SEAT-1) — the `seat_limit_reached` body includes `licensed_seats`, `active_users`, and `pending_invitations` (same field names as the P-27/I-11 seat-usage response below, deliberately — a UI rendering "10 of 10 seats used, purchase more" can reuse the exact fields it already knows from `GET .../seat-usage`, no translation) so the admin UI can render that message without a second round-trip. `503 realm_provisioner_unavailable` if the step-2 Keycloak-user creation 5xx'd/timed out (no invitation row written, retryable). Both `429`s are raised in pre-flight (step 1a) **before** any Realm Provisioner call, so a throttled invite creates no Keycloak user and sends no email (§16 A41).

#### (P-27 / I-11) `GET /api/v1/tenants/:id/seat-usage` and its internal mirror (§16 A10)

**Auth:** P-27 requires `tenant_admin`/`tenant_owner` (tenant-facing admin UI, AUTH-2); I-11 is the identical read reachable only from in-mesh callers (Billing Service) per the `/api/v1/internal/*` NetworkPolicy boundary (AUTH-5) — Billing needs this as a **synchronous pre-check** before committing a seat-count reduction (HLD §8.10.5/1105), which is a service-to-service call, not a human JWT, hence the internal mirror rather than requiring Billing to hold a tenant-admin-scoped token.

**Response:**
```jsonc
// 200 OK
{
  "active_users":        8,
  "pending_invitations":  2,   // real count now (§16 A11): pending_invitations WHERE status='pending' AND expires_at > now()
  "licensed_seats":      10
}
```

Both routes share one handler/query — `SELECT licensed_seats FROM tenants WHERE id = $1`, the same active-member count used by SEAT-1, **and** the same pending-invitation count (§16 A11) — so the numbers P-27 shows an admin and the numbers I-11 gives Billing can never disagree. **CD-54 (LLD rev 2.49):** the `overage_since`, `grace_ends_at`, `over_cap`, and `SEAT_OVERAGE_GRACE_DAYS` fields are retired; prepaid seats mean overage cannot occur (SEAT-3). Read-only; **never rejects anything** (a `GET` has no capacity decision to make — SEAT-1 is enforced only at P-6's write). Cached under `om:seat_usage:{tenant}` with a short TTL (30 s — CACHE-5) since it's a fast-changing, advisory-for-display number; SEAT-1's own enforcement always re-reads Postgres under `FOR UPDATE`, never the cache, so cache staleness here can never affect the hard cap itself (mirrors CACHE-2's cache-is-advisory posture). It can affect what P-27 displays and what I-11 gives Billing's seat floor (`BIL-SEAT-3`): if an eviction fails, either can be up to 30 s old, which Billing accepts (Billing compatibility check C-1, rev 2.67).

#### (I-13) `POST /api/v1/internal/tenants/:id/tenders/:tender_id/assignee-override` — override validate-and-emit (§16 A55/A32(d))

**Auth:** in-mesh service caller only (Workflow Service), per the `/api/v1/internal/*` NetworkPolicy boundary (IAPI-1); runs with the path tenant bound as the RLS tenant (IAPI-6). Not a human-JWT route.

**Why it exists.** The HLD's §7.3 sketch put an `assignee_overrides` table in O&M, but that record is **Workflow-execution state the Workflow Service owns and persists** — O&M deliberately does not model it (§2.2, §16 A32(d)). O&M's role in an override is exactly two things: **authorize + validate the new assignee**, and **emit `TenderAssigneeOverridden`** (§7.3). Yet the API surface for that had never been defined — the event had an emitter with no trigger (§16 A55, surfaced by `tender-assignee-override-workflow.md`). I-13 is that trigger: the Workflow Service calls it as the identity/eligibility authority; **O&M validates and emits, and persists nothing.** **This endpoint is *not* part of the Tender ACL extraction** — it neither reads nor writes `tender_acl_entries`; it is an eligibility check against Core's own `dept_memberships` plus an outbox emit, so it stays in Core.

**Request:**
```jsonc
{
  "new_user_id": "9ac3…",       // the proposed new assignee
  "department_id": "engr-uuid", // the node's required department — supplied by Workflow (O&M does not know node requirements)
  "required_level": "reviewer", // the node's required dept_role — preparator | reviewer | approver
  "actor_id": "2b1f…"           // the tender admin performing the override (audit + authz)
}
```

**Behaviour:**
1. **Authorize** — the `actor_id` must hold **`tender_admin`, `tenant_admin`, or `tenant_owner`** in this tenant (corrected — not `tender_admin`-only: tenant admins/owners are intentionally allowed the same override authority, defense-in-depth per the elevated-role set this LLD uses elsewhere; enforced in the **service layer**, `MembershipService.ValidateAndEmitAssigneeOverride`, not at the handler — the handler only null-checks `actor_id`); else `403 insufficient_role`. The `AUTH-3` citation this line previously carried is stale — AUTH-3 was retired when tender-ACL management authorization moved to `iam-tender-acl` (§5.4 preamble) and does not govern this check.
2. **Validate eligibility** — the `new_user_id` must be an **active** `dept_memberships` row for `(tenant_id, department_id)` with `role_level >= required_level` (the same `(department, level)` rule §8.5 enforces at authoring/instantiation, so an override can never seat an ineligible user); else `422 assignee_ineligible` (§16 A62 — a well-formed request whose named assignee fails the node's business-rule precondition, so `422`, not `409`). A deleted/suspended/absent candidate fails this (live-membership check, DM-2/TM-9).
3. **Emit + return** — on both checks passing, enqueue `TenderAssigneeOverridden` (`{tender_id, tenant_id, user_id: new_user_id, actor_id}`, §7.3) via the outbox and return `200 {eligible:true}`. The payload is deliberately **lightweight** — it carries no `node_id`, `previous_user_id`, or `reason`; those are Workflow-execution state the Workflow Service records in its own `assignee_overrides` row and forwards to Audit.

**Ordering (call-then-persist, mirrors the delegation flow's UP-first pattern).** The Workflow Service first confirms the node is still open/assignable (its live state), then calls I-13; only on `200` does it **persist its `assignee_overrides` row and signal Temporal**. If O&M returns `403`/`409`, Workflow applies nothing. O&M's `TenderAssigneeOverridden` is thus an **authorization/notification** signal (Audit, dashboard-cache invalidation), not the authoritative node state — the Workflow Service's Temporal execution remains that. New invariant **OVR-1**. No persistence, so no cache entry; idempotent by nature (a repeat call re-validates and re-emits — consumers dedup on the envelope `id`, EVT-4).

#### (P-30 / P-31) `GET` / `DELETE /api/v1/tenants/:id/invitations[/:invitation_id]` — list & revoke pending invitations (§16 A11)

**Auth:** `tenant_admin` / `tenant_owner` for both (AUTH-2) — the same level that can invite (P-6).

**P-30 `GET /api/v1/tenants/:id/invitations`** lists the tenant's outstanding invitations (`status='pending'`, ordered by `created_at`) — `{invitations: [{invitation_id, email, full_name, initial_tenant_roles, invited_by, status, expires_at, created_at}]}`. Read direct from Postgres via `idx_pi_tenant_pending` (the pending set is small and fast-changing, so it is **not** cached, the same call the admin UI's "pending invites" panel uses to complement `seat-usage`). Terminal invitations (accepted/expired/revoked) are excluded by default; an `?include_terminal=true` query param returns them too for an audit view.

**P-31 `DELETE /api/v1/tenants/:id/invitations/:invitation_id`** revokes a still-`pending` invitation (PI-6):

```text
RunInTx:
  UPDATE pending_invitations SET status='revoked'
    WHERE id = $1 AND tenant_id = $2 AND status='pending' AND record_version = $3;   -- optimistic lock, PI-8
  -- 0 rows matched → 404 invitation_not_found (already terminal, or wrong id) — an accepted invitation
  --   is now a real membership and must be removed via P-8, not un-invited (PI-6).
  SET kc_cleanup_pending = true;                                                    -- same tx (PI-9)
  enqueue invitation.revoked AL-5 entry into pending_audit_entries (PI-7, no bus event, rev 2.50);
  COMMIT;
then: compensating Realm Provisioner DELETE /api/v1/internal/tenants/:id/users/:keycloak_user_id  -- delete the  %% F8: versioned + tenant-nested, RP LLD v0.22
      not-yet-activated Keycloak user (§18.3); best-effort with idempotent retry, since the user never
      completed onboarding. Frees the seat immediately (the row is no longer 'pending', SEAT-1/PI-3).
```

**Response codes:** P-30 `200 OK`; P-31 `204 No Content` (revoked) · `404 invitation_not_found` (no matching **pending** invitation) · `409 optimistic_lock_conflict`. Both invalidate `om:seat_usage:{tenant}` (§6.1).

#### (P-34) `POST /api/v1/tenants/:id/members/:user_id/reset-mfa` — MFA reset (§16 OQ-8/F6)

**Auth:** `tenant_admin` / `tenant_owner` (AUTH-2), enforced at the HTTP layer (`requireTenantAdmin`). **Rev 2.58:** resetting the MFA of a member who holds `tenant_owner` or `tenant_admin` requires `tenant_owner` — the service checks this before calling RP (`403 insufficient_role`, AUTH-2 exception, HLD §6.4).

RP confirmed (against their own HLD §8.2.6) that RP-9 is genuinely O&M-initiated: a tenant-admin user-management action, same class as invite (P-6) and remove (P-8). The confirmed flow is: admin action → O&M authorizes + audits → `RealmProvisionerClient.ResetMFA` (RP-9) → RP removes the user's TOTP/WebAuthn credentials → next login forces re-enrollment.

```text
FindByUserID(tenant_id, user_id);                 -- 404 member_not_found if no row
if membership.status != 'active': 422 member_not_active;

RealmProvisionerClient.ResetMFA(tenant_id, keycloak_user_id);   -- RP-9, synchronous, FAIL-CLOSED
  -- on error: 503 realm_provisioner_unavailable — no event emitted, nothing recorded.
  -- Unlike RevokeUserSessions' best-effort posture (AUTH-8), there is no reconciler
  -- for "eventually reset MFA": a failure must not silently appear to succeed.

RunInTx:
  outbox.Enqueue(MFAReset{tenant_id, user_id, actor_id});   -- §7.3 — the sole audit
    -- record for this action (Audit Log's catch-all subscription is the only
    -- real audit mechanism in this codebase); O&M persists no MFA state itself.
  COMMIT;
```

**Scope note — actor MFA step-up.** RP's confirmed flow also names the *acting admin's own* MFA freshness as a precondition ("confirms via their own MFA"). That check is **not implemented in this service's code** and is not this endpoint's to enforce: `pkg/requestctx.RequestContext` carries no actor-MFA-freshness claim, and `mfa_freshness_seconds`/I-14 exist only to expose the tenant's *configured window* for AuthZ Enrichment's own Keycloak `max_age` re-auth gate (§6.2) — the same "gateway/AuthZ Enrichment enforces, O&M configures" split AUTH-7 already documents for other defense-in-depth layers. Requiring step-up on this specific route is a gateway-routing configuration change (marking `POST .../reset-mfa` as step-up-required), not an O&M code change.

**Response codes:** `204 No Content` · `404 member_not_found` · `422 member_not_active` · `503 realm_provisioner_unavailable` (RP-9 outage — fail-closed, §16 OQ-8). Not cached; no cache to invalidate.

#### (P-35) `GET /api/v1/me/session-context` — the caller's own session context (rev 2.43)

**Caller:** the frontend SDK, right after login and on tenant switch. The browser's Keycloak JWT carries only `sub` and standard claims; the roles/plan/flags the UI needs exist only as the headers AuthZ Enrichment injects at the gateway, which the browser never sees. **Auth:** any authenticated caller, about themself only — there is no parameter that could name anyone else. Identity is `x-tenant-id`/`x-user-id` from `GUCBridgeMiddleware`'s request context (API-1); a `tenant_id`/`user_id` in the query string is ignored.

**Route:** `/api/v1/me/*`, a caller-self prefix (§5.1), not `/api/v1/tenants/:id/*`: there is no path tenant for `RequirePathTenantMatch` to compare (a browser that knew its tenant id would not need this call). Gates: `ProtectedMiddlewares` → `GUCBridgeMiddleware` → `RequireActiveTenant` (TRIAL-4/§16 A53: `trial_expired`/`suspended` → `403`, `offboarded` → `404`; a `cancelled` tenant reads, `read_only: true`). `RequireActiveMembership` is deliberately not applied — the membership status is in the projection the handler loads anyway (below), so the gate's extra uncached lookup buys nothing, and its `403` for "no row" would contradict I-8's `404`.

```text
proj  = AuthZService.GetMembership(x-tenant-id, x-user-id)   -- I-8, om:memberships cache-through (§6.2)
          -- no row → 404 member_not_found (I-8's own answer)
if proj.status == 'suspended': 403 MEMBER_SUSPENDED            -- AUTH-1 (rev 2.58, OM-1); I-8 returns a suspended row, P-35 does not
if proj.status != 'active': 403 INSUFFICIENT_ROLE              -- any other non-active row
t     = TenantService.Get(x-tenant-id)                         -- om:tenant cache-through (I-9/I-14's source)
return {
  tenant_id, roles: proj.roles,                                -- includes derived "member" first (TR-7)
  departments: [{id: department_id, level: role_level}],       -- x-departments is "<id>:<level>"
  plan: proj.plan,
  feature_flags: proj.feature_flags (+ "read_only" if proj.read_only, not repeated),
  read_only: proj.read_only,
  mfa_freshness_seconds: t.mfa_freshness_seconds,              -- I-14: what AuthZ Enrichment's step-up gate acts on
  locale: t.default_locale,                                    -- I-9
  slug: t.slug,                                                -- rev 2.45: /t/<slug>/ routing (T-1, immutable)
  read_only_until: t.cancelled_at + SUBSCRIPTION_GRACE_DAYS     -- rev 2.58: cancelled tenants only, omitted otherwise
}
```

**Same values as the gateway headers, by construction.** `roles`, `departments`, `plan` and `feature_flags` come from the I-8 projection AuthZ Enrichment builds `x-tenant-roles`, `x-departments`, `x-plan` and `x-feature-flags` from (`iam-authz-enrichment` `usecase/check.go` `buildHeaders`), including its one addition: `read_only` appended to the flag list for a read-only tenant. Like AuthZ Enrichment's own cache, a tenant-level change (plan, status) can lag by up to the `om:memberships` TTL (300 s ± 30 s) unless an eviction or plan-generation bump (CACHE-11) retires the entry first. `mfa_freshness_seconds` and `locale` are read from `om:tenant` instead of I-8's copies: I-8 carries a per-user snapshot of both that P-2 does not evict, and I-14 (not I-8) is the authoritative source for the step-up window (§16 A72). `residency_mode` is not returned (the UI has no use for it).

**Who can reach it.** At the gateway, AuthZ Enrichment denies a caller with no membership row before this service sees the request (`DENY_UNRESOLVABLE_SUBJECT` on I-8's `404`); an operator (platform-realm) token is denied on every non-`/operator` path (`DENY_ROLE_INSUFFICIENT`). The `404`/`403` above are defense in depth. No gateway or AuthZ Enrichment change was needed: the chart's `PathPrefix /api/v1` HTTPRoute already routes `/api/v1/me/*` under the gateway JWT + `ext_authz`, and AuthZ Enrichment's base policy allows any route without a `policy_action` context extension (generic).

**Role vocabulary and UI gating (rev 2.47).** `roles` holds tenant-level roles only, and the set is closed: `member` (derived, always first for an active member, TR-7), `tenant_owner`, `tenant_admin`, `tender_admin`. A user can hold several. Department levels (`preparator`, `reviewer`, `approver`) are never in `roles`; they are per department, in `departments[].level`. A frontend role map must key on these names; a key such as `preparator` never matches `roles`. The source of truth for what each role may do is §10.4 (and the Swagger `Auth` notes per route); the frontend derives UI hints from it and never adds rules of its own. For member management, §10.4 gives:

| UI capability | Routes | Roles |
|---|---|---|
| View the member list and a member (read) | P-4 `GET /members`, P-5 `GET /members/:user_id`, P-9 `GET /departments/:dept_id/members`, P-12 `GET /roles` | any active member (AUTH-1) |
| Manage members: invite, list/revoke invitations, suspend/reactivate, remove, grant/revoke tenant roles, assign departments, reset MFA, resolve a blocked removal, seat usage | P-6, P-30/P-31, P-7, P-8, P-28, P-10/P-11, P-34, P-26, P-27 | `tenant_admin` **or** `tenant_owner` (AUTH-2); granting/revoking `tenant_owner`/`tenant_admin` (P-28, P-6 `initial_tenant_roles`) is `tenant_owner` only (rev 2.58) |

`tender_admin` gives no member-management right. `tenant_owner` must be in any map that grants member management: it is the role the signup owner holds (§8.1), often without `tenant_admin`.

**Response `200`:**

```json
{
  "tenant_id": "6f1c…",
  "roles": ["member", "tenant_admin"],
  "departments": [{"id": "0b7e…", "level": "reviewer"}],
  "plan": "pro",
  "feature_flags": ["ai_drafting"],
  "read_only": false,
  "mfa_freshness_seconds": 300,
  "locale": "en",
  "slug": "acme"
}
```

Lists are `[]`, never `null`. **Response codes:** `200` · `401` (missing/malformed identity headers) · `403 MEMBER_SUSPENDED` (suspended member, rev 2.58) · `403 INSUFFICIENT_ROLE` (any other non-active row) · `403 TENANT_TRIAL_EXPIRED`/`TENANT_SUSPENDED` (tenant gate runs first) · `404 MEMBER_NOT_FOUND`/`TENANT_NOT_FOUND` · `503 db_unavailable`. No cache key of its own, nothing to invalidate.

#### (I-3) `POST /api/v1/internal/tenants/:id/members` — membership add / **invitation acceptance** (§16 A11, extended)

**Caller:** Event Consumer, on a Keycloak `REGISTER` (+ `VERIFY_EMAIL`/`UPDATE_PASSWORD`) webhook (HLD §8.2.2 steps 6–7). **Auth:** internal, system principal + target tenant (IAPI-1/RLS-5).

I-3 gains an **acceptance branch** (PI-4), all within one `RunInTx`:

```text
RunInTx:
  -- match the arriving user to a staged invitation (idx_pi_keycloak_user, falling back to (tenant_id,email)):
  SELECT * FROM pending_invitations
    WHERE tenant_id = $1 AND status='pending'
      AND (keycloak_user_id = $user_id OR email = $email)
    FOR UPDATE;                                            -- PI-8: serialize accept-vs-revoke

  if a pending invitation is found (ACCEPTANCE):
     UPDATE pending_invitations SET status='accepted', accepted_at=now() WHERE id = $inv;   -- PI-2; sets both together to satisfy chk_pi_accepted_at_only_if_accepted + chk_pi_accepted_requires_at
     INSERT tenant_memberships (status='active');                                           -- the seat now shifts from pending→active, still counted once (PI-3); this row IS the 'member' grant (TR-7) — no member row written
     for each role in invitation.initial_tenant_roles:  INSERT tenant_roles (tenant_membership_id=<the row just inserted>, ...) + outbox.Enqueue(TenantRoleGranted)  -- elevated grants only (TR-7); 'member' never in initial_tenant_roles; each grant anchored to the new membership (TR-8); TR-4
     for each m   in invitation.initial_dept_mappings:  INSERT dept_memberships + outbox.Enqueue(DepartmentMembershipGranted)
     COMMIT;   -- the emitted TenantRoleGranted/DepartmentMembershipGranted drive Notification's "onboarding complete" (HLD §8.2.2 step 8, PI-7)
  else (NO pending invitation — federated JIT, or trial-owner self-provisioning):
     behave exactly as before this change: a plain INSERT tenant_memberships (which is itself the 'member' grant, TR-7 — no member row) — the acceptance branch is purely additive.
```

Post-commit, invalidate `om:memberships:{tenant}:{user}`, `om:members:{tenant}:50`, and `om:seat_usage:{tenant}` (§6.1/CACHE-7). If a `pending` invitation exists but has already passed `expires_at`, acceptance is still honoured on a best-effort basis if the user completed the Keycloak link before the sweep ran — but the seat is re-checked under the tenant `FOR UPDATE` lock (SEAT-1) since an expired invite no longer reserved a seat; on an over-cap result the acceptance is rejected and surfaced to the Event Consumer as a `409`, matching the invite-time guarantee that the cap is never breached.

#### (P-28) `PUT /api/v1/tenants/:id/members/:user_id/roles` — multi-role reconcile (§16 A14)

**Auth:** `tenant_admin` or `tenant_owner` (AUTH-2); a delta that grants or revokes `tenant_owner` or `tenant_admin` requires `tenant_owner` — else `403 insufficient_role`, checked before the TM-8 pre-check (rev 2.58, HLD §6.4).

Resolves the gap left by removing role changes from P-7: `top_role` was a single column, so "change the role" was a single-value `PATCH`. Now that a user may hold **multiple** simultaneous tenant-level roles (`tenant_roles`, TR-1), a single-role `PATCH` can't express "add `tender_admin` while keeping `tenant_admin`." P-28 follows a **full-replacement reconcile** shape rather than inventing a new grant/revoke pair of endpoints: simpler for clients (one call states the desired end state) and consistent with the full-replacement convention this LLD uses elsewhere (e.g. O-4's feature-flags override). *(The group→role mapping reconciles that formerly shared this shape — P-15/P-17/P-29 — have moved to `iam-group-mapping`; P-28 is now the sole full-replacement reconcile in Core's public surface.)*

**Request:**
```jsonc
// PUT /api/v1/tenants/:id/members/:user_id/roles
{ "roles": ["tenant_admin", "tender_admin"] }
```

**Response:**
```jsonc
// 200 OK
{ "user_id": "...", "roles": ["tenant_admin", "tender_admin"] }
```

**Behavior (`RunInTx`):**

```sql
-- 0. If the reconcile would REVOKE tenant_owner (tenant_owner is currently held but absent from the
--    request body), FIRST take SELECT ... FOR UPDATE on the tenants row (TM-13) — the same lock SEAT-1
--    uses — so the last-owner check below is serialized against any concurrent owner-affecting op
--    (another P-28, a P-8 removal, a P-7 suspend). Reconciles that don't touch tenant_owner skip the lock.
-- 1. Roles present in the request but not currently granted → INSERT (new tenant_roles row),
--    setting tenant_membership_id to the user's active membership id (looked up once up front;
--    the 404 below already guarantees it exists) so the composite FK fk_tnr_tenant_membership holds (TR-8).
-- 2. Currently-granted roles absent from the request → soft-delete (revoke).
-- 3. Roles present in both → no-op (no event, no record_version bump — TRG-3 parallel).
-- 4. Last-owner guard (TM-8), evaluated on the POST-reconcile state under the lock from step 0:
--    if the tenant would have zero active tenant_owner grants → abort whole tx, 422 last_owner_removal.
```

**Note (§16 A29):** `roles` is the set of **elevated** roles only (`tenant_owner`/`tenant_admin`/`tender_admin`). `member` is derived from the active membership (TR-7), so it is **never** included in the request or the response and is rejected on input (`400 invalid_role`). An **empty** `roles: []` is now valid — it means "revoke all elevated roles, leaving the user a plain member" (the membership itself is the `member` grant; there is no roleless dead end). This reverses the pre-1.10 rule that rejected `roles: []`.

**Response codes:** `200 OK` · `400 invalid_role` (unknown `role_code`, **or `member`** — derived, not assignable, TR-7) · `403 insufficient_role` (caller not `tenant_owner` and the request grants/revokes `tenant_owner`/`tenant_admin`, rev 2.58) · `404` (no active membership for `user_id`) · `422 last_owner_removal` (TM-8 — the request would revoke the tenant's last active `tenant_owner`; rejected with no partial effect, the whole reconcile is one transaction) · `409 optimistic_lock_conflict` is **not** applicable here in the usual single-row sense — each affected `tenant_roles` row is a separate grant/revoke, so concurrent P-28 calls for the same user race at the partial-unique-index level (`uq_tenant_roles_active`) rather than via `record_version`; a losing concurrent `INSERT` for the same `role_code` returns `409 role_already_granted` and the client should re-fetch and retry. **The distinct cross-row race — two concurrent reconciles/removals each dropping a *different* owner and both passing the last-owner check — is prevented by the TM-13 tenant-row `FOR UPDATE` (step 0 above), not by `record_version`; the second operation blocks, re-reads the reduced owner set, and is refused `422 last_owner_removal` (§16 A44).**

**P-28 invariants:**

| # | Invariant |
|---|-----------|
| P28-1 | `PUT .../roles` is a **full-replacement reconcile** of the **elevated** role set — after a successful call, the user's non-revoked `tenant_roles` rows for this tenant **exactly match** the request body's `roles` array. `member` is never among them (TR-7); it is derived, so it is neither stored by this call nor accepted in the request (`400 invalid_role`). **Implemented**: the response is `{user_id, roles}` (deduped + sorted echo of the request body), not the grant/revoke delta the handler previously returned. |
| P28-2 | **An empty `roles: []` is valid (§16 A29)** — it revokes all elevated grants and leaves the user a **plain member**, which is a fully-defined state (the active `tenant_memberships` row *is* the `member` grant, TR-7), not the roleless dead end the pre-1.10 design feared. De-privileging to plain member (`roles: []`) is distinct from removing access entirely — to do the latter, suspend (P-7) or remove (P-8). The old `422 empty_role_set` code is retired (no longer emitted by any path). |
| P28-3 | Revoking the tenant's **last** `tenant_owner` grant is rejected whole-transaction (`422 last_owner_removal`, TM-8) — including when the request is a full role-set replacement that happens to drop `tenant_owner` incidentally (e.g. replacing `["tenant_owner"]` with `["tenant_admin"]` on the sole owner). The check runs against the **post-reconcile** state, not just literal revocations, and — when the reconcile drops `tenant_owner` — **under the TM-13 tenant-row `FOR UPDATE` lock**, so it stays correct even against a concurrent owner-removal on a *different* owner row (§16 A44). |
| P28-4 | Every individual grant/revoke resulting from a P-28 call emits its own `TenantRoleGranted`/`TenantRoleRevoked` event (TR-4) — a request that adds one role and removes another emits **two** events, not one "roles changed" event, so the audit trail is precise about which role changed and in which direction. |

#### (P-24 / P-25) Tenant department activation — activate / deactivate / reactivate

**Auth:** `tenant_admin` or `tenant_owner` (AUTH-2); tenant-scoped under RLS. These manage the **per-tenant `tenant_departments` overlay** — *which* global-catalog departments are active for this tenant. They do **not** touch the global `departments` catalog, which is now owned by the Catalog Service (`iam-catalog-admin`, ADR-0007 §5 — formerly the operator-only O-1/O-2 endpoints, D-3).

**P-24 `POST /api/v1/tenants/:id/departments`** — first-time activation.
- Body: `{ "department_id": "<uuid>" }`.
- Pre-check (TD-1 / D-5): the catalog department must exist and be **globally active** (`departments.is_active = true`), else `422 department_retired`. *(This global-active check is now satisfied against the Catalog Service's department read — `GET /internal/departments`, cached — rather than a local `departments` `SELECT`, ADR-0007 §6.3.)*
- Inserts a `tenant_departments` row with `is_active = true`. If an activation row already exists for `(tenant_id, department_id)` — active **or** inactive — returns `409 department_already_activated` (TD-7); to bring an inactive one back, use P-25 (reactivate), which is an `UPDATE`, not a new `INSERT`.
- System departments are auto-seeded at tenant creation (TD-3), so P-24 is used mainly for operator-added custom departments a tenant has requested.

**P-25 `PATCH /api/v1/tenants/:id/departments/:dept_id`** — toggle an existing activation. *(This is the endpoint referenced by TD-1/TD-6 and the §4.2 D-5 enforcement note.)*
- Body: `{ "is_active": true|false, "record_version": <n> }`.
- `is_active = false` **deactivates** (retires the department for the tenant): existing `dept_memberships` are **retained** and remain valid and auditable (TD-2), but **no new assignments** may be created (TD-6, `422 department_deactivated` on P-10); the department is hidden from the tenant's department-management UI.
- `is_active = true` **reactivates**: the department becomes assignable again — still gated on the catalog being globally active (`422 department_retired` if the global entry is retired, TD-1/D-5).
- Optimistic-locked on `record_version` (API-3; `409 optimistic_lock_conflict`); a no-op toggle does not bump `record_version` (TRG-3).
- The D-5 flag-check deliberately does **not** block P-25 itself (blocking on the row's own `is_active` would make reactivation impossible — see the §4.2 D-5 note).

**Response codes:** `201` created (P-24) · `200` updated (P-25) · `404` catalog department / activation row not found · `409 department_already_activated` (P-24 duplicate) · `409 optimistic_lock_conflict` (P-25) · `422 department_retired` (global catalog entry inactive).

---

#### (P-4) `GET /api/v1/tenants/:id/members` — cursor-paginated member list

**Auth:** any same-tenant member (§5.2 tenant-level reads); tenant-scoped under RLS.

Resolved at MVP (§16 A4) as **keyset pagination** — no offset/page-number param exists.

**Request:**

```
GET /api/v1/tenants/:id/members?limit=50&cursor=<opaque>
```

- `limit` — optional, integer, default `50`, max `100`. Outside range → `400 invalid_limit`.
- `cursor` — optional, opaque string. Omit for the first page. Server-generated only — clients must treat it as a black box and never construct or parse one (PAGE-1).

**Response:**

```jsonc
// 200 OK
{
  "members": [
    { "user_id": "...", "display_name": "...", "roles": ["member"], "status": "active", "created_at": "2026-06-01T12:00:00Z" }
    // "roles" is an array — a user may hold more than one tenant-level role (§16 A14, TR-1)
    // ... up to `limit` rows
  ],
  "next_cursor": "eyJjcmVhdGVkX2F0IjoiMjAyNi0wNi0wMVQxMjowMDowMFoiLCJpZCI6Ii4uLiJ9" // or null if this is the last page
}
```

**Query pattern:**

```sql
SELECT tm.id, tm.user_id, tm.status, tm.created_at,
       COALESCE(array_agg(tr.role_id) FILTER (WHERE tr.role_id IS NOT NULL), '{}') AS roles
FROM tenant_memberships tm
LEFT JOIN tenant_roles tr
  ON tr.tenant_id = tm.tenant_id AND tr.user_id = tm.user_id AND tr.deleted_at IS NULL
WHERE tm.tenant_id = $1
  AND tm.deleted_at IS NULL
  AND ($cursor IS NULL OR (tm.created_at, tm.id) > ($cursor_created_at, $cursor_id))
GROUP BY tm.id, tm.user_id, tm.status, tm.created_at
ORDER BY tm.created_at, tm.id
LIMIT $limit + 1;   -- fetch-ahead: row #(limit+1), if present, becomes next_cursor's source and is trimmed from the response (§21.2)
```

The `LEFT JOIN … GROUP BY` (added rev 0.98 for multi-role support, §16 A14) does not change the pagination contract: grouping is keyed by `tm.id` (already unique per row), so cardinality and ordering are unaffected — a membership with three roles still contributes exactly one row to `members[]`, just with a three-element `roles` array.

Ordering is `(created_at, id)`, **not** `created_at` alone — `created_at` is not unique (bulk invite / SCIM-style joins can share a timestamp), so `id` (uuid PK) is the tiebreaker that gives a total, stable order. Without it, rows sharing a `created_at` value could be skipped or repeated across page boundaries.

The cursor is an opaque, base64-encoded `{created_at, id}` pair of the last row returned. It is **not** a JWT and carries no authority of its own — it is scoped by the `tenant_id` path/RLS context on every request, so a cursor cannot be replayed against a different tenant to read its members.

**Cursor pagination invariants:**

| # | Invariant |
|---|-----------|
| PAGE-1 | The `cursor` is **opaque and server-generated**. Clients must not construct, decode, or rely on its internal structure; the encoding may change between releases without being a breaking change to consumers that treat it as opaque. |
| PAGE-2 | Ordering key is the composite `(created_at, id)`, never `created_at` alone, so that rows sharing a timestamp still have a total, stable order across pages (no skip/dupe at a tied boundary). |
| PAGE-3 | A malformed, tampered, or stale-format cursor returns `400 invalid_cursor`, not a 500 or a silent restart from page 1. |
| PAGE-4 | `limit` is bounded `[1, 100]`, default `50`; a request that fetches `limit + 1` rows to derive `next_cursor` never returns more than `limit` rows in `members[]`. |
| PAGE-5 | **No total-count or page-number semantics are exposed** — this is the accepted trade-off of keyset over offset pagination. A membership added or removed between two page fetches can, at most, shift the single boundary row (standard keyset behavior); it cannot corrupt earlier pages or cause the client to loop. Acceptable because this is a live admin/dashboard list, not a billing or compliance report requiring exact reproducible counts. |

**Response codes:** `200` OK · `400 invalid_limit` · `400 invalid_cursor`.

---

#### (I-8) `GET /api/v1/internal/users/:id/memberships` — AuthZ Enrichment hot path

**The most-called endpoint in the service.** Called by AuthZ Enrichment on every cache miss (HLD §8.3), which means every first request per user per cache TTL. Also called by the LLM Workers as the `llm-system` principal (I-8 only, `llmSystemAllowedRoutes`, rev 2.69), which send `x-tenant-id` and `?tenant_id=` for the target tenant.

```jsonc
// GET /api/v1/internal/users/{user_id}/memberships?tenant_id=<tenant_id>
// corrected — the tenant is a query param, not an x-tenant-id header;
// matches the real InternalHandler.GetMemberships (c.Query("tenant_id"))
// and is what AuthZ Enrichment actually calls today
// 200 OK
{
  "user_id": "2b1f...",
  "tenant_id": "acme-uuid",
  "roles": ["tenant_admin", "tender_admin"], // array — a user may hold multiple tenant-level roles (§16 A14, TR-1)
  "status": "active",                    // MEMBERSHIP status (tenant_memberships.status: active|suspended; a left or deleted membership is not returned — 404, TM-9, rev 2.54 item 2) — not the tenant's subscription status
  "subscription_status": "active",       // §16 A53 — the TENANT's subscription_status (active|past_due|cancelled|suspended|offboarded); lets AuthZ Enrichment reconstruct the access posture on a COLD rebuild, not only from a consumed event
  "read_only": false,                    // §16 A53 — derived: true iff subscription_status='cancelled' (read-only grace, §15.5/HLD §8.10.7). AuthZ folds this into x-feature-flags so writes are denied on a cancelled tenant even on a freshly-rebuilt cache entry
  "plan": "pro",
  "feature_flags": ["sso_enabled", "llm_enabled"], // sorted list of currently-enabled flag names (implemented: AuthZService projects the effective map down to this array; department code resolved via a single om:departments cache read, not a per-department cross-service call)
  "mfa_freshness_seconds": 300, // §16 A20 — tenant's configured Approver re-auth window; AuthZ Enrichment passes this as Keycloak's max_age
  "departments": [
    { "department_id": "engr-uuid", "code": "ENGINEERING", "role_level": "approver" },
    { "department_id": "dsgn-uuid", "code": "DESIGN",       "role_level": "reviewer" }
  ]
}
// 404 if user has no active membership in this tenant
```

**This endpoint now joins four tables, not five (ADR-0008 §14).** Since the `delegations` extraction, the response object **no longer carries `active_delegations[]`** and the SQL **drops the `LEFT JOIN delegations`**: it is composed from a single optimized query joining `tenant_memberships ⋈ tenants ⋈ tenant_roles ⋈ dept_memberships` (active rows only) over the same indexes — one fewer join, no delegation sub-object to aggregate, a strictly smaller query plan. The load-bearing finding (ADR-0008 §6.1/§13.1) is that **no consumer read `active_delegations[]` from I-8 for any decision** — the Workflow Service reroutes/restores from `DelegationStarted`/`DelegationEnded` events, dashboards read User Profile's `user_availability.delegate_id` and the Workflow Service, and AuthZ Enrichment merely *passed the field through* — so removing it costs nothing and makes I-8 **smaller and faster** (ADR-0008 §14: "I-8 is not merely unaffected — it improves"). A consumer that genuinely needs live delegation state reads the Delegation Service's own internal endpoint (the escape hatch, ADR-0008 §6.1). *(Note: the monolith prose listed only four tables here while a fifth, `tenant_roles`, was implicit in the roles aggregation; the accurate before/after is five tables → four.)*

**`subscription_status` / `read_only` (§16 A53).** I-8 projects the **tenant's** `subscription_status` (from the joined `tenants` row) and a derived **`read_only`** flag (`true` iff `subscription_status = 'cancelled'` — the read-only grace, §15.5 / HLD §8.10.7; `false` for `active`/`past_due`, and `suspended`/`offboarded` don't reach here because the realm is disabled / the tenant is terminal). This closes a gap the authenticated-request workflow (`authenticated-request-authorization-workflow.md`, Stage 6) surfaced: AuthZ Enrichment folds the `cancelled → read-only` posture into `x-feature-flags`, but I-8 previously returned only the *membership* `status` and `plan`/`feature_flags` — not the tenant subscription status — so a **cold cache-miss rebuild** for a cancelled tenant could not reconstruct `read_only` and would (incorrectly) allow writes until a `TenantSubscriptionCancelled` event re-arrived. Projecting it here makes the rebuild **self-sufficient and event-independent**: AuthZ derives the write-deny posture from the rebuild alone. (The cached I-8 entry can still lag a *fresh* cancel by up to its 300 s TTL, the same accepted bound as plan changes — AuthZ's own `iam.tenant.events` subscription handles prompt invalidation on the event; the I-8 field is the cold-rebuild floor, not the only signal.) Note the distinction from `status`: `status` is the user's **membership** lifecycle (`active`/`suspended`/`left`), `subscription_status` is the **tenant's** commercial state — two different axes that happen to share the word "suspended."

`feature_flags` in the response is the **effective** set: `planDefaults(tenants.plan)` — read from the **Catalog Service's `plans` catalog** for that tier (§16 A19; sourced via the `om:plans` cache populated from Catalog's `GET /internal/plans`, ADR-0007 §6.3, formerly a local `plans` table / hardcoded service-layer constant map) — merged with `tenants.feature_flags` (the stored per-tenant override delta Core still owns, §16 A18, O-4/T-9), where a per-tenant override always wins over the plan default for the same key. The `plans` catalog is cached (`om:plans`, §6.1) so this merge doesn't add a per-lookup DB/cross-service read on the hot path; on the cold-cache/Catalog-down intersection `planDefaults` falls back to last-known-good (ADR-0007 §10). `mfa_freshness_seconds` (§16 A20, T-10) is a direct passthrough of `tenants.mfa_freshness_seconds` — no merge logic, since it isn't plan-gated. It appears in this I-8 response for convenience, but **its authoritative source for the approver step-up is the tenant-scoped cache `om:tenant`, which P-2 evicts on write (§16 A52, T-10)** — so a `mfa_freshness_seconds` change is effective on the **next** approval request, not bounded by this per-user 300 s snapshot (which P-2 does not evict). This matters because a *tightening* of the window is security-relevant and must not be masked for up to 300 s by a stale per-user projection; the per-user copy here is informational. **The authoritative read path has its own endpoint: `GET /api/v1/internal/tenants/:id/mfa-freshness` (I-14, §16 A72)** — added specifically so a consumer needing the live, `P-2`-evicted value (as AuthZ Enrichment's Approver gate does) has a service-to-service path that isn't this per-user snapshot. (An operator-granted `feature_flags` override (O-4) remains on the accepted ≤300 s per-user bound — it is not security-timing-sensitive the way the MFA window is.) A stale freshness value is never a security *bypass* regardless — Keycloak independently enforces that MFA occurred at all.

*(Dropped from this response at the `delegations` extraction: the `delegation_max_duration_days` / `delegation_review_window_days` passthrough fields — their backing `tenants` columns moved to the Delegation Service's `delegation_tenant_settings` table, ADR-0008 §2.2/DLG-6/7, and P-1/P-2 dropped them symmetrically. Delegation creation/extend now read those bounds locally in the Delegation Service, never via this snapshot.)*

#### (I-1) `POST /api/v1/internal/tenants` — tenant provisioning

**Corrected against the actual code (this section previously drifted — see the note below the invariants).** Idempotent create. Called directly by the Signup BFF / Realm Provisioner over the internal mesh:

```jsonc
{
  "tenant_id":        "acme-uuid",         // required; client-generated UUIDv4/v7 — the pre-allocated tenant UUID (RP-6)
  "slug":             "acme-corp",         // required; immutable after creation
  "name":             "ACME Corporation",  // required
  "plan":             "starter",           // required; ONE OF "starter" | "pro" | "enterprise" (HLD §6.6) — "trial" is NEVER a legal value here: it is the tenant's subscription_status, not its plan tier, and is applied unconditionally by the server below regardless of which plan tier is chosen
  "owner_user_id":    "keycloak-sub-uuid", // required; Keycloak sub of the signup initiator
                                            //   → seeded as first tenant_memberships row (status='active')
                                            //   + a tenant_roles row granting role_id=<tenant_owner Catalog role UUID>
  "default_locale":   "en-US"              // optional; defaults to 'en-US'
}
```

There is **no** `trial_ends_at` or `subscription_started_at` field in this request — both prior LLD revisions showing them here did not match the DTO (`InternalProvisionRequest`, `internal/adapter/inbound/http/dto.go`). `trial_ends_at` is always computed server-side from `plan.trial_duration_days` (a pre-tx `CatalogService.PlanByCode` call, §8.1); `subscription_started_at` is never accepted at create time — it is set later, only by `TenantConverted`/`DirectPaidSignup` (`subscription_started_at = now()`).

`owner_user_id` is the Keycloak `sub` of the user who initiated signup, supplied by the Signup BFF from the JWT of the authenticated signup session. It is used to seed the first `tenant_memberships` row (`status = 'active'`) **and** a `tenant_roles` row granting `role_code = 'tenant_owner'` (`granted_by = owner_user_id` itself, since no other admin exists yet). It is not stored on the `tenants` row itself — ownership is expressed through the role grant, not a dedicated column.

**Idempotency & conflict handling.** The create uses a **single** `INSERT … ON CONFLICT (id) DO NOTHING RETURNING …` (PostgreSQL does not allow two `ON CONFLICT` clauses on one statement, so the earlier "`ON CONFLICT (id)` + `ON CONFLICT (slug)`" phrasing was not literal SQL). Behaviour:

- **Row returned** → newly created; proceed to seed (below) and return `201`.
- **No row returned** (the `id` already exists) → **idempotent replay**: the tenant was already provisioned; return the existing tenant (`200`), no re-seed.
- **Slug owned by a *different* tenant** → a `slug` collision is on the *separate* `uq_tenants_slug` constraint, which `ON CONFLICT (id)` does **not** absorb, so the `INSERT` raises a `unique_violation`; the handler maps it to **`409 slug_already_taken`**.

**Every create is trial-shaped — there is no separate "direct-paid" creation path (resolves RP-6's underlying premise, corrects a prior LLD inaccuracy).** On first create, this endpoint unconditionally inserts `status='trial'`, `realm_id` = the shared trial realm (`SHARED_TRIAL_REALM`, default `trial`, rev 2.64), `realm_type='shared'`, and a computed `trial_ends_at` — regardless of the requested `plan` tier. It also seeds `tenant_departments` for all seven system departments (ENGINEERING, DESIGN, PROCUREMENT, FINANCE, LEGAL, TENDER_BD, CONTRACTS — Gap 10 added the last two), `dept_role_labels` (three rows with default display names), and the owner `tenant_memberships` row (whose creation grants the `tenant_owner` role) — all within the same `RunInTx` as the `tenants` INSERT, and unconditionally emits `TenantCreated` **and** `TrialStarted`. No quota row is seeded here (§16 A26) — Usage & Metering initializes its own per-tenant usage state independently. A tenant that will end up "direct-paid" is created **exactly** this way and then settled to `active` moments later by a consumed `DirectPaidSignup` event (§7.1) — an `UPDATE` that is structurally **identical** to `TenantConverted`'s trial→paid conversion handler (`status='active', subscription_started_at=now(), plan=$2`). The only difference between "trial that later converts" and "direct-paid" in this codebase is which event name settles the row — there is no code path that creates a tenant already `active`/paid or already on a dedicated realm; a dedicated realm, if provisioned, arrives later via `TenantRealmReady`/I-2, the same mechanism trial-to-paid conversion uses. If the platform's product intent is for a genuinely distinct direct-paid path (skip the shared realm and trial status entirely, e.g. per HLD §8.10.6's framing that RP provisions a dedicated realm *before* this row exists), that is a **feature gap**, not merely a documentation gap — flagged here, not implemented.

**(I-1) provisioning invariants:**

| # | Invariant |
|---|-----------|
| I1-1 | Tenant creation is **idempotent on tenant `id`**: replaying the same create for an existing `id` creates no duplicate and returns the existing tenant (`200`), via the single `ON CONFLICT (id) DO NOTHING`. |
| I1-2 | **`slug` uniqueness is global** (`uq_tenants_slug`). A slug owned by a *different* tenant returns `409 slug_already_taken` — raised as a `unique_violation`, a **separate conflict domain** from the `id` PK (they cannot be collapsed into two `ON CONFLICT` clauses). `slug` is immutable after creation (T-1). |
| I1-3 | The **first `tenant_owner` membership** is created during provisioning from `owner_user_id` and is the **sole source of tenant ownership** — ownership is a `tenant_memberships` row, never a `tenants` column; an active tenant must always retain ≥ 1 active owner (TM-8). |
| I1-4 | Provisioning **seeds atomically**: `tenant_departments` (active system departments, TD-3), `dept_role_labels` (the three role rows), the owner `tenant_memberships` row, and the owner's `tenant_roles` grant (`role_id=<tenant_owner Catalog role UUID>`) are all written in the **same transaction** (`RunInTx`) as the `tenants` INSERT — all-or-nothing. Provisioning no longer seeds any quota row (§16 A26) — Usage & Metering initializes its own per-tenant usage state independently, out of band from this transaction. |
| I1-5 | **`TenantCreated` and `TrialStarted` are both emitted unconditionally on every successful create** (corrected — there is no plan-conditional branch: every tenant is created trial-shaped, per the note above). Both are written to the outbox inside the same transaction, so event emission is atomic with the create — no create without its events, no events without the row. |
| I1-6 | **Parked-event replay (rev 2.41, EVT-18).** I-1 takes the tenant's provisioning lock (`pg_advisory_xact_lock` on the tenant id) inside its transaction and, after commit, replays the events the consumer parked for this tenant (`pending_tenant_events`, in `occurred_at` order). It runs on every successful I-1, including an idempotent replay (`200`), which also retries an earlier failed replay. A replay failure is logged and never fails I-1; the `parked-events-replay` CronJob retries it. So a direct-paid tenant created by the BFF's I-1 picks up RP-2's earlier `TenantConverted` and `TenantRealmReady` immediately. |

> **Correction note.** Prior revisions of this section showed a request body with `id`/`trial_ends_at`/`subscription_started_at` fields and described `TrialStarted` as conditional on "the trial signup path" — none of that matches `internal/core/service/provisioning_service.go`'s `TrialSignup` (the sole creation function, field name `tenant_id`, no trial/paid branch) or `internal/adapter/inbound/http/dto.go`'s `InternalProvisionRequest`. Caught while investigating RP-6 (direct-paid `tenant_id` allocation) — the caller-supplied-ID/idempotency answer already given to RP remains correct and is verified in code; only the request shape and the "distinct direct-paid path" framing were wrong.

#### (I-15) `GET /api/v1/internal/tenants/:id/members/:user_id/exists` — grant-time membership-existence check (new)

**Auth:** in-mesh service caller only, per the `/api/v1/internal/*` NetworkPolicy + mesh-mTLS boundary (IAPI-1); runs with the path tenant bound as the RLS tenant (IAPI-6). Not a human-JWT route. The consumers are the two extracted services that lost a composite membership FK across the physical DB split: the **Tender ACL Service** and the **Delegation Service**.

**Why it exists.** Before the extractions, an ACL grant (`tender_acl_entries.tenant_membership_id`, `NOT NULL`) and a delegation (`delegations.delegator_membership_id`/`delegate_membership_id`, both `NOT NULL`) each carried a Postgres composite FK into Core's `tenant_memberships`, guaranteeing at write time that the referenced membership existed and was in the same tenant. Those FKs **cannot cross databases** once the tables live in separate services (ADR-0007 §9, ADR-0008 §6.3). I-15 is the direct, minimal-surface replacement: a synchronous grant-time GET that returns both whether the `(tenant, user)` membership is active **and** its `tenant_membership_id`, so the caller can populate its own `NOT NULL` `*_membership_id` column. Scoped strictly to the write paths that needed the FK — it never sits on an authorization hot path (I-8, or Tender ACL's own I-12-equivalent read never call it).

**Request:**

```
GET /api/v1/internal/tenants/{tenant_id}/members/{user_id}/exists
// x-tenant-id: <tenant_id>  (in-mesh caller sets target tenant; RLS-scoped)
```

**Response:**

```jsonc
// 200 OK — active membership present
{ "active": true,  "tenant_membership_id": "tm-uuid" }
// 200 OK — no active membership (never a 404: absence is a valid answer, not an error)
{ "active": false, "tenant_membership_id": null }
```

"Active" means an un-deleted `tenant_memberships` row with `status = 'active'` for `(tenant_id, user_id)` (TM-9 semantics — a `suspended`/`left`/soft-deleted membership reads `active:false`). The response **must** carry `tenant_membership_id` alongside `active` whenever `active` is `true`: a bare boolean is insufficient by construction, because the caller needs a concrete id to write into its own `NOT NULL` FK-replacement column — this is the corrected contract the sibling `iam-lld-tender-acl-service.md` records at its §7.6.2 (rev 2.3, decision TAC-D11). It is `null` when `active` is `false` (no membership row to reference).

**Consumers and call pattern:**
- **Tender ACL Service — once per grant.** On `POST /api/v1/tenants/:id/tenders/:tender_id/acl` (the extracted P-22), before inserting `tender_acl_entries`, Tender ACL calls I-15; on `active:false` it rejects the grant `422 grantee_not_active_member`, on `active:true` it uses the returned `tenant_membership_id` to populate the row (ADR-0007 §6.5, sibling LLD §7.6.2). Never on the read path (P-21) or the authorization hot path (I-12).
- **Delegation Service — twice per create, one per party.** On delegation create/reassign, Delegation calls I-15 for **both** the delegator and the delegate (concurrently), rejecting the create if either returns `active:false` and using the two returned `tenant_membership_id`s to populate `delegations.{delegator,delegate}_membership_id` (ADR-0008 §6.3, DEL-1/DEL-9). This is the availability-first flow's membership-check stage: `pre-flight → two I-15 checks → PUT /internal/users/:id/availability → RunInTx{ INSERT delegations }`.

**Authz:** internal / mTLS-only (IAPI-1); no JWT, no tenant-user role — the mesh boundary is the entire access control. The system principal is accepted here (AUTH-5).

#### (I-16) `GET /api/v1/internal/subscription-lapses` — subscription-lapse bulk read (new, §16 OQ-9/RP-C3)

**Auth:** in-mesh service caller only (IAPI-1); no JWT, no tenant-user role — same mesh-mTLS-only boundary as I-15. The consumer is the Realm Provisioner's own lapse sweep (RP-C3, §8.8 of the Realm Provisioner LLD).

**Why it exists.** RP-C3 emits `TenantSuspended(source=billing_lapse)` once a `cancelled` tenant's grace period elapses (T-11/T-16, §16 OQ-7) — but RP has no way to learn `cancelled_at` for any tenant: O&M's only production onto `iam.tenant.events` (the one topic RP partially consumes, via `tenant-realm-q`) is `TenantCreated`/`TrialStarted`. RP reported this as a genuine blocker, not a missing implementation detail on their side — `SubscriptionStatusReader`'s own naming already assumed a poll/query pattern, matching this LLD's own precedent (I-11, I-15) for cross-service reads, but O&M had never published the endpoint.

**Deliberately pull, not push — unlike RP-4's resolution (§18.3) for trial-expiry.** RP-4 established that O&M exposes *no* batch "expired trials" endpoint: RP seeds `trial_ends_at` once (via `TrialStarted`) and sweeps it locally forever after, because trial expiry is strictly one-directional. Subscription cancellation is **not** — a customer can resubscribe before grace elapses (`TenantReactivated`), which a push model would have to represent as a second event RP must consume and reconcile against its own locally-cached state, with the attendant missed-delivery/out-of-order risk. A pull model sidesteps that entirely: O&M's `tenants` row already is the single source of truth, so RP simply asks it fresh on every sweep instead of keeping a shadow copy that could drift.

**Request:**

```
GET /api/v1/internal/subscription-lapses
// No x-tenant-id — cross-tenant by design, the only internal route that is.
```

**Response:**

```jsonc
// 200 OK
{
  "tenants": [
    { "tenant_id": "t-uuid", "realm_id": "acme", "realm_type": "dedicated", "cancelled_at": "2026-07-15T00:00:00Z" }
  ]
}
```

Every tenant with `status = 'cancelled'` and `cancelled_at <= now() - SUBSCRIPTION_GRACE_DAYS` (default 30, §12) — O&M does the grace-period arithmetic itself so the rule is single-sourced rather than living in two independently-configured services. `realm_id`/`realm_type` are included so RP can act (suspend the realm) without a second lookup per tenant. Ordered by `cancelled_at ASC` (oldest lapses first); an empty `tenants` array is a normal response, not an error.

**Cross-tenant pool binding (the one thing that makes I-16 different from every other internal route).** Every other route in this catalogue is scoped under `/tenants/:id` and runs against the RLS-scoped app pool with `x-tenant-id` bound to the target tenant (RLS-5). I-16 has no single target tenant — it must see across all of them — so its repository method (`TenantRepository.ListSubscriptionLapses`) is constructed against the **BYPASSRLS `sysPool`** (`org_membership_migrator`/superuser), the exact same pool the reconciler jobs and the five business-metric exporter goroutines (4 gauges + the `iam_rls_violations_total` counter, added 2026-09-20 — rev 2.6) already use for cross-tenant reads (`cmd/server/main.go`). Calling it against the RLS-scoped app pool would silently narrow the result to at most one row — the caller's own tenant — rather than failing loudly, which is why the port doc comment calls this out explicitly.

**Self-idempotent — no ack, no cursor.** Once RP acts on an entry (emitting `TenantSuspended`, which flips O&M's `status` to `suspended`), that tenant no longer matches `status = 'cancelled'` and drops off the very next poll on its own. There is nothing for RP to acknowledge back to O&M and nothing for O&M to track per-caller.

**Authz:** internal / mTLS-only (IAPI-1); no JWT, no tenant-user role. The system principal is accepted here (AUTH-5).

**Cache posture:** short-TTL, cached under `om:member_exists:{tenant}:{user}` (30 s — the same advisory-for-write-path posture as `om:seat_usage`, CACHE-5), sufficient because this gates admin-cadence grant actions, not a per-request path, and the caller re-checks on each grant. A stale `active:true` at most lets a grant reference a membership that has just gone inactive — inert by the same reasoning as the extracted services' own stale-row inertness (sibling LLD §7.6.3, ADR-0008 §6.5: a grant/delegation referencing a departed party neither routes nor mis-authorizes, since nothing reads it for an authz decision — I-8 already returns `404` for a user with no active membership). Membership writes that flip active↔inactive (I-3 accept, P-7 suspend, P-8/I-5 remove) evict this key alongside `om:memberships`.

**Failure mode:** Core down ⇒ I-15 unreachable ⇒ **new grants/delegations fail closed** (the caller surfaces `503` and the write is not attempted) — it **never** affects existing authorization (Tender ACL's I-12 and Core's I-8 do not call I-15). Latency budget **≤ 50 ms p99** per call, well inside Core's write SLO (ADR-0007 §6.5, ADR-0008 §6.3). Cache-miss falls through to a single indexed Postgres read on `tenant_memberships` (`idx_tm_status`); Postgres/Valkey connectivity failures classify to `503 db_unavailable`/`cache_unavailable` per §5.5.

**Response codes:** `200 OK` (both `active:true` and `active:false` — absence is a valid answer, not `404`) · `503 db_unavailable` / `cache_unavailable` (dependency down). No `404` on a missing membership by design; a malformed `tenant_id`/`user_id` UUID is `400`.

#### (PUB-1) `GET /api/v1/public/tenants/resolve` — pre-login tenant/realm resolution (new, IAM HLD §8.2.7)

**Auth:** none. This is the one endpoint in this service's entire catalogue reachable with **no gateway-injected identity headers at all** — no `x-user-id`, no `x-tenant-id`, no `x-tenant-roles` — because it exists precisely for the moment before any of those can exist: an anonymous browser that has not yet been told which Keycloak realm to authenticate against. Envoy routes it straight to this service, bypassing `ext_authz`/AuthZ Enrichment entirely (IAM HLD §4.2), the same bypass already granted to Keycloak's own `/auth`/`/token` endpoints. Not reachable via `/api/v1/internal/*` or any mesh-only path — it is deliberately public.

**Why it exists.** The HLD's local-account (§8.2.3) and federated (§8.2.4) login flows both begin with a redirect to `auth.bcbpsolutions.com/realms/<realm>/protocol/openid-connect/auth` — but neither flow ever specified how the browser learns `<realm>` when it arrives with no prior context (a bare visit, "Sign in" with no bookmarked `/t/<slug>` URL). A paid tenant's realm is deterministic from its slug (`tenant-<slug>`), but a trial tenant has none — every trial tenant shares the single `trial` realm, distinguished only by an internal `tenant_id` (§4.1/§4.2 `tenants.realm_type`). This endpoint is the identifier-first lookup that closes that gap (IAM HLD §8.2.7, added v1.49), and Org & Membership is the natural owner: it already holds `tenants.slug`, `tenants.realm_id`, and `tenants.realm_type` (§4.2), and no other service needs to be involved.

**Request:**

```
GET /api/v1/public/tenants/resolve?identifier=<email-or-slug>
```

No headers of any kind are required or read. `identifier` is a company slug or the email of a still-pending invitation (§16 OQ-11: an already-active member's email is not resolvable, since this service stores no email for active members). It is validated only for shape (trimmed, 1–254 characters, counted as Unicode code points — rev 2.58; not existence — a no-match is a normal `200`, per PUBRES-2).

**Lookup (rev 2.14).** One SQL statement over `tenants` (slug = identifier, `deleted_at IS NULL`) `UNION ALL` `pending_invitations ⋈ tenants` (email = identifier as `citext`, `status = 'pending'`, `expires_at > now()`, tenant not deleted). A slug match wins over an email match, and the most recent invitation wins among several. `realm` is `tenants.realm_id`, `strategy` is `tenants.realm_type`, and `tenant_id` is returned only when `realm_type = 'shared'`. Indexes: `uq_tenants_slug` and `idx_pi_email_pending` (migration `000002`). Runs on the BYPASSRLS `sysPool`: the route never binds `app.tenant_id`, so the RLS-scoped app pool would fail closed and silently return no rows.

**Response:**

```jsonc
// 200 OK — dedicated-realm (paid) tenant match
{ "found": true, "realm": "tenant-acme", "strategy": "dedicated" }
// 200 OK — shared-realm (trial) tenant match — tenant_id is required by Keycloak's shared-realm login (PUBRES-4)
{ "found": true, "realm": "trial", "strategy": "shared", "tenant_id": "t-uuid" }
// 200 OK — no match (never a 404 — see PUBRES-2)
{ "found": false }
```

**Consumers:** the frontend's pre-login screen (IAM HLD §8.2.7 "cold-start path") — called once, before either the local-account or federated authorization-endpoint redirect is constructed. No IAM service consumes this response; it terminates at the browser.

**Cache posture:** **none.** Unlike every other read in this catalogue, PUB-1 is deliberately **not** cached — caching a keyed-by-identifier lookup would either (a) risk serving a stale `found:false` past the moment a matching tenant is created, confusing a brand-new user, or (b) become a second surface to reason about for the constant-time/shape anti-enumeration guarantee (PUBRES-2), which is far simpler to hold when every call reaches Postgres directly. The query is a single indexed statement (`uq_tenants_slug` / `idx_pi_email_pending`, §4.2) — cheap enough that the hot-path caching discipline the rest of this LLD applies (I-8, §6) does not apply here; this is a pre-login, low-QPS path, not an authorization hot path.

**Failure mode:** Postgres unavailable ⇒ `503 db_unavailable` (§17) — same classification as every other read in this catalogue, via `wrapConnErr`. There is no fallback/degraded answer to give: without a real lookup, the endpoint cannot honor PUBRES-2's constant-shape guarantee (a fabricated `found:false` would be indistinguishable from a real one, which is fine for anti-enumeration but wrong for a user whose tenant does exist). Rate-limiting and CAPTCHA (PUBRES-3) are enforced at the gateway, ahead of this handler — this service does not implement its own IP-keyed throttle.

**Response codes:** `200 OK` (both `found:true` and `found:false` — never `404`, PUBRES-2) · `400 invalid_identifier` (malformed/empty `identifier`) · `503 db_unavailable` (Postgres down, §17).

**Second caller — the Signup BFF's slug pre-check (rev 2.38, BFF open gap A-3).** Before RP-1 creates the Keycloak user, the Signup BFF calls PUB-1 server-side (mesh, `bff/bff-signup` principal, exact path; §10.2) with the requested slug and refuses the signup with its own `slug_taken` answer on `found:true`, so the user picks another slug *before* any Keycloak account exists. It is a **UX pre-check, not a reservation**, and I-1's `uq_tenants_slug` stays the only authority: (a) a race — another signup takes the slug between the pre-check and I-1 — still ends in I-1 `409 slug_already_taken`; (b) PUB-1 matches only live tenants (`deleted_at IS NULL`), while `uq_tenants_slug` is a full UNIQUE that **retains an offboarded tenant's slug** (T-6), so such a slug pre-checks as free and then fails I-1. Both leave the BFF's SB-4 retry while the browser is open; an abandoned signup is dead-lettered by the backstop (`IAMSignupProvisioningRejected`, warning) and its Keycloak user is removed by Realm Provisioner's `orphaned-signup-reap` job. PUB-1's response, anti-enumeration shape and metrics are unchanged.

### 5.5 Status codes

Standard semantics across all endpoints (shared with `iam-user-profile` via `gincommon.ErrorResponse`); the service-specific triggers are noted. The full error-code vocabulary is in §17. *(Triggers meaningful only to extracted routes — delegation window/self-delegation codes, tender-ACL grantee/`access_level` codes, and the O-2 `system_department_cannot_be_retired` code — have been dropped; they now live in `iam-delegation`, `iam-tender-acl`, and `iam-catalog-admin` respectively.)*

| Code | Meaning | Representative triggers in this service |
|---|---|---|
| `200 OK` | Read/update succeeded | GETs; PATCH/PUT/DELETE on an existing row; I-15 (both `active:true`/`active:false`) |
| `201 Created` | Resource created | I-1 tenant create; I-3 membership materialised on acceptance; P-24 activate department |
| `202 Accepted` | Request accepted, resource not yet materialised | P-6 invite — a `pending_invitations` row is staged; the membership is created later on acceptance (§16 A11, §8.10) |
| `204 No Content` | Success, no body | idempotent no-op where applicable; P-31 invitation revoke |
| `400 Bad Request` | Malformed request | validation failures; missing required fields; malformed UUID / JSON body; `invalid_role` (P-28, `member` not assignable); `invalid_limit`/`invalid_cursor` (P-4) |
| `401 Unauthorized` | Missing / invalid authentication | absent gateway identity headers on a route that requires them (API-1) |
| `403 Forbidden` | Authenticated but lacks the required role | non-admin attempting a `tenant_admin` mutation; missing `platform_operator` on `/api/v1/operator/*` (AUTH-2 / AUTH-6); `insufficient_role` on I-13 (actor lacks `tender_admin`) |
| `404 Not Found` | Resource absent | unknown tenant / member / department / invitation id (I-15 does **not** 404 on a missing membership — it returns `{active:false}`) |
| `409 Conflict` | Uniqueness or optimistic-lock conflict | `slug_already_taken` (`uq_tenants_slug`, I1-2); `department_already_activated` (TD-7 / P-24); `optimistic_lock_conflict` (`record_version` mismatch, API-3); `workflow_resolution_required` (user is delegate on active workflows — full removal §8.8, or a department demotion/removal §8.8.4, WFI-3/WFI-9); `seat_limit_reached` (active members + pending invitations at/above `licensed_seats`, §16 A10/A11, SEAT-1); `invitation_already_exists` (a pending invite for this email already exists, §16 A11, PI-1); `role_already_granted` (concurrent P-28 insert of the same `role_code`) |
| `422 Unprocessable Entity` | Domain-rule violation | `department_retired` / `department_deactivated`; `member_not_active`; `last_owner_removal` (P-28/O-7 last-owner guard, TM-8); `assignee_ineligible` (I-13 — named assignee fails the node's `(department, level)` rule, §16 A62); `invalid_owner_candidate` (O-7); `invalid_replacement` (replacement user not active or not same-tenant, §8.8 WFI-5) |
| `429 Too Many Requests` | **Invite abuse-throttling only (§16 A41)** | O&M emits `429` **only** for P-6 invite throttling — `reinvite_too_soon` (per-email cooldown, PI-11) and `invite_rate_limited` (per-tenant hourly ceiling, PI-12). It still does **not** meter or rate-limit anything else: quota / API-rate `429`s remain the **gateway**'s and the Usage & Metering Service's (HLD §10.6, §16 A26). |
| `503 Service Unavailable` | Dependency down | `db_unavailable` (Postgres); `cache_unavailable` (Valkey, degraded); `realm_provisioner_unavailable` (Realm Provisioner 5xx/timeout during P-6 invite, §18.3, or during P-34 MFA reset, §16 OQ-8/F6 — both fail-closed); `workflow_service_unavailable` (Workflow Service 5xx/timeout during delegate-impact check or resolution, §8.8, WFI-8) |

All error bodies use `gincommon.ErrorResponse` (`{ code, message, … }`); mutation responses additionally echo `record_version` / `updated_at` for optimistic-lock round-tripping (API-3).
## 6. Caching Design

Cache: AWS ElastiCache Valkey via `go-redis/v9` (HLD §3.3). The service has two distinct hot-path read patterns: (1) the AuthZ Enrichment membership lookup (`I-8`), which fires on every cache miss across all authenticated requests, and (2) the tenant member/department list reads used by dashboard and admin UIs. After the four extractions (ADR-0007 Catalog / Group Mapping / Tender ACL; ADR-0008 Delegation) Valkey additionally serves as Core's **read-through cache for data now owned by other services** — plan and department catalogs (from the Catalog Service) and the three group-mapping resolution sets (from the Group Mapping Service). These read-through entries are advisory projections of another service's authoritative state; they never make Core a system of record for data it no longer owns.

### 6.1 Keys, values, TTLs

**This table is corrected to distinguish keys that are actually read-and-populated (a working cache) from keys that are only ever `DELETE`d on write (invalidation with no populate path — functionally dead today) and one key with no code reference at all.** An earlier revision presented all of these as equally live; verified against `internal/core/service/cache_keys.go`'s actual call sites, only four keys have both a `Get` and a `Set`.

**Working caches (Get + Set):**

| Key | Value | TTL | Invalidated by |
|---|---|---|---|
| `om:memberships:{tenant}:{user}` | JSON of full membership context (I-8 response) plus `plan_gen`, the plan generation it was built under (never returned by I-8) | 300 s ± 30 s jitter | any membership/role/dept write for this user; synchronous user-deletion cascade (§8.9); **a `PlanCatalogChanged` for the tenant's plan** — logically, by generation mismatch (CACHE-11), not by `DEL` |
| `om:plans:gen:{plan}` (new, rev 2.39) | Opaque generation token: the event id of the plan's last `PlanCatalogChanged` | 24 h (only has to outlive the 330 s `om:memberships` maximum) | Set (never deleted) by `CatalogConsumer` on `PlanCatalogChanged`; read by I-8 in the same `MGET` as `om:memberships` (§6.2) |
| `om:tenant:{tenant}` | JSON of tenant record (plan, locale, flags, `mfa_freshness_seconds`) | 600 s | `PATCH /tenants/:id`; Realm Provisioner `PATCH /internal/tenants/:id` — also the source for **I-9** (`GET /internal/tenants/:id/locale`) and **I-14** (`GET /internal/tenants/:id/mfa-freshness`, §16 A72), AuthZ Enrichment's authoritative source for the Approver step-up gate |
| `om:plans` (+ `om:plans:stale`) | JSON of the whole plan entitlement catalog (all three tiers, §16 A19) — the `planDefaults` source for I-8's effective-flags merge. **Read-through from the Catalog Service** (`catalogadmin` client, `GET /internal/plans`; ADR-0007 §6.3) | 600 s primary; **`om:plans:stale` is a second, separate key with a 24h TTL**, refreshed alongside the primary on every successful fetch and read only when the primary has expired **and** the live Catalog call also fails | `PlanCatalogChanged` on `catalog-orgm-q` (both keys `DEL`ed, rev 2.39); TTL self-heal backstops a lost event |
| `om:departments` (+ `om:departments:stale`) | JSON of the tenant-agnostic department catalog — gates admin/JIT department-validity checks, the application-level replacement for the dropped `fk_td_department` DB FK (ADR-0007 §4). **Read-through from the Catalog Service** | 600 s primary; **`om:departments:stale`, 24h**, same stale-if-error pattern as `om:plans:stale` | **TTL self-heal only** |
| `om:grm:{tenant}` (+ `om:grm:stale:{tenant}`) | JSON group→department-role mappings. **Read-through from the Group Mapping Service** (`groupmappingclient`, part of `POST /internal/tenants/:id/group-resolution`; ADR-0007 §6.2) | 600 s primary; **`om:grm:stale:{tenant}`, 24h**, same stale-if-error pattern | Group-Mapping mapping edit (logical trigger) **or TTL self-heal**; see §6.3 |
| `om:gdm:{tenant}` (+ `om:gdm:stale:{tenant}`) | JSON group→department mappings. Read-through from the Group Mapping Service (same `group-resolution` call) | 600 s primary; 24h stale tier | same as `om:grm` |
| `om:gtrm:{tenant}` (+ `om:gtrm:stale:{tenant}`) | JSON group→tenant-role mappings. Read-through from the Group Mapping Service (same `group-resolution` call) | 600 s primary; 24h stale tier | same as `om:grm` |
| `om:seat_usage:{tenant}` | Seat usage (P-27/I-11) | 30 s | request-path membership/invitation writes and every `tenant-orgm-q`/`billing-orgm-q` projection; `invitation-expiry` does not evict it |
| `om:roles:{tenant}` (+ stale tier) | Catalog role list for the tenant, read-through from the Catalog Service (ADR-0009) | 600 s primary; 24 h stale | `RoleCatalogChanged`; role-label `PATCH` |
| `om:roster:{tenant}` | Whole active-member roster for I-21 | 60 s | every membership, tenant-role and dept-membership write |

**Declared but not populated (invalidated on write, never `Get`/`Set` anywhere — verified via `internal/core/service/cache_keys.go`'s own `var _ = ...` block, which exists specifically to suppress the unused-symbol lint until a consuming read path lands):**

| Key builder | Would-be key | TTL claimed | Actual behavior today |
|---|---|---|---|
| `cacheKeyMembers` | `om:members:{tenant}:{limit}` | (none set) | `DELETE`d on membership add/remove/update (`dept_membership_service.go`, `membership_service.go`, `provisioning_service.go`, `group_mapping_service.go`) — but P-4's member-list handler queries Postgres directly on every call; no read path ever checks this key |
| `cacheKeyLocale` | `om:locale:{tenant}` | (none set) | `DELETE`d alongside `om:tenant` on tenant update (`provisioning_service.go`, `tenant_service.go`) — but I-9's `GetLocale` handler reads through `TenantService.Get` (the `om:tenant` cache), not this key. Vestigial. |
| `cacheKeyDeptMembers` | `om:dept_members:{tenant}:{dept}` | (none set) | **Zero call sites anywhere outside `cache_keys.go` and its own unit test** — not read, written, or even deleted on a `dept_memberships` change |

Whether to implement the missing populate path for these three keys, or remove the dead declarations and correct any invariant below that assumes they're live, is an open implementation decision — not resolved by this correction pass.

All tenant-scoped keys are tenant-prefixed. TTLs are deliberately short so a missed invalidation self-heals. **No delegation cache key exists** — `active_delegations[]` left I-8's projection entirely (ADR-0008 §6.1/§14), so there is nothing delegation-shaped to cache or evict here.

**P-35** (`GET /api/v1/me/session-context`, §5.4) has no key of its own: it reads `om:memberships` (through I-8's `AuthZService.GetMembership`, plan-generation check included) and `om:tenant` (through `TenantService.Get`), so every invalidation listed above for those two keys applies to it unchanged.

**PUB-1** (`GET /api/v1/public/tenants/resolve`, §5.4) has no cache key at all, by deliberate design — see its §5.4 spec for the anti-enumeration rationale. It is the only read in this catalogue with zero cache involvement.

### 6.2 Membership lookup algorithm (I-8)

Under ADR-0008 (Option C) I-8's SQL join drops the `LEFT JOIN delegations` leg and its response drops `active_delegations[]`. The projection is a **four-table join** — `tenant_memberships ⋈ tenants ⋈ tenant_roles ⋈ dept_memberships`:

```
key := "om:memberships:{tenant}:{user}"
hit := valkey.GET(key)
if hit:
    return deserialize(hit)

row := pg.Query(
  "SELECT tm.status, t.plan, t.default_locale,
          COALESCE(array_agg(DISTINCT tr.role_id) FILTER (WHERE tr.role_id IS NOT NULL), '{}') AS roles,
          COALESCE(array_agg(dm.*) FILTER (WHERE dm.id IS NOT NULL), '{}') AS departments
   FROM tenant_memberships tm
   JOIN tenants t ON t.id = tm.tenant_id
   LEFT JOIN tenant_roles tr
     ON tr.tenant_id = tm.tenant_id AND tr.user_id = tm.user_id AND tr.deleted_at IS NULL
   LEFT JOIN dept_memberships dm
     ON dm.tenant_id = tm.tenant_id AND dm.user_id = tm.user_id AND dm.deleted_at IS NULL
   WHERE tm.tenant_id = $1 AND tm.user_id = $2 AND tm.deleted_at IS NULL
   GROUP BY tm.status, t.plan, t.default_locale",
  tenantID, userID
)
if row == nil:
    return 404

resp := buildMembershipResponse(row)
// Inject the DERIVED 'member' role (§16 A29, TR-7): tenant_roles stores only elevated grants, so the
// effective role set is {member} ∪ elevated. I-8 only reaches here for an ACTIVE membership (I8-3), so
// 'member' always applies. Use a set-union so a stray leftover 'member' row (possible mid-migration,
// rev 1.10) can't produce a duplicate.
resp.Roles = union(["member"], resp.Roles)
valkey.SET(key, serialize(resp), TTL=300s±jitter)
return resp
```

**Plan generation check (rev 2.39, CACHE-11).** The cached value carries `plan_gen`, and the lookup is one `MGET` of `om:memberships:{tenant}:{user}` plus `om:plans:gen:{starter,pro,enterprise}` — the same single round trip as the `GET` it replaces. A hit whose `plan_gen` differs from the current generation of its own `plan` is treated as a miss; the back-fill is stamped with the generation read in that `MGET`, i.e. *before* `planDefaults` is resolved. Because the consumer clears `om:plans` before it bumps the generation, a back-fill stamped with the new generation always resolved `planDefaults` after the clear; one stamped with the old generation is discarded on its next read. When the `MGET` itself fails, I-8 reads Postgres and skips the back-fill. Residual window: a back-fill that fetched CAT-I2 *before* Catalog committed and wrote `om:plans` *after* the consumer cleared it re-seeds the old catalog; that is bounded by the `om:plans` TTL (600 s), as before rev 2.39.

The snippet is **illustrative** (a production build may use `jsonb_agg` or correlated sub-selects), but three SQL details are load-bearing and must survive into the real query:

- **The `tenant_roles` join uses `DISTINCT` in its `array_agg`, the other doesn't.** `tenant_roles` is joined on `(tenant_id, user_id)` only — a 1:N relationship (N = however many roles the user holds, §16 A14) — so no duplication is possible there and `DISTINCT` is technically redundant *given this query shape*, but is included defensively so that if the query is ever restructured (e.g. an additional join added before it) a cross-join fan-out can't silently duplicate role codes. `dm.*` doesn't need it because each row is already a distinct row identity (`dm.id`).
- **`GROUP BY` is required.** Because the scalar columns (`tm.status`, `t.plan`, `t.default_locale`) sit alongside the two `array_agg(...)` columns, PostgreSQL requires them in a `GROUP BY` — otherwise the statement is invalid. (`tm`'s row is unique per `(tenant_id, user_id)`, so grouping by these three collapses the joined rows into the single membership record without changing cardinality.)
- **`NULL` → empty array normalization.** A `LEFT JOIN` with no matching child rows makes `array_agg(dm.*)` (or `array_agg(tr.role_id)`) yield `{NULL}` (an array holding one `NULL`), and a bare aggregate over zero rows yields `NULL`. The `array_agg(...) FILTER (WHERE … IS NOT NULL)` drops the phantom `NULL`, and `COALESCE(…, '{}')` turns the empty result into an **empty array**. So the aggregate always yields `"departments": []`, **never `null`** — which spares AuthZ Enrichment, SDKs, and UI consumers from null-checking the hottest response in the service. For `roles`, the SQL aggregate covers only the **stored elevated** grants (`tenant_owner`/`tenant_admin`/`tender_admin`) and may legitimately be empty for a plain member; the derived **`member`** value is then unioned in at the projection layer (`resp.Roles = union(["member"], …)` above, §16 A29/TR-7), so the response's `roles` is in fact **never empty** for a well-formed (active) membership — but that guarantee now comes from the always-present derived `member`, not from a persisted baseline row. (The `array_agg(...) FILTER (WHERE tr.role_id IS NOT NULL)` + `COALESCE(…, '{}')` still matter: they turn the "no elevated grants" case into a clean empty array for the union rather than a `{NULL}`.)

**Smaller and faster than before (ADR-0008 §14).** ADR-0007 §14 stated flatly that I-8 was untouched by the first three extractions because none of its tables moved; ADR-0008 gives the stronger statement — I-8 is not merely unaffected, it **improves**. The `LEFT JOIN delegations` and the `active_delegations[]` sub-object are removed: I-8 joins four tables over the same indexes, with a strictly smaller query plan and one less aggregation, so its 15 ms p99 cache-hit / 30 ms p99 cache-miss budget can only get looser. The removal was safe because **no consumer read `active_delegations[]` for a decision** (ADR-0008 §6.1): Workflow reroutes/restores from `DelegationStarted`/`DelegationEnded` events on the Delegation Service's own topic, the dashboard reads User Profile's `user_availability.delegate_id`, and AuthZ Enrichment merely passed the field through into `x-*` headers with no policy consuming it. A further consequence follows for this cache: **the `om:memberships` entry no longer needs delegation-write invalidation** — a delegation create/cancel/expiry used to require evicting the delegator's `om:memberships` so the next I-8 read reflected the new `active_delegations[]`; with that sub-object gone, delegation lifecycle no longer touches I-8's projection at all, and the eviction class disappears (§6.3).

**(I-8) invariants:**

| # | Invariant |
|---|-----------|
| I8-1 | I-8 is the **authoritative membership projection** consumed by AuthZ Enrichment to construct the downstream `x-*` identity headers (IAPI-5, HLD §8.3). |
| I8-2 | A cache **miss** (or timeout / Valkey outage) is **always resolved from PostgreSQL** — cache availability never affects correctness, only latency (CACHE-2, §6.4). |
| I8-3 | Only an **active** membership returns a result (`tm.status = 'active' AND tm.deleted_at IS NULL`; TM-9). A user with no active membership in the tenant returns **`404`** — which AuthZ Enrichment treats as "no context → deny" (HLD §5.4 unresolvable-subject → `403` downstream). |
| I8-4 | `departments` is **normalized to `[]`** when no rows exist — never `null` (query-level `FILTER` + `COALESCE`, above). **There is no `active_delegations[]` field** (removed under ADR-0008 Option C, §6.1/§14); the I-8 response object is `{status, plan, default_locale, roles[], departments[]}` — four joined tables, no delegation leg. |
| I8-5 | A successful lookup is cached in `om:memberships:{tenant}:{user}` for **300 s ± 30 s** (jittered, CACHE-4) and invalidated on any membership/role/dept write for that user and on the §8.9 user-deletion cascade (§6.3). **It is no longer invalidated by any delegation write** — delegation state left I-8's projection (ADR-0008 §14), so a delegation create/cancel/expiry evicts nothing here. |

### 6.3 Invalidation

**Local writes** — every successful mutation deletes the affected keys after DB commit (same post-commit `DEL` pattern as User Profile). For membership changes the `om:memberships:{tenant}:{user}` key (a working cache) and the `om:members:{tenant}:50` list key (currently invalidation-only, no populate path — §6.1/CACHE-10) are both deleted. For tenant updates, `om:tenant:{tenant}` (working) and `om:locale:{tenant}` (vestigial, no read path — §6.1) are deleted.

**User-deletion invalidation** — when the synchronous `DELETE /api/v1/internal/tenants/:t/users/:u` cascade (§8.9) soft-deletes a user's memberships, it deletes `om:memberships:{tenant}:{user}` for every tenant the user belonged to (determined from the soft-deleted `tenant_memberships` rows before they are wiped).

**No delegation-write invalidation class (removed, ADR-0008 §14).** Previous revisions carried a fourth invalidation class: a delegation create (§8.6), expiry (§8.7), review-window auto-end (§8.7.1), or delegate-removed end (§8.8) evicted the delegator's `om:memberships` so the next I-8 read carried the updated `active_delegations[]`. With Option C removing that sub-object and the `delegations` table from Core, **this entire class is gone** — Core neither owns delegation rows nor projects delegation state into I-8, so no delegation lifecycle event evicts any Core cache key. Delegation caching, if any, is now the Delegation Service's own concern.

**Read-through caches from other services (populate-on-miss, TTL self-heal, plus a dedicated 24h stale-if-error tier — §6.1).** Five keys now project data Core no longer owns; their invalidation posture reflects that Core cannot see the authoritative write:

- `om:plans` and `om:departments` (from the Catalog Service via the `catalogadmin` client, ADR-0007 §6.3): **invalidated by Catalog's events on `catalog-orgm-q`, TTL self-heal (600 s primary) as backstop.** `DepartmentCatalogChanged` `DEL`s `om:departments` + `:stale`; `PlanCatalogChanged` `DEL`s `om:plans` + `:stale` **and sets `om:plans:gen:{plan}`** (rev 2.39). Catalog publishes fire-and-forget after commit, so a lost event falls back to the TTLs. Neither key sits on I-8's SQL join, and `om:departments` gates only admin/JIT **write** paths (tenant-department activation, dept-membership creation, group-mapping writes). **`om:plans` does reach the I-8 hot read, though** (corrected rev 2.39): it feeds the `planDefaults ⊕ feature_flags` merge, and the merged `feature_flags` are cached inside `om:memberships` for up to 330 s. Clearing `om:plans` alone would leave those entries on the old flags, so the generation bump retires them (CACHE-11) — one `SET` per changed plan, independent of how many tenants or members are on it. Per-member `DEL` was rejected: it needs an unbounded cross-tenant scan of active members on the hot invalidation path. Bound: SNS→SQS delivery plus one consumer poll (seconds), the "seconds to a minute" committed to Commercial. A Catalog outage coinciding with a cold primary-key miss falls back to the separate `om:plans:stale`/`om:departments:stale` key (24h TTL, refreshed on every successful fetch), never a hard write-path failure.
- `om:grm` / `om:gdm` / `om:gtrm` (from the Group Mapping Service via the `groupmappingclient`'s `group-resolution` call, ADR-0007 §6.2): **invalidated on a Group-Mapping mapping edit, or TTL self-heal (600 s primary).** The mapping tables now live in the Group Mapping Service, and an admin mapping edit there is the logical invalidation trigger; because that write is remote, Core's practical guarantee is the 600 s TTL, backstopped by the same 24h `:stale` fallback tier as `om:plans`/`om:departments` on a Group Mapping Service outage coinciding with a cold miss. These three keys are read only by I-10 (login-time JIT, §8.5), never by I-8.

### 6.4 Cache failure mode

Identical to User Profile: Valkey unavailable → fall through to Postgres (degraded latency, not an outage); `/readyz` reports cache degraded; pod stays in service as long as Postgres is healthy. 50 ms read/write timeout (100 ms dial), **hardcoded in `valkey.New`'s client options — not an env-configurable value, there is no `VALKEY_TIMEOUT_MS` var**; a timeout is a miss, falls through to Postgres. For the **read-through** keys (`om:plans`/`om:departments`/`om:grm`/`om:gdm`/`om:gtrm`) a miss falls through to the owning service's internal API (Catalog / Group Mapping) rather than to Postgres — a miss coinciding with that service's outage degrades to the last-known-good snapshot (stale-if-error, ADR-0007 §12) on the write/login paths that use them, never a hot-read failure (none of these keys is on I-8).

### 6.5 Cache invariants

| # | Invariant |
|---|-----------|
| CACHE-1 | **All tenant-scoped cache keys are tenant-scoped** — every such key includes tenant context (`om:…:{tenant}[:…]`). No tenant-scoped cache datum is shared across tenants, mirroring the RLS boundary (RLS-1). (`om:plans` and `om:departments` are deliberately tenant-agnostic catalogs sourced from the Catalog Service, ADR-0007 §6.3 — global reference data, not per-tenant authorization state.) |
| CACHE-2 | **The cache is advisory; the source of truth is authoritative Postgres (Core's, or the owning service's).** Cached authorization/membership state (notably `om:memberships:{tenant}:{user}`) is a performance projection — on any miss, timeout, or Valkey outage the service falls through to Postgres (§6.4) and returns correct results at degraded latency, never a wrong or stale-authoritative answer. The read-through keys extend this: they are advisory projections of another service's authoritative state, resolved from that service on miss. |
| CACHE-3 | **Mutations invalidate synchronously; TTL provides self-healing.** Every successful **local** mutation `DEL`s the affected keys **after DB commit** (§6.3); if an invalidation is ever missed, the short per-key TTL bounds staleness and the entry self-heals on expiry. For read-through keys whose authoritative write is in another service, TTL self-heal is the primary mechanism (§6.3). Invalidation is best-effort on top of a correct-by-expiry design, not a correctness dependency. |
| CACHE-4 | **Membership cache entries use TTL jitter** (`om:memberships:{tenant}:{user}`, 300 s ± 30 s on back-fill) to spread expiry and prevent a cache-stampede on the I-8 hot path when many users' entries would otherwise expire simultaneously. |
| CACHE-5 | **Seat usage is a 30 s read-through cache (§6.1; corrected rev 2.67).** `MembershipService.SeatUsage` (P-27/I-11) reads `om:seat_usage:{tenant}` first and, on a miss, computes usage from Postgres and sets the key with a 30 s TTL (PERF-4). Request-path membership/invitation writes and every `tenant-orgm-q`/`billing-orgm-q` projection `DELETE` it post-commit, so the value is normally fresh. It can be up to 30 s stale if an eviction fails (Valkey is advisory, CACHE-2), and after an `invitation-expiry` sweep, which does not evict it (P-27/I-11 then over-report `pending_invitations` until the TTL lapses — conservative for Billing's floor). SEAT-1 never reads this key: it re-reads Postgres under `FOR UPDATE`, so the hard cap is unaffected. Pinned by `TestMembership_SeatUsage_CacheMissHitAndEvictionOnMembershipWrite` (miss, hit, eviction on a membership write). |
| CACHE-6 | **Local invalidation is post-commit.** Local cache keys are `DEL`ed **only after** the associated database transaction **commits successfully** — never before. This prevents a concurrent read from re-populating the cache with the pre-change value between the evict and the commit, and means a rolled-back transaction leaves the (still-correct) cached value untouched. |
| CACHE-7 | **Membership mutations invalidate the working `om:memberships` projection; `om:members` eviction is currently a no-op against dead state.** Any membership add/remove/role/level change evicts **both** the per-user membership projection `om:memberships:{tenant}:{user}` (the I-8 hot path, a real working cache) **and** the tenant member-list key `om:members:{tenant}:{limit}` — but per CACHE-10/§6.1, nothing ever populates the latter, so that half of this invariant currently evicts a key that was never set. (A delegation write evicts **neither** — delegation state is no longer in I-8's projection, §6.2/ADR-0008 §14.) |
| CACHE-10 | **As designed, only the cursorless first page of P-4 would be cached — and only at the default `limit` — but the read side was never built (§6.1).** The design intent: any request with a non-empty `cursor` bypasses `om:members:{tenant}:{limit}` entirely and reads Postgres directly via `idx_tm_tenant_created`; only `limit=50` (the default) would be cached, so invalidation (CACHE-7) stays a plain single-key `DEL` (`om:members:{tenant}:50`) rather than needing to enumerate every distinct `limit` a caller used. **In the actual code, P-4's handler always reads Postgres directly regardless of cursor or limit** — the key is built and deleted on writes, but no read path calls `Get`/`Set` on it. Treat this invariant as target-state, not current behavior, until the populate path lands. |
| CACHE-8 | **User-deletion cascade evicts per-tenant.** The synchronous `DELETE` cascade (§8.9) evicts `om:memberships:{tenant}:{user}` for **every tenant** in which the user held an active membership — the tenant set is read from the user's `tenant_memberships` rows *before* they are soft-deleted (§6.3), so no projection is orphaned in the cache. (It evicts no delegation cache — there is none — even though the same removal now triggers the async delegation-end cascade in the Delegation Service, ADR-0008 §6.4.) |
| CACHE-11 | **A cached I-8 projection never outlives a catalog change to its plan (rev 2.39).** Every `om:memberships` entry records the `om:plans:gen:{plan}` value read before it was built; I-8 serves it only while that value is still current. `PlanCatalogChanged` clears `om:plans` and then sets the generation (in that order), so effective flags follow the catalog within event delivery time. The consumer never writes `tenants.feature_flags` (T-9). A Valkey error in the consumer returns an error so SQS redelivers; a missing generation key reads as "" and only ever causes extra misses. |
| CACHE-12 | **A fresh read uses no cache (rev 2.79, IAPI-7).** With `Cache-Control: no-cache`, I-8 and I-17 neither read nor write any cache, including the catalog caches and their stale-if-error copies, and set `X-Read-Consistency: fresh`. The header is never set on a path that can serve a cached value. |
| CACHE-9 | **Valkey is a performance dependency, not a correctness dependency.** A cache miss, a 50 ms operation timeout, or a full Valkey outage causes a fall-through to PostgreSQL (or, for read-through keys, to the owning service) — **degraded latency only, never an outage or a wrong answer** (the source of truth is authoritative, CACHE-2). The pod stays **ready** while PostgreSQL is healthy; `/readyz` reports the cache as *degraded* rather than failing the readiness probe (§6.4). |

---

## 7. Event Architecture

### 7.1 Inbound — SQS consumers

This service has three SQS subscriptions: the two lifecycle queues of HLD §9.1, and `catalog-orgm-q` on Catalog's `iam-catalog-events` (cache invalidation only, table below; §3.3.3, Appendix Fix 5). `SQS_CATALOG_ORGM_QUEUE_URL` is required in staging and production since rev 2.39:

**Queue: `tenant-orgm-q`** (subscribes to `iam.tenant.events` SNS topic) — consumes the tenant-lifecycle events **produced by the Realm Provisioner**:

| Event | State change driven in `tenants` |
|---|---|
| `TenantIdentityProvisioned` | **Signup provisioning backstop (rev 2.33).** No `tenants` row at all → run I-1 from the payload (`tenant_id`, `owner_user_id`, `slug`, `name`, `plan`); row exists (live or offboarded) → nothing. Payload I-1 can never accept → DLQ (`provisioning_rejected`) (a payload that fails the consumed schema, e.g. an unknown `plan`, is rejected before this with `schema_violation`, EVT-17); transient failure → retry. Not subject to EVT-14 (no projection). |
| `TenantRealmReady` | Update `tenants.keycloak_realm` (`realm_id`) with the provisioned realm name, set `realm_type='dedicated'` (§16 A22), **and record `keycloak_shard`** (§16 A23, T-12) — all in the same `UPDATE`, so realm name, strategy, and placement never observably disagree. The shard value is chosen by the Realm Provisioner (O&M stores it, never selects it); at MVP it is `'shard-0'`. **Wire-format correction:** RP's frozen `TenantRealmReadyPayload` carries the realm name under `json:"realm"` (not `"realm_id"`) and has **no** `realm_type` field at all — a prior version of this consumer read those two nonexistent field names, and since the `UPDATE` carries no `COALESCE` guard, every real occurrence silently blanked both `realm_id` and `realm_type` to empty strings (only `keycloak_shard` landed correctly). Fixed: the consumer reads `realm` into `realm_id` and hardcodes `realm_type='dedicated'` rather than reading a field RP never sends — safe because this event is, per RP's own frozen payload doc comment, "emitted by RP-2 or RP-3 (never for trial)," i.e. always a dedicated-realm event (RP-INV-2). **Contract aligned (rev 2.12):** `api/asyncapi.yaml`'s `TenantRealmReadyPayload` (and the regenerated `tenant_realm_ready.json`) previously still declared `realm_id`/`realm_type`; it now declares `realm` and `keycloak_shard`, both required with `minLength: 1`, matching RP's producer schema (RP's `tenant_id`/`oidc_clients` pass through the open schema) — so consumed-schema validation (§7.1 "Inbound pipeline") rejects a payload missing either. |
| `TenantConverted` | Set `status='active'`, `subscription_started_at=now()`, `plan`; when converting from `trial`/`trial_expired`, first save the old `plan` in `trial_plan` (rev 2.65), so a revert can restore it. `feature_flags` (the override delta, §16 A18) is untouched — the effective set changes automatically at next read because `planDefaults(plan)` changes; there is nothing to recompute or write. (Uses `subscription_started_at`, this LLD's paid-start column — **not** a `converted_at` column; the HLD's `tenants.converted_at` was consolidated into `subscription_started_at` here per §4.2, and stray `converted_at` references were corrected in the rev 1.26 HLD-conformance audit.) |
| `DirectPaidSignup` | Settle direct-purchase tenant to `status='active'` with the paid plan (`subscription_started_at=now()`). **Handler is structurally identical to `TenantConverted`'s** — there is no distinct direct-paid creation path (§8.1/I-1 note, RP-6): the row already exists, created trial-shaped by I-1 like any other tenant; this event only settles it. |
| `TrialExpired` | Set `status='trial_expired'` (audit-logged); sessions are disabled by the Realm Provisioner. **No deletion at this point** — the tenant is still reactivatable throughout the 15-day grace (§15.4), so deleting now would destroy a recoverable tenant's data. The **hard delete** happens **only after** the grace elapses, in O&M's Phase-2 `trial-cleanup` cron (§13.1/§15.3) — corrected: this is a real `DELETE`, not a soft-delete/PII-scrub, consistent with PAID-1's "trial lifecycle terminates at `trial_expired` → hard delete." |
| `TrialReactivated` | Reset `realm_id`/`realm_type`/`keycloak_shard` to the shared trial realm (`SHARED_TRIAL_REALM`, default `trial` — rev 2.64 / `shared` / `shard-0`), whatever the TRIAL-5 cap, so PUB-1 stops naming a dedicated realm RP-4 deleted on a conversion revert (RP-14, rev 2.60). Then, if `reason='conversion_revert'` (RP-4, rev 2.61): `status='trial'`, fresh trial window, `subscription_started_at`/`cancelled_at`/`suspension_source` cleared, TRIAL-5 cap not applied. Otherwise (missing, `trial_reactivation`, or unknown): restore `status='trial'` and the trial window under the TRIAL-5 cap (§15.4). The new `trial_ends_at` is the payload's `new_trial_ends_at` when present and valid; only an absent or malformed value falls back to the plan's `trial_duration_days` (rev 2.63). On `conversion_revert` the same UPDATE also restores `plan` from `trial_plan` (or keeps the current plan, with a warning, when none was recorded — never a synthetic fallback), resets `licensed_seats` to the trial allowance (10, T-8), and raises `seats_last_event_at` and `plan_last_event_at` to the event's `time`, so a paid seat or plan event Billing committed before the reversal and delivered after it is skipped (rev 2.65). |
| `TenantSuspended` | Set `status='suspended'` and `suspension_source` from the event's `source` field (required: `billing_lapse` or `operator`; a missing, empty or unknown `source` is refused as `schema_violation` and dead-lettered, BUG-14). On `billing_lapse`, also set `cancelled_at = COALESCE(cancelled_at, now())`. On `operator` (new — resolves RP-11, RP-14/§8.12), `cancelled_at` is left untouched — the tenant does not enter the grace/retention clock (§15.5, T-16). |
| `TenantOffboarded` | Set `status='offboarded'` (terminal — Invariant PAID-1); trigger the tenant data-wipe (§15.5). **O&M consumes this event; it does not produce it** (produced by the Realm Provisioner, EVT-7/§16 A54). The Core-side cascade signal that drives the Delegation Service's async row-end is a **distinctly-named** Core event, `TenantMembershipsPurged`, **not** a re-emitted `TenantOffboarded` — see the collision note in §7.3. |
| `TenantReactivated` (**new — resolves F1 of the RP↔O&M alignment review**) | RP emits `source=operator` here to reverse an RP-14 operator-sourced suspension (RP-10). Handled by the **exact same** `applyProjection` case as the `billing-orgm-q` `TenantReactivated` row below — the handler reads no payload fields, so behavior is identical regardless of producer: derives `status` (`active` if ever paid, else `trial`) from `subscription_started_at`, clears `cancelled_at`/`suspension_source` (T-16). EVT-14 recency (`tenants.last_event_at` under the row lock) makes the two producers — Billing on `billing-orgm-q`, RP on `tenant-orgm-q` — safe to interleave: the newest producer-stamped event always wins regardless of which queue delivered it. Previously this event was wired only to `billing-orgm-q`, so an operator un-suspend never reached O&M's projection — the tenant stayed `suspended` forever; the `tenant-orgm-q` SNS filter policy now includes it. |

O&M never consumes its own `TenantCreated`/`TrialStarted` — produce and consume sets are disjoint (HLD §9.1.1 "No self-consumption"). `tenant-orgm-q`'s filter is now **nine** event types (was eight before the F1 fix above).

**Queue: `billing-orgm-q`** (subscribes to `billing.events` SNS topic) — consumes the events **produced by the Billing Service**:

| Event | `status` effect (tenants lifecycle column) |
|---|---|
| `TenantPlanChanged` | Update `plan` (no status change). `feature_flags` (the override delta, §16 A18) is untouched — same reasoning as `TenantConverted` above; a stored override survives a plan change because it's never merged back into the column (T-9). |
| `TenantPaymentPastDue` | Set `status='past_due'` (dunning); **access unchanged** per HLD §8.10.7 (locking out a paying customer over an expired card is the wrong outcome). |
| `TenantSubscriptionCancelled` | Set `status='cancelled'` **and `cancelled_at=COALESCE(cancelled_at, now())`**, together, in the same `UPDATE` (§16 A24, T-11, `chk_cancelled_at_required`) — starts the §15.5 grace/retention clock. `COALESCE` (not a bare `now()`) so a redelivered/replayed event never resets an already-running clock. Also clears `suspension_source` to `NULL` (T-16) — required regardless of prior state, since only `suspended` may carry a non-NULL value. |
| `TenantReactivated` | Set `cancelled_at=NULL` and `suspension_source=NULL` (T-16) unconditionally; `status` is **derived**, not hardcoded to `'active'` — `'active'` if `subscription_started_at IS NOT NULL` (ever paid), else `'trial'` (a never-converted trial tenant that was operator-suspended, T-16) — in the same `UPDATE` (§16 A24, T-11). Only valid before offboarding (§15.5); stops the grace/retention clock. **This is now a two-producer event** (F1 fix, above) — the identical case also fires for RP's `source=operator` delivery on `tenant-orgm-q`. |
| `TenantSeatsChanged` (new, §16 A10) | `UPDATE tenants SET licensed_seats = $new_value`. **No status change and no validation gate** — SEAT-2/SEAT-4: this is an unconditional projection write. Billing ensures `licensed_seats` reductions land only at renewal and never below seats in use (IAM-4), so Core never receives a value that would leave the tenant over cap. Overage is impossible in the prepaid model (SEAT-3, CD-54). Seats are billed independently of plan tier (HLD §6.6/1101), so this is a **distinct** event from `TenantPlanChanged`, not a field added to it. **EVT-14 (BL-OQ-2, rev 2.57):** uses `seats_last_event_at` for its recency guard/watermark — NOT `last_event_at` — so a seat change cannot advance the lifecycle watermark and block a subsequent `TenantConverted` whose timestamp predates it. |

**Queue: `catalog-orgm-q`** (subscribes to `iam-catalog-events`, produced by `iam-catalog-admin`; filter `EventType IN [DepartmentCatalogChanged, PlanCatalogChanged]`) — handled by `CatalogConsumer`, no EVT-14/15/16 guards, never writes `tenants`. Rev 2.39 folded the former `catalog-orgm-plans-q` into this queue: its only reason to exist was a cross-tenant `feature_flags` write over the BYPASSRLS pool, which violated T-9 and is gone.

| Event | Effect |
|---|---|
| `DepartmentCatalogChanged` | `DEL om:departments om:departments:stale`. No payload field read; not deduped (a repeat `DEL` is harmless); a Valkey error is logged and acked (TTL self-heals). |
| `PlanCatalogChanged` | In one `processed_events`-claimed transaction (consumer `catalog`): `DEL om:plans om:plans:stale`, then `SET om:plans:gen:{code} = <event id>` (24 h TTL), retiring every cached I-8 projection of tenants on that plan (CACHE-11). Reads only `code`; a missing or unknown code bumps every plan. `feature_set` is ignored — `planDefaults` is re-read from CAT-I2, never copied into `tenants.feature_flags` (T-9). A Valkey error returns an error so SQS redelivers. The consumed schema is Catalog's registered one (`code`, `change_type`, `feature_set`); before rev 2.39 it required a non-existent `plan_code`. |

O&M does **not** subscribe to `iam.user.events`; the user-deletion membership cascade is handled synchronously via `DELETE /tenants/:t/users/:u` with active-workflow reconciliation (§8.8/§8.9), and JIT membership creation comes from synchronous Event Consumer API calls (HLD §5.3). There is no `realm.events` topic in the HLD — realm-lifecycle events ride `iam.tenant.events` above.

Each queue has a `<queue>-dlq` (`tenant-orgm-q-dlq`, `billing-orgm-q-dlq`, `catalog-orgm-q-dlq`) with RedrivePolicy `maxReceiveCount=5`; platform-events forwards to it first, at receive 4 (EVT-5). All consumers dedup on `processed_events` through `consumer/dedup.go`'s `processOnce` over `port.Inbox` (`postgres.InboxRepository` → `inbox.Store.Process`): the claim (`INSERT … ON CONFLICT DO NOTHING`) is the first statement of the handler's own transaction, so a duplicate is skipped and a concurrent duplicate waits on the claim's row lock (IDEMP-2, §9.2). An event type with no handler is acknowledged by `ackUnknown` (`iam_org_membership_unknown_event_acknowledged_total`), and recorded in `processed_events` like a handled event, so a redelivery is a no-op.

**Recency guard — last-writer-wins on the `tenants` projection (§16 A33, EVT-14; split watermark BL-OQ-2, rev 2.57).** `processed_events` dedups **exact** replays, and EVT-6 blocks **illegal** state transitions — but neither prevents a **reordered or stale** lifecycle event from applying a *legal-but-outdated* change, which at-least-once + **unordered** SNS→SQS delivery will eventually produce. Two concrete hazards this closes: a redelivered-after-reorder `TenantSubscriptionCancelled` landing **after** a `TenantReactivated` (regressing an active tenant back to `cancelled` — both are legal transitions, distinct event IDs), and a stale `TenantPlanChanged` reverting `plan` to an older value. **Every handler for both queues therefore runs, inside the same `RunInTx`:** compare the event's CloudEvents `time` (envelope field, §7.4) against the appropriate watermark under the tenant row lock — **if `event.time <= watermark`, skip the state change** (the event is stale/reordered), still record `processed_events` so it is not redelivered, and increment `iam_org_membership_lifecycle_event_skipped_total` (§11.2); **otherwise apply the change and advance the watermark to `event.time`** in the same `UPDATE`. **Split watermark (BL-OQ-2; plan, rev 2.62):** `TenantSeatsChanged` uses `tenants.seats_last_event_at`; `TenantPlanChanged` uses `tenants.plan_last_event_at`; all other lifecycle events use `tenants.last_event_at`. `TenantConverted` and `DirectPaidSignup` are ordered by `last_event_at` but also set `plan`: they apply their plan only when newer than `plan_last_event_at` (otherwise they keep the current plan and still apply the status change) and advance it when they do. Without the plan split, a Billing `TenantPlanChanged` sent after an RP-4 reversal (stamped later) and delivered first made RP's `TrialReactivated` stale, so the revert was skipped and the tenant stayed `active` on the deleted realm. This prevents a seat-change event (Billing-emitted at T1) from advancing the lifecycle watermark and causing a subsequent `TenantConverted` (at T0 < T1) to be silently skipped. Notes: (a) each watermark is advanced **only** by consumed events of its class, never by tenant-facing API writes; (b) tie (`==`) is treated as stale (skip — defensive no-op for genuine duplicates); (c) this is a **consume-side** guard — it needs no producer change beyond the `time` field the CloudEvents envelope already carries.

**Tenant-state relay to the Workflow Service (§16 A61, EVT-16).** The Workflow engine must pause/resume/terminate/re-route on tenant state (`TenantSuspended`→pause, `TenantOffboarded`→terminate, paid `TenantReactivated`→resume, `TenantPlanChanged`→queue-routing), but the HLD SNS/SQS topology grants it **no** consumer on `iam.tenant.events` or `billing.events` (a prior Workflow mapping on both was removed as out of scope), and those four events are produced by the Realm Provisioner / Billing, not O&M. Rather than grant Workflow two new topic subscriptions and force it to re-implement O&M's EVT-14 last-writer-wins reconciliation, **O&M relays its own settled projection**: whenever a consumed `tenant-orgm-q`/`billing-orgm-q` handler **actually changes `tenants.status` or `tenants.plan`** (i.e. after the EVT-14 recency check applies the change — never on a stale-skip or a no-op), it enqueues a **`TenantStateChanged`** event **in the same `RunInTx`** as the projection `UPDATE` (outbox pattern, so the relay commits atomically with the state and can't diverge). The event carries the resolved `status`/`plan` (+ their previous values and the `cause` source-event type), and is published on `iam.membership.events` — the topic Workflow **already** consumes (`membership-workflow-q`, §7.3.2) — so no topology change is needed on Workflow's side beyond adding `TenantStateChanged` to its filter policy. This keeps O&M the single authority for *effective* tenant state while leaving the raw lifecycle events with their producers. **Cross-service coordination flagged:** the new `TenantStateChanged` type needs an HLD §9.4 catalog addition (recommend-and-confirm, per A32(i)/A46); until Workflow's filter is updated, nothing else changes (existing consumers ignore an event type they don't subscribe to).

**Future-time clamp — poison-pill guard on the recency high-water mark (§16 A40, EVT-15).** Because the guard trusts the producer's wall-clock `time` and advances `last_event_at` to it, a **single mis-stamped producer** (a clock skewed far forward by NTP failure, a container clock drift, or a bad replay tool) could stamp one event with a far-future `time` — which, once applied, would push `last_event_at` into the future and cause **every subsequent correctly-stamped event to be silently skipped** as "stale" until wall-clock catches up, silently **freezing the tenant's projection**. That is the well-known failure mode of last-writer-wins on a wall clock, and note (b)'s "NTP-bounded" reasoning is the happy path, not the failure path. To bound the blast radius, the guard adds a **sanity clamp applied before the recency comparison**: if `event.time > now() + MAX_LIFECYCLE_EVENT_SKEW_SECONDS` (config, default 300 s — comfortably above real NTP skew, §12), the event is treated as **corrupt, not stale** — it is **not applied, `last_event_at` is not advanced, and it is NOT recorded in `processed_events`**; instead the handler **rejects it straight to the DLQ** (returns `ErrPoisonPill`; `sqspipeline/dlq.go`'s router forwards the original message to the queue's DLQ through platform-events' `DLQPublisher` with `DLQReason=future_time_clamp` and acks the source — see "Inbound pipeline" below; it falls back to redelivery, then the library's over-threshold forward and SQS redrive, EVT-5, only if the forward fails) and increments `iam_org_membership_consumed_event_rejected_total{reason="future_time_clamp"}` (§11.2), which pages (a future timestamp is never legitimate — the producer stamps `time` at emit, so it can never validly exceed now by more than transmission latency ≪ 300 s). Failing **loud to the DLQ** rather than applying is the deliberate choice: it surfaces the mis-stamped producer for a human to fix while **never letting one bad clock poison the high-water mark** and wedge the projection. Deferred, not chosen: switching the ordering key from wall-clock `time` to a **producer-supplied monotonic version** per aggregate would remove the skew dependence entirely, but requires a producer-contract change across Billing and the Realm Provisioner; the clamp is the low-cost consume-side guard that closes the poison-pill without that coordination (§16 A40).

**Inbound pipeline (rev 2.12; DLQ forwarding rev 2.15) — Glue decode, consumed-schema validation, immediate DLQ routing.** Every inbound queue (`tenant-orgm-q`, `billing-orgm-q`, `catalog-orgm-q`) is built by `sqspipeline.NewConsumer` and composed by `sqspipeline.Handler` (`internal/adapter/inbound/sqspipeline/`, rev 2.17 — moved out of `cmd/server` so integration tests run the production pipeline against floci). Per delivery:

1. **Envelope parse + Glue decode.** `sqspipeline.NewConsumer` always appends `events.WithConsumerCodec(events.GlueDecodeCodec{})` and `events.WithDLQForwarding(dlqPublisher)`. With forwarding on, a body that is not a valid envelope, a Glue payload that cannot be decoded, and a message past the receive threshold (`SQS_MAX_RECEIVE_COUNT`, default 4, strictly below the queues' `maxReceiveCount=5`) are forwarded by platform-events itself as the original message and deleted only after the forward; before rev 2.15 a malformed body was deleted and only logged, a silent loss on `tenant-orgm-q`. `events.GlueDecodeCodec` is a decode-only `events.Codec` — no Glue client, no registry — whose `Decode` strips the self-describing 18-byte header (`[0x03][0x00][16-byte version UUID]`); its `Encode` always errors (never wired on a publisher). platform-events only calls it when `envelope.dataschema` is non-empty, so plain-JSON producers bypass it. Before this, any upstream envelope Glue-encoded by its producer (non-empty `dataschema`) failed decode on every delivery and ended in the DLQ.
2. **DLQ router** (`sqspipeline/dlq.go`, `routeRejectsToDLQ`, outermost wrapper). platform-events treats every handler error as retryable, so a permanent reject would otherwise burn the receive budget — and EVT-15's clamp, re-evaluated per delivery, could accept a skewed event once wall-clock caught up. `dlqReason` classifies two permanent rejects: `ErrPoisonPill` → `future_time_clamp`, `errSchemaViolation` → `schema_violation`. On either, the **original transport message** (`events.SourceMessageFromContext`: raw body with its Glue framing, and its message attributes, `traceparent`/`TenantID` included) is forwarded through platform-events' `DLQPublisher` with that `DLQReason`, then the source is acked — not a re-serialised, already-decoded envelope, so a redrive is processed exactly like a first delivery. The publisher reads the DLQ from the queue's own `RedrivePolicy` (cached, re-read on expiry). **Startup** (`requireDLQ`): a queue with no usable `RedrivePolicy` stops startup; a transient resolution failure only warns, and the publisher resolves again on the first forward (rev 2.15; before, a one-shot resolution failure disabled routing until restart, and a missing policy was only a warning). If a forward fails, the original error is returned and the message stays on the queue. `platform_dlq_messages_total` counts each forward once (platform-events; this router's forwards as `reason="explicit"`); the reject reason is `iam_org_membership_consumed_event_rejected_total{reason}`. Every other error passes through unchanged (transient → retry, then the over-threshold forward).
3. **Consumer span** (`instrumentedHandler`) — an internal `consumer.<event_type>` span under platform-events' `sqs.receive` span, linked to the originating request through the envelope's `trace_id`/`correlation_id`. The `platform_messages_{received,processed,failed}_total` counters are recorded by platform-events' consumer itself, not by this wrapper.
4. **Consumed-schema validation** (`validateConsumed`). The decoded payload is checked against the **embedded** consumed schema for `env.Type` — the same compiled `schemas/*.json` `ValidatingCodec` uses for produced events, via `ValidatingCodec.Validate`. No Glue call on the receive path, so it keeps working through a Glue outage; it validates this service's own contract (what `api/asyncapi.yaml` says it relies on), not the producer's registry schema. Consumed schemas are OPEN, so new producer fields pass; they were checked against Realm Provisioner's producer schemas (looser or equal) — the Billing and Catalog producer schemas were not available to verify. A type with no embedded schema (`ErrNoSchema`) passes through to `ackUnknown`. A violation increments `iam_org_membership_consumed_event_rejected_total{reason="schema_violation"}`, logs a warning, and returns `errSchemaViolation` → DLQ, never reaching the projection or `processed_events`.
5. **`Handle`** (`MembershipEventConsumer`/`CatalogConsumer`) — dedup, EVT-14/15/16 as above.

### 7.2 Serialization format

**JSON** — identical rationale to `iam-user-profile` (§7.2 of that LLD). The service publishes on two topics; both use JSON. Future gRPC migration would prompt migration to Protobuf (same decision point).

### 7.3 Outbound — SNS topics and event types

The service publishes to two SNS topics via its own local `eventbus.RoutingPublisher` (§3.3.2 — not a `platform-events` type):

**`iam.membership.events`** — membership and role lifecycle (HLD §9.4), plus a tenant-scoped relay O&M places here so consumers that already subscribe to this topic need no extra subscription: `TenantStateChanged` (§16 A61); and, new under ADR-0008, the two **membership-removal cascade signals** consumed by the Delegation Service (`MembershipRevoked`, `TenantMembershipsPurged`). **Delegation lifecycle events are no longer produced here** — `DelegationStarted`/`DelegationEnded`/`DelegationReviewRequested` moved to the Delegation Service's own topic `iam.delegation.events` (ADR-0008 §13.3), along with the `delegations` table and its crons. **CD-54 (LLD rev 2.49):** `TenantSeatOverageStarted` and `TenantSeatOverageResolved` are retired — they are no longer in this topic. `membership-billing-q` is removed (IAM-1).

| Event type | Trigger | Key payload fields |
|---|---|---|
| `DepartmentMembershipGranted` | User added to department | `user_id`, `tenant_id`, `department_id`, `level`, `actor_id` |
| `DepartmentMembershipRevoked` | User removed from department | `user_id`, `tenant_id`, `department_id`, `actor_id` |
| `DepartmentMembershipLevelChanged` | Role level changed in dept | `user_id`, `tenant_id`, `department_id`, `previous_level`, `new_level`, `actor_id` |
| `TenantRoleGranted` | A tenant-level role is granted to a user (initial provisioning, `PUT .../roles` P-28, or additive JIT resolution of a `group_tenant_role_mappings` match, §16 A25/GTRM-4) — one event per `role_id` granted, not a bulk "roles changed" (§16 A14, TR-4; ADR-0009: `role_code` replaced by `role_id` + `role_name`) | `user_id`, `tenant_id`, `role_id` (uuid), `role_name` (string), `actor_id` |
| `TenantRoleRevoked` | A tenant-level role is revoked from a user (§16 A14, TR-4) — one event per `role_id` revoked (ADR-0009: `role_code` replaced by `role_id` + `role_name`) | `user_id`, `tenant_id`, `role_id` (uuid), `role_name` (string), `actor_id` |
| `MembershipRevoked` (**new, ADR-0008 §6.4 / DLG-Q4**) | A user's tenant membership is removed — emitted by the P-8 / I-5 removal cascade (§8.8) once Core commits the membership removal. The **per-user cascade signal** the Delegation Service consumes (on `delegation-cascade-q`) to asynchronously end that user's delegate-side/delegator-side `delegations` rows and clear the User-Profile availability pointer (the row-end that Core used to do in-transaction now lives in the Delegation Service, ADR-0008 §6.4). Request-triggered (has an HTTP origin) | `tenant_id`, `user_id`, `actor_id` |
| `TenantMembershipsPurged` (**new, ADR-0008 §6.4 — see collision note**) | The **tenant-level** cascade signal. Emitted in **two paths**: (1) paid offboarding — `membership_event_consumer.go`, when a consumed `TenantOffboarded` event genuinely transitions a tenant to `offboarded` (§15.5); (2) trial hard-delete — `trial-cleanup` CronJob (`cmd/reconciler/jobs/trial_cleanup.go`), once per hard-deleted `trial_expired` tenant past the 15-day grace (`TRIAL_GRACE_DAYS`), atomically with `HardDeleteTenant` in the same `TxRunner` transaction (§15.3). In both paths the Delegation, Tender-ACL, and Group-Mapping services consume it on their respective cascade queues to run async tenant-scoped cascade-deletes in their separate databases — the async replacement for the dropped `fk_del_tenant` cascade (ADR-0008 §6.4). Consumer/CronJob-triggered (no HTTP origin → sentinel on `ip_address`/`user_agent`, §7.4; `actor_id` is always `SystemActorID` `00000000-0000-0000-0000-000000000001`) | `tenant_id`, `actor_id` |
| `TenderAssigneeOverridden` | Tender assignee overridden — emitted by O&M's **I-13** validate-and-emit endpoint (§5.4, the Workflow Service's call) after O&M validated the new assignee's identity/permissions; it does **not** persist the override record (that is Workflow-execution state the Workflow Service owns, §16 A32(d)/A54/§2.2, OVR-1) | `tender_id`, `tenant_id`, `user_id`, `actor_id` |
| `MFAReset` (**new, §16 OQ-8/F6**) | Emitted by O&M's **P-34** endpoint after `RealmProvisionerClient.ResetMFA` (RP-9) succeeds. The sole audit record for the reset (actor + target) — O&M persists no MFA state of its own; consumed only by the Audit Log's catch-all subscription | `tenant_id`, `user_id`, `actor_id` |
| `TenantStateChanged` | **Tenant-state relay for the Workflow Service (§16 A61, EVT-16).** Emitted iff O&M applies a consumed lifecycle event (§7.1) that actually **changes `tenants.status` or `tenants.plan`** — i.e. the *settled* projection value after the EVT-14 recency guard, not the raw producer event. Carries O&M's authoritative resolved state so the Workflow engine can pause/resume/terminate/re-route on it (`TenantSuspended`→pause, `TenantOffboarded`→terminate, paid `TenantReactivated`→resume, `TenantPlanChanged`→queue-routing) **without** subscribing to `iam.tenant.events`/`billing.events` (which the HLD topology doesn't grant it) and without re-deriving last-writer-wins itself. Deliberately published on `iam.membership.events` (the topic Workflow already consumes) rather than a tenant topic — it is O&M's own projection fact, not a restatement of RP/Billing's raw events. Enqueued in the **same `RunInTx`** as the projection `UPDATE` (outbox), so it never fires on an EVT-14-skipped stale event or a no-op. Consumer-triggered (no HTTP origin, §7.4) | `tenant_id`, `status`, `previous_status`, `plan`, `previous_plan`, `changed_at`, `cause` (the source event type, e.g. `TenantSuspended`) |

> **Producer-collision note — `TenantOffboarded` (resolved; see §16 OQ-1, ADR-0008 §6.4 vs EVT-7/A54).** ADR-0008 §6.4/§9 phrases the offboarding cascade as "Core emits `TenantOffboarded`; the Delegation Service consumes it." But in this LLD's established topology **`TenantOffboarded` is produced by the Realm Provisioner and only *consumed* by O&M** (`tenant-orgm-q`, §7.1; EVT-7/§16 A54 — "O&M does not re-emit `TenantOffboarded`"). Letting Core *emit* an event named `TenantOffboarded` would give one event name **two producers** (RP and Core) on overlapping topics — a genuine schema-governance and provenance hazard (which producer's schema is canonical? which `source`?). **Resolution:** Core does **not** re-emit `TenantOffboarded`. It keeps *consuming* RP's `TenantOffboarded` for the tenant data-wipe (unchanged, EVT-7), and emits a **distinctly-named Core signal, `TenantMembershipsPurged`**, as the tenant-level cascade trigger the Delegation Service consumes; per-user removals use `MembershipRevoked`. This preserves single-producer-per-event-name and keeps O&M's produce/consume sets disjoint (EVT-3). The code now matches this resolution: the outbound schema set at `internal/adapter/outbound/eventbus/schemas/` ships `tenant_memberships_purged.json` as a **produced** schema; `tenant_offboarded.json` is present only as one of the 14 **consumed** schemas (EVT-17 validation of RP's event) — Core consumes `TenantOffboarded` but does not publish it, and it is not in the `glue_codec.go` produced set.

**`iam.tenant.events`** — the three tenant events O&M publishes (HLD §9.4):

| Event type | Trigger | Key payload fields |
|---|---|---|
| `TenantCreated` | New tenant row created | `tenant_id`, `slug`, `plan`, `status` |
| `TrialStarted` | Trial tenant created (trial signup path) | `tenant_id`, `plan`, `trial_ends_at` |
| `TenantSettingChanged` | A tenant setting changed | `tenant_id`, `setting`, `old_value`, `new_value`, `actor_id` |

O&M publishes **nothing else** on these topics. The tenant-lifecycle events consumed by O&M (`TenantConverted`, `TenantRealmReady`, `TenantSuspended`, `TenantOffboarded`, …) are **produced by the Realm Provisioner**, not by O&M (§7.1).

**`ip_address`/`user_agent` are populated on every row of both tables above (§16 A69).** Every event O&M publishes now carries the origin `ip_address` and `user_agent` on its envelope (via `events.WithIPAddress`/`events.WithUserAgent`, `platform-events` v1.3.0+, §3.3.3/§16 A67). **Request-triggered events** — `DepartmentMembership*`, `TenantRole*`, `MembershipRevoked`, `TenderAssigneeOverridden`, `TenantCreated`, `TrialStarted` — source both from the inbound HTTP request that caused the write (`r.RemoteAddr`/`X-Forwarded-For`, the existing middleware convention, and the `User-Agent` header). **Consumer- and CronJob-triggered events have no HTTP request to source from** — `TenantStateChanged` is emitted while *consuming* a lifecycle event (§7.1); `TenantMembershipsPurged` is emitted either while consuming `TenantOffboarded` (§15.5, consumer sentinel) **or** by the `trial-cleanup` CronJob on hard-delete (§15.3, CronJob sentinel `iam-org-membership/trial-cleanup-cron`). For these, O&M populates a documented sentinel instead of leaving the fields `null`: consumer-originated events carry **`ip_address: "system"`**, **`user_agent: "iam-org-membership/event-consumer"`** (`membership_event_consumer.go`); CronJob-originated events carry **`ip_address: "system"`**, **`user_agent: "iam-org-membership/<job>-cron"`** (`cmd/reconciler/jobs/context.go`'s `cronUserAgent`). The sentinels are self-describing and greppable specifically so a future reader — or an audit consumer — never mistakes a system-originated event for a data-quality bug. (**The delegation-CronJob sentinels and the seat-overage-reconcile-cron sentinel are gone** — the delegation crons and their events moved to the Delegation Service under ADR-0008; `seat-overage-reconcile` is retired under CD-54.) See the `EventEnvelope` schema (§7.4) for the field definitions.

#### 7.3.2 SNS → SQS fan-out — consumer queues (§16 A60)

Each published topic fans out **per-consumer** (HLD §9.1.1): one dedicated SQS queue per subscribing service, an SNS subscription optionally narrowed by a **filter policy** on the `EventType` MessageAttribute so a consumer receives only the event types it acts on (not the whole topic firehose). Queue naming follows the same **`<topic-short>-<consumer-short>-q`** convention as this service's own inbound queues (`tenant-orgm-q`, `billing-orgm-q`, §7.1) and the User Profile LLD's inbound queue (`tenant-user-profile-q`, UP §3.3.3); every queue has a matching `-dlq` with `maxReceiveCount=5`, and every consumer dedups on the envelope `id` via its own `processed_events` ledger (HLD §9.3). Each subscription below is an AsyncAPI `receive` operation in the consumer's own `api/asyncapi.yaml`, mirrored against O&M's `send` operation (§7.3.1). **The authoritative subsystem-wide topic→queue→consumer registry is HLD §9.1**; the tables below are O&M's producer-side view of it.

**`iam.membership.events`** (topic short-name `membership`) — SNS name `iam-membership-events`:

| Consumer service | SQS queue (`+ -dlq`) | Events received (SNS filter policy on `EventType`) | Why |
|---|---|---|---|
| Audit Log | `membership-audit-q` | **all** 10 membership/role/removal/override events (no filter — audit is the catch-all sink) | 7-year audit trail of every membership-domain change |
| AuthZ Enrichment | `membership-authz-q` | `DepartmentMembershipGranted`/`Revoked`/`LevelChanged`, `TenantRoleGranted`/`TenantRoleRevoked`, `MembershipRevoked` | evict/refresh the user's `om:memberships` entitlement cache |
| Realm Provisioner | `membership-realm-q` | `DepartmentMembershipGranted`/`LevelChanged` (Approver make/unmake), `TenantRoleGranted`/`TenantRoleRevoked` (admin/owner) | add/drop the `requires-mfa` realm role (§6.5) |
| Notification | `membership-notification-q` | `DepartmentMembership{Granted,Revoked,LevelChanged}`, `TenantRole{Granted,Revoked}`, `MFAReset`, `MembershipRevoked`, `TenantMembershipsPurged` (rev 2.72) | user/admin emails, security notice, push-device and chat-link cleanup — Notification creates the queue and sets this filter, with an `aws:SourceArn` restriction to the topic |
| Workflow Service | `membership-workflow-q` | `TenderAssigneeOverridden`, `DepartmentMembership*`, **`TenantStateChanged`** (§16 A61), **`MembershipRevoked`**, **`TenantMembershipsPurged`** (rev 2.34) | assignee reconciliation (§8.8/§8.9) + **tenant-state pause/resume/terminate/queue-routing** + **removed-user cleanup** (`MembershipRevoked`: the user's templates/default assignees and, on the ungated I-5 path, any live assignments) + **tenant purge** (`TenantMembershipsPurged`: the only signal for a §8.10.3 trial hard-delete, which emits no `TenantStateChanged`) — the relay (§7.1/EVT-16) that spares Workflow a direct `iam.tenant.events`/`billing.events` subscription. (Delegation routing now rides the Delegation Service's own `iam.delegation.events` topic, ADR-0008 §13.3 — no longer this queue's concern) |
| **Delegation Service** (**new, ADR-0008 §6.4/§7**) | `delegation-cascade-q` | **`MembershipRevoked`, `TenantMembershipsPurged` only** (filter policy) | drives the **asynchronous delegation-row-end cascade**: on `MembershipRevoked` end that user's delegate-/delegator-side rows (DEL-6 availability pointer-clear + `DelegationEnded{delegate_removed}` on its own topic, DEL-7); on `TenantMembershipsPurged` end all of the tenant's delegations (the async replacement for the dropped `fk_del_tenant` cascade). The synchronous stranding gate stays in Core (§8.8), so this async leg is safe — the lingering row is inert until ended (ADR-0008 §6.5) |
| Tender-ACL Service | (queue name owned by them) | `MembershipRevoked`, `TenantMembershipsPurged` only | async cascade: soft-delete the departed user's ACL overlays / wipe tenant ACL rows on offboarding |
| Group-Mapping Service | (queue name owned by them) | `TenantMembershipsPurged` only | async cascade: wipe the tenant's group→dept/role mapping rows on offboarding |
| Entitlements Service | `membership-entitlements-q` | `TenantMembershipsPurged` only (CD-25) | purge per-tenant snapshots and overrides on full offboarding; IAM's cascade signal chosen over RP's `TenantOffboarded` per CD-25 pattern |
| Usage & Metering | `membership-usage-q` | `TenantMembershipsPurged` only (CD-25) | purge raw usage events for the tenant on full offboarding; period totals kept as financial records (CD-14 retention) |
| LLM Ingestion Service (**proposed**) | (name TBD — OI-82) | `TenantMembershipsPurged` only | purge tenant corpus on full offboarding; queue name pending LLM team decision (their LLD §12.4) |
| LLM Retrieval & Generation (**proposed**) | `membership-rag-q` (CD-44, rev 2.42 — replaces `iam-rag-purge-q`) | `TenantMembershipsPurged` + `TenantStateChanged` + `MembershipRevoked` (corrected rev 2.70, IAM-1 2026-12-01) | **`TenantMembershipsPurged`** (OQ-29/OQ-75): purge retrieval sets, artefacts, reports, and collection rows for the tenant on full offboarding (R&G LLD §21.1/EVT-15). **`TenantStateChanged`** (OQ-71): see the next row. **`MembershipRevoked`**: purge per-user retrieval context on membership removal |
| LLM Retrieval & Generation (**proposed**) | `membership-rag-q` (CD-44, rev 2.42 — replaces `iam-rag-membership-q`; same queue as the row above) | `TenantStateChanged` (OQ-71) | freeze collections on statuses that stop service (`suspended`, `trial_expired`); restore on reactivation; writes `tenant_lifecycle` as `frozen`/deletes on reactivation (R&G LLD §4.7.5/COL-12) |

**CD-54 (LLD rev 2.49):** `TenantSeatOverageStarted`, `TenantSeatOverageResolved`, and the `membership-billing-q` consumer row have been removed from this table (IAM-1). `licensed_seats` reductions land only at renewal; Core never receives a value below seats in use (IAM-4). **The `MembershipRevoked`/`TenantMembershipsPurged` types and the `delegation-cascade-q` consumer are a new HLD §9.4/§9.1 addition (ADR-0008 §10); the `TenantMembershipsPurged`-vs-`TenantOffboarded` naming is resolved (§7.3 collision note, §16 OQ-1) and only the HLD event-catalog amendment itself remains outstanding.**

**`iam.tenant.events`** (topic short-name `tenant`) — SNS name `iam-tenant-events`; O&M publishes only `TenantCreated`/`TrialStarted` here (the lifecycle events O&M *consumes* on this topic are produced by the Realm Provisioner, §7.1):

| Consumer service | SQS queue (`+ -dlq`) | Events received | Why |
|---|---|---|---|
| Audit Log | `tenant-audit-q` | `TenantCreated`, `TrialStarted` (+ all other producers' tenant-lifecycle events) | audit trail of tenant lifecycle |
| Notification | `tenant-notification-q` | `TenantCreated`, `TrialStarted`, `TenantSettingChanged` (rev 2.72; acts only on `setting=residency_mode`) | welcome / trial-start emails, residency-mode change notice |
| **Realm Provisioner** (**new — resolves RP-4**) | `tenant-realm-q` | `TrialStarted` only (filter policy) | records `trial_ends_at` on its own `tenant_realms` row and runs its own realm-side expiry sweep (RP's own LLD §8.7) — RP does not poll O&M for expired trials, and O&M does not expose a batch "expired trials" endpoint (its internal catalogue is closed: I-1..5, I-8..11, I-13..16 — I-16 is the subscription-*lapse* read, not a trial-expiry feed). O&M's only inbound signal back is the `TrialExpired` event RP produces once its sweep detects the expiry, consumed on `tenant-orgm-q` (§7.1) for the Phase-1 `status='trial_expired'` flip |

(O&M itself consumes this topic via `tenant-orgm-q`, §7.1 — a separate per-consumer queue on the same topic; produce and consume sets are disjoint, so O&M never receives its own `TenantCreated`/`TrialStarted`.)

**Schema governance:** `api/asyncapi.yaml` is the design-time source of truth. JSON Schema Draft-07 files in `internal/adapter/outbound/eventbus/schemas/` are derived from it via `schema-gov extract` and committed to the repo. Registration to AWS Glue Schema Registry is performed by `schema-gov register` (the only safe path — never hand-rolled `aws glue` calls). The full CI pipeline is specified in §7.3.1.

### 7.3.1 AWS Glue Schema Registry and `platform-schemagov`

**`api/asyncapi.yaml` is the design-time contract; AWS Glue Schema Registry (ap-south-1) is the runtime enforcement point. `platform-schemagov` is the CI tool that bridges them.**

`platform-schemagov` is a **Python 3.12 CLI tool** (`schema-gov`), pinned at **0.4 / v0.4.0**. It is **not a Go module and does not appear in `go.mod`** — it has zero presence in application code. **CI installs it from source** (`pip install git+…/platform-schemagov.git@v0.4.0`, authorised by the org `GO_PRIVATE_TOKEN`) because the GHCR package's Actions-access allow-list does not include this repo; the Docker image `ghcr.io/bcbp-solutions-fzc-llc/platform-schemagov:0.4` (`SCHEMA_GOV_IMAGE`) is used only by the local `make` targets, which mount the repo at `/workspace`. The entrypoint is `schema-gov`. *(The `docker run` workflow sketch and `v0.3.0` tag further down this section predate both changes; `.github/workflows/schema-registry.yml` is authoritative.)*

**Workspace layout required by `platform-schemagov`:**

```
<service-root>/                         ← mounted at /workspace
├── api/
│   └── asyncapi.yaml                   AsyncAPI 3.0 spec — required by validate, enforce-lifecycle
└── internal/
    └── adapter/outbound/eventbus/schemas/
        ├── department_membership_granted.json  JSON Schema Draft-07, one file per event type
        ├── membership_revoked.json
        ├── tenant_created.json
        └── ...                         (29: 13 produced + 16 consumed — see §3 repo layout)
```

An empty `internal/adapter/outbound/eventbus/schemas/` directory is treated as an error by `schema-gov validate` (Pass 1 fails with `no schema files found`). **The JSON files are derived from `api/asyncapi.yaml` via `schema-gov extract` and then committed to the repository** — they are not generated at runtime. **No `Delegation*.json` schema files remain in this service's set** — the three delegation event schemas moved to the Delegation Service repo's own schema workspace for the `iam.delegation.events` topic (ADR-0008 §13.3). (See the §7.3 collision note — resolved: the produced set ships `tenant_memberships_purged.json`; `tenant_offboarded.json` exists only as a consumed schema.) The directory holds **28** files — 14 produced, 14 consumed — named `<snake_case_event_type>.json` (e.g. `mfa_reset.json`, the known `extract` naming exception).

**`schema-gov` command reference** (all commands via `docker run`; AWS credentials passed as `-e` flags):

| Command | Purpose | Key flags | Exit code |
|---|---|---|---|
| `validate` | Eight-pass validation (structure → Draft-07 → enum drift → lifecycle → open-schema → consumer-strict → coverage → AsyncAPI structure) | `--asyncapi`, `--schema-dir`, `--no-go-scan`, `--output PATH` | 0 pass · 1 fail · 2 bad args |
| `diff` | Diff two JSON Schema files, detect breaking changes | `--current FILE` (req) `--proposed FILE` (req) | 0 no-break · 1 breaking · 2 bad args |
| `extract` | Derive `*.json` schema files from `api/asyncapi.yaml` (write or drift-check) | `--asyncapi PATH` `--schema-dir PATH` `[--check]` | 0 synced/written · 1 drift/error · 2 bad args |
| `enforce-lifecycle` | Fail if NEVER_SEEN events have wrong lifecycle status; bridge usage observations to lifecycle rules | `--usage-file PATH` (req) `--asyncapi PATH` | 0 clean · 1 violations · 2 bad args |
| `register` | Register/update schemas in Glue (idempotent; never deletes) | `--registry NAME` (req) `--region REGION` `[--dry-run]` `[--force]` `--output PATH` | 0 registered · 1 error · 2 bad args |
| `usage-check` | Query CloudWatch for event publish activity per event type | `--namespace NAMESPACE` (req) `--region REGION` `--lookback DAYS` `--output PATH` | 0 always (informational) |
| `metrics` | Emit operational metrics to CloudWatch and/or Prometheus Pushgateway | `--registry NAME` `--region REGION` `[--pushgateway-url URL]` `[--alarm-sns-arn ARN]` | 0 always |
| `changelog` | Append a changelog entry from a `register` run → `docs/schema-changelog.md` | `--versions-file PATH` `--registry NAME` | 0 written/skipped |
| `prune` | Identify/remove orphaned schemas from Glue (exist in Glue, not in repo) | `--registry NAME` (req) `--region REGION` `[--execute]` `--mode archive\|delete` `--max N` | 0 dry-run ok / pruned · 1 execute errors |

**Validation passes** (run by `schema-gov validate`; all passes attempted even if an earlier one fails):

| Pass | What it checks |
|---|---|
| **1 — Structure** | Schema files have `type: object` and `properties`; empty schema dir fails |
| **2 — Draft-07** | Each `*.json` validates against JSON Schema Draft-07 meta-schema |
| **3 — Enum drift** | Enum values compared against `HEAD~1`; removals/renames are breaking changes. **Requires `fetch-depth: 0` in CI** (reads `git show HEAD~1:api/asyncapi.yaml`). Escape hatch: include `[skip-semantic-check]` in the HEAD commit message — use sparingly |
| **4 — Lifecycle** | Every `components.messages` entry has `x-lifecycle.status`; `deprecated` entries have `deprecated-by` and `retire-after`; overdue `retire-after` dates are errors |
| **5 — Schema shape** | The platform-wide `schema-gov` open-schema guard: any schema declaring `additionalProperties: false` is rejected outright, with no per-service exception mechanism. **This service's schemas are OPEN** (`additionalProperties: true` on all 14 produced payloads, plus `api/asyncapi.yaml` itself — §16 OQ-6, rev 2.11), matching `iam-user-profile`'s convention. This service briefly declared a CLOSED-schema policy instead (documented at length in `asyncapi.yaml`'s `info.description`/`x-forward-compatibility` blocks at the time); that decision was reversed 2026-09-21 once real CI runs against the pinned `platform-schemagov:0.4` image confirmed Pass 5 hard-blocks closed schemas with no exception, making the two policies irreconcilable in practice. |
| **6 — Consumer strict** | Go sources scanned for strict deserializers that would reject new event fields |
| **7 — Coverage** | Every AsyncAPI message has a matching `*.json` in `internal/adapter/outbound/eventbus/schemas/`; unreferenced files warned |
| **8 — AsyncAPI structure** | Required minimal AsyncAPI 3.0 fields (`asyncapi`, `info.title`, `info.version`) present |

**GitHub Actions workflow** (`.github/workflows/schema-registry.yml` in this service repo):

```yaml
name: Schema Governance
"on":
  push:
    branches: [main]
  pull_request:
    branches: [main]

env:
  SCHEMA_GOV: ghcr.io/bcbp-solutions-fzc-llc/platform-schemagov:v0.3.0

jobs:
  schema-gov:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0        # REQUIRED for Pass 3 enum drift (reads HEAD~1)

      - name: Extract schemas (drift-check)
        run: |
          docker run --rm -v ${{ github.workspace }}:/workspace -e GITHUB_ACTIONS \
            $SCHEMA_GOV extract --check
          # Fails if internal/adapter/outbound/eventbus/schemas/*.json has drifted from api/asyncapi.yaml

      - name: Validate schemas
        run: |
          docker run --rm -v ${{ github.workspace }}:/workspace -e GITHUB_ACTIONS \
            $SCHEMA_GOV validate
          # Eight passes; exit 1 blocks merge

      - name: Enforce lifecycle
        run: |
          docker run --rm -v ${{ github.workspace }}:/workspace -e GITHUB_ACTIONS \
            $SCHEMA_GOV enforce-lifecycle

      # diff on PRs — detect breaking changes vs the BASE branch before merge.
      # `--current` must be the base-branch version and `--proposed` the PR version;
      # diffing a file against itself can never detect a break (see note below).
      - name: Diff schemas against base branch
        if: github.event_name == 'pull_request'
        run: |
          base="${{ github.event.pull_request.base.ref }}"
          git fetch --no-tags --depth=1 origin "$base"       # needs fetch-depth: 0 (already set for Pass 3)
          mkdir -p base-eventschema
          for f in internal/adapter/outbound/eventbus/schemas/*.json; do
            name="$(basename "$f")"
            # Materialize the base-branch version into the workspace (visible to the container).
            # A newly-added schema has no base version → skipped (nothing can break).
            if git show "origin/$base:$f" > "base-eventschema/$name" 2>/dev/null; then
              docker run --rm -v ${{ github.workspace }}:/workspace -e GITHUB_ACTIONS \
                $SCHEMA_GOV diff --current "base-eventschema/$name" --proposed "$f"   # exit 1 = breaking → fails the job
            fi
          done

      # register only on push to main — never on PRs
      - name: Register schemas
        if: github.event_name == 'push'
        run: |
          docker run --rm -v ${{ github.workspace }}:/workspace \
            -e AWS_ACCESS_KEY_ID=${{ secrets.AWS_ACCESS_KEY_ID }} \
            -e AWS_SECRET_ACCESS_KEY=${{ secrets.AWS_SECRET_ACCESS_KEY }} \
            -e AWS_REGION=ap-south-1 \
            -e SCHEMA_FREEZE=${{ vars.SCHEMA_FREEZE }} \
            $SCHEMA_GOV register --registry iam-membership-events --output /workspace/schema-versions.json
          docker run --rm -v ${{ github.workspace }}:/workspace \
            -e AWS_ACCESS_KEY_ID=${{ secrets.AWS_ACCESS_KEY_ID }} \
            -e AWS_SECRET_ACCESS_KEY=${{ secrets.AWS_SECRET_ACCESS_KEY }} \
            -e AWS_REGION=ap-south-1 \
            -e SCHEMA_FREEZE=${{ vars.SCHEMA_FREEZE }} \
            $SCHEMA_GOV register --registry iam-tenant-events

      - name: Append changelog
        if: github.event_name == 'push'
        run: |
          docker run --rm -v ${{ github.workspace }}:/workspace \
            $SCHEMA_GOV changelog --versions-file /workspace/schema-versions.json \
                                  --registry iam-membership-events
```

**`SCHEMA_FREEZE`**: set as a GitHub Actions variable (not a secret — it is not sensitive) to block `register` during freeze windows. `register` exits 1 with a clear message when frozen; `--force` overrides for exceptional manual deploys.

**Glue registries.** This service uses two registries (one per SNS topic), each holding its event types as separate Glue schema names. `register` creates the registry if it doesn't exist, then idempotently creates or updates each schema — it compares schema content before writing and emits `UNCHANGED` if content is identical (no Glue write):

| Glue registry | Glue schema name | Data format | Initial version |
|---|---|---|---|
| `iam-membership-events` | `DepartmentMembershipGranted` | JSON | 1 |
| `iam-membership-events` | `DepartmentMembershipRevoked` | JSON | 1 |
| `iam-membership-events` | `DepartmentMembershipLevelChanged` | JSON | 1 |
| `iam-membership-events` | `TenantRoleGranted` | JSON | 1 |
| `iam-membership-events` | `TenantRoleRevoked` | JSON | 1 |
| `iam-membership-events` | `MembershipRevoked` | JSON | 1 |
| `iam-membership-events` | `TenantMembershipsPurged` | JSON | 1 |
| `iam-membership-events` | `TenderAssigneeOverridden` | JSON | 1 |
| `iam-tenant-events` | `TenantCreated` | JSON | 1 |
| `iam-tenant-events` | `TrialStarted` | JSON | 1 |

The three delegation schemas (`DelegationStarted`, `DelegationEnded`, `DelegationReviewRequested`) are **no longer registered by this service** — they belong to the Delegation Service's own `iam-delegation-events` Glue registry (SCHEMA-7's one-registry-per-topic rule, applied to the new topic). This service's `prune` will detect them as orphaned in `iam-membership-events` (present in Glue, absent from this repo) once the Delegation Service's topic is stood up and this service's `main` no longer references them — see the migration note (ADR-0008 §11).

**Schema evolution rules** (enforced by `schema-gov diff`):

| Change type | Action |
|---|---|
| Additive (new optional field) | Register a new schema version in Glue; update `api/asyncapi.yaml`; re-run `schema-gov extract` to sync `internal/adapter/outbound/eventbus/schemas/*.json` |
| Breaking (remove/rename field, type narrowed, enum value removed) | Create a versioned schema (`MembershipRevoked.v2.json`), mark the old schema `deprecated` in `asyncapi.yaml` with `x-lifecycle.status: deprecated`, `deprecated-by`, and `retire-after` date; register both; migrate producers then consumers |
| Retired (all consumers migrated, `retire-after` passed) | `schema-gov enforce-lifecycle` will fail CI — remove the `*.json` file and the deprecated entry from `asyncapi.yaml`; `schema-gov prune` detects any orphaned Glue versions |

**`prune` — orphaned-schema cleanup**: `schema-gov prune --registry <name> --region ap-south-1` runs in dry-run mode by default (output: `schema-prune-metrics.json`). `--execute` archives each version definition to `docs/schema-archive/{name}/v{n}.json` then deletes from Glue, rate-limited by `--max N` (default 10 per run) with `--mode archive` (the default — `delete` skips archiving). A quarterly `schema-health-quarterly.yml` workflow re-runs `schema-gov validate` against the pinned image to enforce lifecycle lint on any schemas that have aged into overdue `retire-after` windows. **The three orphaned `Delegation*` Glue schemas** left behind by the extraction are cleaned up through this path (archived, then deleted) once the Delegation Service owns them on `iam-delegation-events`.

**Operational metrics**: `schema-gov metrics --registry iam-membership-events --pushgateway-url http://pushgateway:9091` emits schema version counts, publish-activity staleness, and lifecycle health to both CloudWatch (`BCBP/SchemaRegistry` namespace) and the Prometheus Pushgateway. Wired as a step in the post-register job on `main` pushes.

**Schema-governance invariants:**

| # | Invariant |
|---|-----------|
| SCHEMA-1 | **`api/asyncapi.yaml` is the canonical event-contract source of truth.** Every event type O&M publishes is defined there first; all other artifacts derive from it. |
| SCHEMA-2 | **JSON Schemas under `internal/adapter/outbound/eventbus/schemas/` are derived artifacts**, generated from AsyncAPI via `schema-gov extract`. CI runs `extract --check` and fails on drift — the `*.json` files are never hand-edited independently of `asyncapi.yaml`. |
| SCHEMA-3 | **Glue registration happens only through `schema-gov register`** (idempotent; never deletes) — never via hand-rolled `aws glue` calls. Registration runs on `main` pushes only, gated by `SCHEMA_FREEZE`. |
| SCHEMA-4 | **A breaking enum modification fails CI.** `schema-gov validate` Pass 3 (enum drift vs `HEAD~1`) treats an enum value removal/rename as breaking and blocks the merge, **unless explicitly exempted** via `[skip-semantic-check]` in the HEAD commit message (used sparingly). Requires `fetch-depth: 0`. |
| SCHEMA-5 | **Event schemas are OPEN (§16 OQ-6, rev 2.11) — reversed from a CLOSED-schema decision that stood from this LLD's rev ~2.3 through rev 2.10.** Every one of the 13 produced payload schemas, on disk and in `api/asyncapi.yaml`, now sets `additionalProperties: true`: consumers ignore unknown fields, adding an optional field is a non-breaking, no-rollout-required change (only removing/renaming a field, changing type/format, narrowing an enum, or widening required fields are breaking, per `asyncapi.yaml`'s `x-forward-compatibility` block). Consumers MUST enable lenient SDK-level deserialization (per `asyncapi.yaml`'s `required-settings`) before the producer starts emitting new fields, or they will crash — Go strict-deserializer scanning (Pass 6) guards this on our own side. Reversed 2026-09-21 once real CI runs against the pinned `platform-schemagov:0.4` image confirmed its Pass 5 (open-schema guard) hard-blocks any closed schema with no per-service exception — an org-level conflict the earlier CLOSED-schema decision could not coexist with in practice. |
| SCHEMA-6 | **Every AsyncAPI message has a corresponding JSON Schema** in `internal/adapter/outbound/eventbus/schemas/` (Pass 7, coverage); an AsyncAPI message with no `*.json` fails CI, and an unreferenced `*.json` is warned. |
| SCHEMA-7 | **Registry topology mirrors SNS-topic topology**: one Glue registry per SNS topic (`iam-membership-events`, `iam-tenant-events`), and one Glue schema per event type within it. A new topic ⇒ a new registry; a new event type ⇒ a new schema in the owning topic's registry. (The delegation events, now on `iam.delegation.events`, live in the Delegation Service's own `iam-delegation-events` registry, not this service's — SCHEMA-7 applied to the extraction.) |
| SCHEMA-8 | **Registration is idempotent.** `schema-gov register` compares schema content before writing and emits `UNCHANGED` when identical — no new Glue version and no registry write. Only a genuine content change produces a new version. |
| SCHEMA-9 | **`SCHEMA_FREEZE` can block registration.** When the `SCHEMA_FREEZE` CI variable is set, `register` exits `1` with a clear message and makes no change; overriding a freeze requires the explicit `--force` flag (for exceptional manual deploys). |
| SCHEMA-10 | **Additive changes version in-place.** Adding a new *optional* field registers a **new Glue schema version** under the same schema name (backward-compatible); `asyncapi.yaml` is updated and `schema-gov extract` re-syncs the `*.json`. No new schema name is created. |
| SCHEMA-11 | **Breaking changes require a versioned contract + coexistence.** A field removal/rename, type-narrowing, or enum-value removal is published as a **new versioned schema** (e.g. `MembershipRevoked.v2.json`); the old schema is marked `deprecated` and both are registered so producers migrate first, then consumers, during a coexistence window. |
| SCHEMA-12 | **Deprecated schemas must declare `deprecated-by` and `retire-after`.** A `deprecated` `x-lifecycle` entry without both fields fails `schema-gov validate` Pass 4 (lifecycle). |
| SCHEMA-13 | **Overdue retirements fail CI.** Once a schema's `retire-after` date has passed, `schema-gov enforce-lifecycle` / Pass 4 **fails** until the `*.json` and the deprecated `asyncapi.yaml` entry are removed — retired contracts cannot silently linger. A quarterly `schema-health-quarterly.yml` re-runs this lint. |
| SCHEMA-14 | **Glue deletion only via `schema-gov prune`, archived first.** No schema version is deleted from Glue except through `schema-gov prune` (orphaned = in Glue, not in repo); it runs dry-run by default and, on `--execute`, **archives** each version to `docs/schema-archive/{name}/v{n}.json` before deletion (`--mode archive` is the default; `delete` skips archiving). The three `Delegation*` schemas orphaned by the extraction are removed through exactly this path. |
| SCHEMA-15 | **Schema-governance health is continuously measured.** After a successful `register`, `schema-gov metrics` publishes schema-version counts, publish-activity staleness, and lifecycle-health metrics to CloudWatch (`BCBP/SchemaRegistry` namespace) and the Prometheus Pushgateway — giving operational visibility into schema evolution and retirement (e.g. a schema registered but never published, or a deprecation nearing its `retire-after`). Wired as a step in the post-`register` job on `main` pushes. |

**Runtime codec — `platform-events`' `events.Codec` (introduced in v1.4.0; v2.0.0 today), adopted (§16 A68; supersedes the earlier "deferred, catalog-only" text here).** Glue is no longer CI-catalog-only: `internal/adapter/outbound/eventbus/glue_codec.go` implements `events.Codec` and is wired per topic.
- **Publish side.** The outbox always stores plain, validated JSON (`ValidatingCodec` at enqueue); `GlueCodec` is applied transiently by the SNS publisher (`events.WithCodec`, one instance per registry/topic, `NoopCodec` when `GLUE_REGISTRY_*_NAME` is unset) — it prepends the 18-byte header `[0x03][0x00][16-byte version UUID]` and echoes the UUID into `envelope.dataschema`. **Version resolution is by definition, not latest (rev 2.12):** at startup, for each of the 14 produced schemas, `NewGlueCodec` calls `glue:GetSchemaByDefinition` with this binary's embedded schema in **exactly** the string `schema-gov register` uploads — Python `json.dumps(schema, separators=(",", ":"))`: compact, key order preserved, non-ASCII `\uXXXX`-escaped (`registeredDefinition` = `json.Compact` + `asciiEscape`) — and requires `Status = AVAILABLE`. The UUID is then fixed for the process lifetime; there is no refresher (the former `GetSchemaVersion(LatestVersion)` lookup, `StartRefresher` 5-minute ticker and `WithLogger` are deleted). "Latest" was wrong during deploy/registration races, after rollbacks, and when a version is registered ahead of its deploy; by-definition always stamps the version that actually describes the payload. A definition that isn't registered yet fails startup — `` resolve glue schema "<name>" in registry "<reg>" by definition: <err> — this binary's schema version isn't registered yet: wait for schema-registry.yml to register it, or run `make schema-verify` `` — so the pod CrashLoops until `schema-registry.yml` registers it, then self-heals. Zero Glue calls per event.
- **Consume side.** platform-events' `events.GlueDecodeCodec` (decode-only, no Glue client/registry) on every inbound queue via `events.WithConsumerCodec` — see §7.1 "Inbound pipeline". Zero Glue calls per event here too.
- **Cross-service note.** Downstream consumers of `iam.membership.events`/`iam.tenant.events` must likewise wire `WithConsumerCodec` (a header-stripping decoder suffices) wherever this service runs with a Glue registry configured, or they receive header-prefixed bytes; still tracked under §16 A68 (recommend-and-confirm, same posture as §16 A32(i)).

### 7.4 AsyncAPI contract

The event contract for `iam.membership.events` / `iam.tenant.events` is specified in **`api/asyncapi.yaml`** (AsyncAPI 3.0) — the single source of truth for channel names, message envelope structure, per-event JSON payload schemas, SQS consumer bindings, and schema version metadata. It is hand-authored rather than generated, since there is no annotation-driven equivalent of `swag` for AsyncAPI documents.

**The canonical spec is referenced here, not reproduced.** Embedding or paraphrasing its contents in this document would duplicate it and invite drift. Consult the file directly for the complete channel/operation/message/schema catalogue (14 produced event types across both topics, plus 14 consumed), the consumer channels and `consumeTenantOrgm`/`consumeBillingOrgm`/`consumeCatalogOrgm` operations, the `info.x-*` governance blocks, and the published/consumed tag grouping; §7.3.1 above covers Glue registry specifics.

> **📄 [`api/asyncapi.yaml`](../../api/asyncapi.yaml)** — AsyncAPI 3.0, hand-authored, CI-validated.
>
> Relative to this file (`docs/lld/iam-lld-org-membership-service.md`) the path is **`../../api/asyncapi.yaml`**; from the repository root it is **`api/asyncapi.yaml`**.

**Envelope shape.** Envelope fields (`id`, `source`, `tenant_id`, `trace_id`, `specversion`, `time`, `subject`, `actor`, `dataschema`, and — §16 A69 — `ip_address`, `user_agent`) sit at the top level and the **event-specific body lives under `data`** — the CloudEvents-style layout used by the User Profile LLD, so both IAM services share one envelope contract. `ip_address`/`user_agent` are populated on **every** published event (§7.3): the origin HTTP request's address/`User-Agent` for request-triggered events, or a documented **sentinel** for the events that have no HTTP request: `"system"` / `"iam-org-membership/event-consumer"` for the consumer-originated `TenantStateChanged` and `TenantMembershipsPurged` (§7.1), and `"system"` / `"iam-org-membership/<job>-cron"` for CronJob-originated events (`trial-cleanup`, etc.). **The delegation-CronJob sentinels and the `seat-overage-reconcile` sentinel are gone** — the delegation crons and their events left Core under ADR-0008; `seat-overage-reconcile` is retired under CD-54. Each per-event `…Payload` schema `allOf`-composes `EventEnvelope` and narrows `data` to that event's fields (the `allOf` intersects on the shared `data` key, constraining it to the specific shape). Every channel message resolves through a `components.messages` entry whose `payload` `$ref`s its `…Payload` schema; `schema-gov` Pass 7 enforces that each message has a matching schema (SCHEMA-6).

### 7.5 Event invariants

*(Consolidated from the suggested EVT-1…EVT-9; exact duplicates were merged — see the change log.)*

| # | Invariant |
|---|-----------|
| EVT-1 | **Inbound scope.** O&M consumes only **externally-produced** events: lifecycle events on `iam.tenant.events` (produced by the Realm Provisioner) via `tenant-orgm-q` and on `billing.events` (produced by Billing) via `billing-orgm-q`, plus `DepartmentCatalogChanged` and `PlanCatalogChanged` (Catalog Service) via `catalog-orgm-q` for cache invalidation only (no EVT-14/15/16 guards, no `tenants` write — rev 2.39). It subscribes to no other topics — in particular **not** the Delegation Service's `iam.delegation.events` (Core reads no delegation state, ADR-0008 §6.1). |
| EVT-2 | **User lifecycle is not event-driven for O&M.** Membership effects of user creation/deletion are applied through **synchronous internal APIs** — the §8.8/§8.9 `DELETE` cascade and the Event Consumer's `POST /internal/…/members` / `dept-memberships` (I-3/I-10) — **not** by consuming `iam.user.events` (O&M is not a subscriber; HLD §9.1). The removal cascade additionally *emits* `MembershipRevoked` so the Delegation Service can end delegation rows asynchronously (ADR-0008 §6.4), but that is an O&M **output**, not a user-event subscription. |
| EVT-3 | **No self-consumption.** O&M never consumes an event it publishes: its two `iam.tenant.events` outputs (`TenantCreated`, `TrialStarted`) are not routed to `tenant-orgm-q`, and it does not consume its own `MembershipRevoked`/`TenantMembershipsPurged`/`TenantStateChanged` on `iam.membership.events`; produce and consume sets are disjoint (HLD §9.1.1). |
| EVT-4 | **Idempotent consumers.** Every inbound consumer dedups on `processed_events` (composite PK `(event_id, consumer)`) through platform-events' `pkg/inbox` (IDEMP-2), so duplicate / re-delivered messages are safely no-ops (§9.3). |
| EVT-5 | **DLQ after 4 attempts (rev 2.15).** platform-events forwards a message that reaches `SQS_MAX_RECEIVE_COUNT = 4` receives to the queue's `<queue>-dlq` (`tenant-orgm-q-dlq`, `billing-orgm-q-dlq`, `catalog-orgm-q-dlq`) via `WithDLQForwarding`; the RedrivePolicy's `maxReceiveCount = 5` is only the backstop. An undecodable body is forwarded on first delivery instead of being dropped. **Permanent rejects skip the retry budget** (rev 2.12): an EVT-15 clamp or an EVT-17 schema violation is forwarded on first delivery (original message, `DLQReason` = `future_time_clamp`/`schema_violation`) and the source acked, via `sqspipeline/dlq.go`'s `DLQPublisher.SendToDLQ` call. A failed send keeps the message on the queue. A queue with no valid RedrivePolicy fails startup. |
| EVT-6 | **Projection integrity.** Consuming a tenant/billing lifecycle event updates the `tenants` projection through the normal write path and **never bypasses tenant-state invariants** — the `subscription_status` enum + `chk_*` guards, PAID-1 (`offboarded` terminal), and T-4/T-5 all still hold (an event cannot drive an illegal transition). |
| EVT-7 | **Terminal offboarding — consumed, not re-emitted.** `TenantOffboarded` (**consumed** from `iam.tenant.events`, produced by the Realm Provisioner — §16 A54) is terminal: it sets the tenant's `status` column (type `subscription_status`) to `'offboarded'` (PAID-1) and initiates the tenant data-wipe (§15.5). No lifecycle event transitions a tenant *out* of `offboarded`. **O&M does not re-emit `TenantOffboarded`**; the Core signal that drives the Delegation Service's async delegation-wipe is the distinctly-named **`TenantMembershipsPurged`** (§7.3 collision note), preserving single-producer-per-event-name and EVT-3. |
| EVT-10 | **Outbox-atomic publishing.** Every event O&M publishes originates from the transactional **outbox**: the business write and the `outbox_events` row are committed in the **same** `RunInTx`, and a background publisher relays committed rows to SNS. No event is emitted without its DB change, and no committed DB change lacks its event (§9.2). This holds for `MembershipRevoked` (enqueued in the removal cascade's `RunInTx`, §8.8.3) and `TenantMembershipsPurged` (enqueued in the offboarding data-wipe `RunInTx`, §15.5). |
| EVT-11 | **Only declared event types are published.** O&M emits only the event types defined in `api/asyncapi.yaml`: the **nine** `iam.membership.events` — `DepartmentMembershipGranted`/`Revoked`/`LevelChanged`, `TenantRoleGranted`/`TenantRoleRevoked`, `MembershipRevoked` (new, ADR-0008), `TenantMembershipsPurged` (new, ADR-0008), `TenderAssigneeOverridden`, `MFAReset` (new, §16 OQ-8/F6, P-34's sole audit signal) — plus the relay `TenantStateChanged`, plus `TenantCreated` / `TrialStarted` / `TenantSettingChanged` on `iam.tenant.events` (**thirteen** total across both topics — 9 + 1 relay on `iam.membership.events`, 3 on `iam.tenant.events`, matching the 13 produced schemas in `eventbus/schemas/`; **CD-54 (LLD rev 2.49):** `TenantSeatOverageStarted` and `TenantSeatOverageResolved` removed — count reduced from 15 to 13); ad-hoc or undeclared event schemas are not permitted — CI (`schema-gov`) fails on drift (SCHEMA-1…SCHEMA-6, §7.3.1). (**Count history:** seven → eight (rev 0.98, `TenantRoleRevoked`, §16 A14) → nine (rev 1.69, `DelegationReviewRequested`, §16 A70) → eight under ADR-0008 (the three `Delegation*` types removed to the Delegation Service's `iam.delegation.events`, `MembershipRevoked` + `TenantMembershipsPurged` added — net −3 +2) → nine with `MFAReset` added → fifteen when `TenantSeatOverage*` pair and `TenantSettingChanged` added → **thirteen** after `TenantSeatOverage*` retired (CD-54, rev 2.49).) |
| EVT-14 | **Projection recency — last-writer-wins guards against reordered/stale lifecycle events (§16 A33; split watermark BL-OQ-2, rev 2.57).** Every `tenant-orgm-q` / `billing-orgm-q` handler compares the event's CloudEvents `time` against the per-class watermark (under the tenant row lock, in the apply `RunInTx`): `TenantSeatsChanged` uses `tenants.seats_last_event_at`; `TenantPlanChanged` uses `tenants.plan_last_event_at` (rev 2.62; `TenantConverted`/`DirectPaidSignup` apply their plan only when newer than it); all other events use `tenants.last_event_at`. An event with `time <= watermark` is **skipped** (state unchanged; still recorded in `processed_events`; `iam_org_membership_lifecycle_event_skipped_total`++); a newer event **applies its change and advances its watermark to `event.time`**. The split prevents a seat-change event from blocking a subsequent lifecycle event (e.g. `TenantConverted`) whose timestamp predates it. This makes the `tenants` projection **order-independent** — the newest producer-stamped event wins regardless of SNS/SQS delivery order. Complements EVT-6: EVT-6 rejects an *illegal* transition; EVT-14 rejects a *stale* one. Neither watermark is advanced by tenant-facing API writes. The recency comparison runs **after** EVT-15's future-time clamp. Tie (`==`) → skip. |
| EVT-16 | **Tenant-state relay is emitted iff the projection actually changed, atomically with it (§16 A61).** When a consumed lifecycle event (`tenant-orgm-q`/`billing-orgm-q`) applies a change to `tenants.status` or `tenants.plan`, the same `RunInTx` enqueues a `TenantStateChanged` event (outbox) carrying the **settled** post-apply `status`/`plan` (+ previous values + `cause`). It is **not** emitted when (a) EVT-14 skips the event as stale (no projection change → no relay), or (b) the event changes neither `status` nor `plan` (e.g. `TenantSeatsChanged`, `TenantRealmReady`) — so a consumer of `TenantStateChanged` sees exactly one event per real state transition. **`changed_at` is monotonic (rev 2.62):** since status and plan are ordered on separate watermarks (`last_event_at`, `plan_last_event_at`), the triggering event's own `time` can be older than one already applied to the other field (Billing's `TenantPlanChanged` at T2 relayed before RP's `TrialReactivated` at T1). Every relay carries the full settled `status` and `plan`, so `changed_at` is the newest of the event's `time`, `last_event_at` and `plan_last_event_at` — a consumer applying last-writer-wins on `changed_at` never drops the later-applied relay. Published on `iam.membership.events` for the Workflow Service (§7.3.2), which already consumes that topic; O&M does not consume its own `TenantStateChanged` (produce/consume disjoint). The relay is O&M's authoritative *effective* tenant state, distinct from the raw RP/Billing lifecycle events it is derived from. |
| EVT-17 | **An event for a tenant with no row yet is retried, not dropped (rev 2.33).** `iam.tenant.events` and `billing.events` are unordered, so an event can arrive before the tenant is created (by the BFF's I-1 or the `TenantIdentityProvisioned` backstop). When `LockForProjection` finds no live row: if a soft-deleted row exists (offboarded) the event is recorded and dropped, as before; if there is **no row at all** the handler returns a retryable error — the tx rolls back, `processed_events` is not recorded, and SQS redelivers until the tenant exists or the message reaches the DLQ after `SQS_MAX_RECEIVE_COUNT`. `TenantOffboarded` (nothing to offboard) is always dropped. A DLQ'd event of this kind is replayed once the tenant exists (runbook `IAMOrgMembershipDLQBacklog`). **Superseded in production by EVT-18 (rev 2.41):** the event is parked instead of retried; this retry remains only as the fallback when no parked-event store is wired. |
| EVT-18 | **An event for a tenant with no row yet is parked and replayed (rev 2.41, CD-50).** When `LockForProjection` finds no row at all (not even soft-deleted), the consumer takes the tenant's provisioning lock, re-checks, and — still absent — stores the envelope in `pending_tenant_events` and records `processed_events`: the message is acknowledged, never retried into the DLQ. If the row appeared while it waited for the lock (I-1 committed), it applies the event at once; a `TrialReactivated` in that case is redelivered so its trial duration is recomputed. I-1 holds the same lock while creating the row and replays the tenant's parked events after commit, so no event can be parked after that replay. Replay is one transaction per event, in `occurred_at` order: claim (DELETE) the parked row, lock the tenant row, then the identical projection path — EVT-14 recency guard (an older parked event than one already applied is skipped, like a late delivery), EVT-16 relay, offboarding purge relay and GDPR wipe. A tenant soft-deleted since drops its parked events; a failure rolls the claim back and stops the replay so later events never overtake earlier ones. The `parked-events-replay` CronJob (`*/5`) backstops it. Events whose tenant never gets a row stay parked and surface on `iam_org_membership_parked_tenant_events_stale` (parked > 10 min) / `IAMParkedTenantEventsStale`. `TenantOffboarded` for an absent tenant is still dropped. |
| EVT-15 | **Future-time clamp — the recency guard fails loud, never poisons (§16 A40).** Because EVT-14 advances `last_event_at` to the producer's wall-clock `time`, one mis-stamped far-future event would otherwise freeze the whole projection (every later, correctly-stamped event would read as stale). So **before** the EVT-14 comparison, any event with `time > now() + MAX_LIFECYCLE_EVENT_SKEW_SECONDS` (config, default 300 s) is treated as **corrupt, not stale**: it is **not applied, does not advance `last_event_at`, and is not recorded in `processed_events`** — it is **rejected straight to the DLQ** (`ErrPoisonPill` → `sqspipeline/dlq.go` forwards the original message through platform-events' `DLQPublisher.SendToDLQ` and acks; if that send fails the message stays on the queue and the library forwards it at `SQS_MAX_RECEIVE_COUNT`, rev 2.15) and increments `iam_org_membership_consumed_event_rejected_total{reason="future_time_clamp"}` (pages). Immediate routing matters because the clamp is re-evaluated per delivery — a retried skewed event would otherwise be accepted once wall-clock caught up. A future `time` is never legitimate (producers stamp at emit), so this only ever catches a broken clock or replay tool. Rejecting loud to the DLQ — rather than applying, or silently skipping — bounds the blast radius of a bad producer clock to one paged, replayable message instead of a wedged tenant. Switching to a producer-supplied monotonic version would remove the wall-clock dependence entirely but needs a cross-service contract change; deferred (§16 A40). |
| EVT-17 | **Consumed payloads are validated against this service's own embedded schema before `Handle` (rev 2.12).** `sqspipeline/inbound_schema.go`'s `validateConsumed` checks every decoded inbound payload against the embedded consumed schema for `env.Type` (`ValidatingCodec.Validate`, same compiled `schemas/*.json` as produced events; no Glue call). OPEN schemas, so additive producer changes pass. A violation is permanent → `iam_org_membership_consumed_event_rejected_total{reason="schema_violation"}`++ (pages, `IAMConsumedEventSchemaViolation`; rev 2.15) and straight to the DLQ; never applied, never recorded in `processed_events`. An unmodelled type (`ErrNoSchema`) passes through to `ackUnknown`. |

*(EVT-12 — "AsyncAPI is canonical; JSON Schemas and Glue are derived" — is captured by **SCHEMA-1 / SCHEMA-2** in §7.3.1. EVT-13 — "no self-consumption" — is **EVT-3** above.)*

---

## 8. Key Request Flows

### 8.1 Tenant provisioning — trial signup

```mermaid
sequenceDiagram
    participant SignupBFF
    participant OrgMembership as Org & Membership
    participant Catalog as Catalog Service
    participant DB as org_membership DB
    participant SNS

    SignupBFF->>OrgMembership: POST /api/v1/internal/tenants {tenant_id, slug, name, plan: starter|pro|enterprise, owner_user_id}
    Note over OrgMembership: status is always set to 'trial' server-side here, regardless of plan — corrected per RP-6 investigation, I-1
    OrgMembership->>Catalog: PlanByCode(plan) — trial_duration_days   %% pre-tx: HTTP call must not run inside an open Postgres tx
    OrgMembership->>Catalog: Departments() — the 7-system-dept trial activation set   %% same reason, pre-tx
    OrgMembership->>DB: BEGIN RunInTx
    OrgMembership->>DB: INSERT tenants ON CONFLICT DO NOTHING
    OrgMembership->>DB: INSERT tenant_departments (7 system depts: ENGINEERING,DESIGN,PROCUREMENT,FINANCE,LEGAL,TENDER_BD,CONTRACTS)
    OrgMembership->>DB: INSERT dept_role_labels (3 default roles)
    OrgMembership->>DB: INSERT tenant_memberships (owner_user_id, status='active')
    OrgMembership->>DB: INSERT tenant_roles (owner_user_id, tenant_membership_id=<owner membership id>, role_id=<tenant_owner Catalog role UUID>, granted_by=owner_user_id)  %% I1-3, TM-8, TR-8
    OrgMembership->>DB: outbox.Enqueue(TenantCreated)
    OrgMembership->>DB: outbox.Enqueue(TrialStarted)
    OrgMembership->>DB: outbox.Enqueue(TenantRoleGranted)   %% owner grant, §16 A14 — granted_by = owner_user_id itself
    OrgMembership->>DB: COMMIT
    OrgMembership-->>SignupBFF: 201 Created {tenant_id}
    Note over OrgMembership,SNS: background outbox runner
    OrgMembership->>SNS: TenantCreated, TrialStarted → iam.tenant.events
    OrgMembership->>SNS: TenantRoleGranted → iam.membership.events
```

### 8.1b Direct-paid signup (new — F11 of the RP↔O&M alignment review, RP-6)

**Shows only O&M's own verified behavior.** Unlike §8.1's diagram, this one deliberately does **not** depict Realm Provisioner's internal sequencing (when it provisions a dedicated realm, whether that happens before or after the settle event below) — that ordering is not confirmed on O&M's side (see the open note at the end of this section). What *is* verified, in code, is that O&M has **no distinct direct-paid creation path**: every tenant is created identically via I-1, and "direct-paid" is purely a post-creation settle, structurally identical to §8.2's `TenantConverted` handler.

```mermaid
sequenceDiagram
    participant SignupBFF
    participant OrgMembership as Org & Membership
    participant Catalog as Catalog Service
    participant DB as org_membership DB
    participant RP as Realm Provisioner
    participant SNS

    Note over SignupBFF,OrgMembership: Identical to §8.1 — I-1 has no plan-conditional branch.
    SignupBFF->>OrgMembership: POST /api/v1/internal/tenants {tenant_id, slug, name, plan: starter|pro|enterprise, owner_user_id}
    OrgMembership->>Catalog: PlanByCode(plan) — trial_duration_days
    OrgMembership->>Catalog: Departments() — the 7-system-dept activation set
    OrgMembership->>DB: BEGIN RunInTx
    OrgMembership->>DB: INSERT tenants (status='trial', realm_id=SHARED_TRIAL_REALM (default trial) shared, trial_ends_at computed) ON CONFLICT DO NOTHING
    OrgMembership->>DB: INSERT tenant_departments / dept_role_labels / tenant_memberships / tenant_roles — same as §8.1
    OrgMembership->>DB: outbox.Enqueue(TenantCreated), outbox.Enqueue(TrialStarted), outbox.Enqueue(TenantRoleGranted)
    OrgMembership->>DB: COMMIT
    OrgMembership-->>SignupBFF: 201 Created {tenant_id}
    OrgMembership->>SNS: TenantCreated, TrialStarted → iam.tenant.events

    Note over RP: Not modeled here — RP's own provisioning/billing<br/>sequencing for a direct-paid tenant is not confirmed on O&M's<br/>side (open item, below). RP eventually provisions a dedicated<br/>realm via TenantRealmReady (§8.2), same mechanism as a real<br/>trial-to-paid conversion.

    Note over OrgMembership,SNS: some time later — RP/Billing determine this was never<br/>really a trial and settle it directly:
    SNS->>OrgMembership: DirectPaidSignup {plan} (consumed on tenant-orgm-q)
    OrgMembership->>DB: UPDATE tenants SET status='active', subscription_started_at=now(), plan=$plan, suspension_source=NULL
    Note over OrgMembership: Byte-for-byte the same UPDATE as TenantConverted's handler (§8.2) —<br/>no distinct "direct-paid" projection logic exists.
```

**Open item — not modeled above:** whether Realm Provisioner provisions the dedicated realm *before* `DirectPaidSignup` settles the row (matching HLD §8.10.6's framing, "O&M creates the tenants row after this service provisions") or *after* (matching the trial-conversion pattern, where `TenantRealmReady` can land independently of the plan settle) is unconfirmed on O&M's side — O&M has no code path that branches on this ordering, since `DirectPaidSignup`'s handler reads only `{plan}` from its own payload and never checks realm state. This is the same gap the I-1 correction (§8.1) flagged: O&M's LLD has no dedicated diagram for RP's own half of this flow, and this section doesn't invent one.

### 8.2 Trial → paid conversion

```mermaid
sequenceDiagram
    participant RealmProvisioner
    participant OrgMembership as Org & Membership
    participant DB
    participant SNS
    participant AuthZEnrichment as AuthZ Enrichment

    RealmProvisioner->>SNS: TenantConverted → iam.tenant.events
    SNS->>OrgMembership: TenantConverted (via tenant-orgm-q)
    OrgMembership->>DB: RunInTx: UPDATE tenants SET status='active', subscription_started_at=now(), plan='starter' WHERE id=$1 AND record_version=$2
    Note over OrgMembership,DB: feature_flags override delta stays untouched (§16 A18). No plan_quotas write here, quota limits belong to Usage and Metering (§16 A26)
    OrgMembership->>DB: COMMIT
    OrgMembership->>Valkey: DEL om:tenant:{id}, om:locale:{id}
    AuthZEnrichment->>AuthZEnrichment: TenantConverted (own subscription) → refresh plan_flags in ext_authz cache
```

### 8.3 AuthZ Enrichment membership lookup (hot path)

Under ADR-0008 (Option C) I-8 resolves a **four-table** join with **no delegation leg** and returns **no `active_delegations[]`** (§6.2). The hot path is otherwise unchanged — and one table lighter:

```mermaid
sequenceDiagram
    participant Envoy
    participant AuthZ as AuthZ Enrichment
    participant Valkey
    participant OrgMembership as Org & Membership
    participant DB

    Envoy->>AuthZ: CheckRequest(user_id, tenant_id, path)
    AuthZ->>Valkey: GET ae:ctx:{tenant}:{user}
    alt Cache hit
        Valkey-->>AuthZ: membership context
    else Cache miss
        AuthZ->>OrgMembership: GET /api/v1/internal/users/:id/memberships?tenant_id={tenant}
        OrgMembership->>Valkey: GET om:memberships:{tenant}:{user}
        alt Valkey hit
            Valkey-->>OrgMembership: serialized membership
        else Valkey miss
            OrgMembership->>DB: SELECT tm ⋈ t ⋈ tenant_roles[] ⋈ dept_memberships[] (four-table join, NO delegations)
            DB-->>OrgMembership: row
            OrgMembership->>Valkey: SET om:memberships:{tenant}:{user} TTL=300s±jitter
        end
        OrgMembership-->>AuthZ: {roles[], plan, feature_flags, departments[]}
        AuthZ->>Valkey: SET ae:ctx:{tenant}:{user} TTL=60s
    end
    AuthZ-->>Envoy: OKResponse {x-tenant-id, x-user-id, x-tenant-roles, x-plan, ...}
```

**No new hop, one fewer table (ADR-0008 §14).** The miss path adds no synchronous dependency — I-8 still reads only Core's own Postgres, now over four tables instead of five. `active_delegations[]` is gone from both the DB read and the response object, so AuthZ Enrichment stops caching it in `ae:ctx` and stops injecting it into `x-*` headers — no authorization policy ever evaluated on it (ADR-0008 §6.1), so this is a net simplification of the hottest path in the platform, not a regression.

### 8.4 User added to department

```mermaid
sequenceDiagram
    participant Admin
    participant OrgMembership as Org & Membership
    participant DB
    participant Valkey
    participant SNS

    Admin->>OrgMembership: PUT /api/v1/tenants/:id/departments/:dept_id/members/:user_id {role_level:approver}
    OrgMembership->>OrgMembership: Validate: user has active tenant_membership (DM-2) and dept active for tenant (D-5/TD-6)
    OrgMembership->>DB: RunInTx: SELECT current dept_membership (incl. soft-deleted) then UPSERT SET role_level=EXCLUDED.role_level, deleted_at=NULL
    alt new membership, or reactivated (prior row had deleted_at IS NOT NULL)
        OrgMembership->>DB: outbox.Enqueue(DepartmentMembershipGranted {level})
    else existing ACTIVE membership, role_level changed
        OrgMembership->>DB: outbox.Enqueue(DepartmentMembershipLevelChanged {previous_level, new_level})
    else existing ACTIVE membership, role_level unchanged
        OrgMembership->>OrgMembership: no-op — no event (TRG-3 suppresses the version/updated_at bump)
    end
    OrgMembership->>DB: COMMIT
    OrgMembership->>Valkey: DEL om:memberships:{tenant}:{user}
    OrgMembership->>Valkey: DEL om:dept_members:{tenant}:{dept}
    OrgMembership-->>Admin: 200 OK {dept_membership record}
    OrgMembership->>SNS: (enqueued event, if any) → iam.membership.events
```

**Event selection (upsert → correct event).** `PUT …/members/:user_id` is an upsert, so the emitted event depends on the prior state of the `(tenant_id, user_id, department_id)` row:

- **New membership** (no row) **or reactivation** (a soft-deleted row, `deleted_at IS NOT NULL`, is revived) → **`DepartmentMembershipGranted`** (`level` = the granted level). Reactivation is treated as a grant because, per DM-3, a soft-deleted membership confers nothing until re-granted.
- **Existing active membership whose `role_level` changes** → **`DepartmentMembershipLevelChanged`** (`previous_level`, `new_level`) — *not* `Granted`, matching the HLD §9.4 event catalog which models level changes distinctly.
- **Existing active membership, same `role_level`** → **no event** (idempotent no-op; the `touch_row` `WHEN (OLD.* IS DISTINCT FROM NEW.*)` guard means no `record_version`/`updated_at` bump — TRG-3).

### 8.5 SAML group assertion → JIT department + tenant-role assignment

Under ADR-0007 (§6.2) the three group-mapping tables moved to the **Group Mapping Service**. I-10 **stays in Core** — it still writes `dept_memberships`/`tenant_roles` (Core's own tables) and emits the same events — but its three local `SELECT`s are replaced by **one** call to the Group Mapping Service (`groupmappingclient`, `POST /internal/tenants/:id/group-resolution`), cached read-through as `om:grm`/`om:gdm`/`om:gtrm` at 600 s so the overwhelming majority of logins resolve from cache; a genuine miss adds one intra-mesh round trip (≤50 ms p99, ADR-0007 §6.2):

```mermaid
sequenceDiagram
    participant EventConsumer as Event Consumer
    participant OrgMembership as Org & Membership (I-10, unchanged owner)
    participant Valkey
    participant GroupMapping as Group Mapping Service
    participant DB
    participant SNS

    EventConsumer->>OrgMembership: POST /api/v1/internal/tenants/:id/dept-memberships {user_id, groups:["senior-engineers"]}
    OrgMembership->>Valkey: GET om:grm:{tenant}, om:gdm:{tenant}, om:gtrm:{tenant}
    alt all three cache hits (600s TTL, steady state)
        Valkey-->>OrgMembership: cached mapping sets
    else any miss
        OrgMembership->>GroupMapping: POST /internal/tenants/:id/group-resolution {groups[]}  %% groupmappingclient, one intra-mesh call
        GroupMapping-->>OrgMembership: {dept_mappings[], dept_role_mappings[], tenant_role_mappings[]}
        OrgMembership->>Valkey: SET om:grm/om:gdm/om:gtrm TTL=600s
    end
    OrgMembership->>DB: RunInTx: for each resolved (dept, role) → UPSERT dept_memberships, then enqueue per-membership event by prior state (identical rule to §8.4)
    Note over OrgMembership,DB: per membership: Granted (new / reactivated) · LevelChanged (active level change) · none (unchanged, TRG-3)
    OrgMembership->>DB: for each resolved tenant role_id → INSERT tenant_roles (role_id, granted_by=iam-system) ON CONFLICT DO NOTHING %% GTRM-4, additive only, never revokes
    Note over OrgMembership,DB: per tenant-role match: TenantRoleGranted (newly inserted) · none (already held, conflict-skipped)
    OrgMembership->>DB: COMMIT
    OrgMembership->>Valkey: DEL om:memberships:{tenant}:{user}
    OrgMembership->>Valkey: DEL om:dept_members:{tenant}:{dept} (each affected dept)
    OrgMembership-->>EventConsumer: 200 OK {assigned_depts[], granted_tenant_roles[]}
    OrgMembership->>SNS: enqueued events (Granted / LevelChanged / TenantRoleGranted) → iam.membership.events
```

**What changed and what didn't (ADR-0007 §6.2).** Only the *data source* for the resolution moved: the three `SELECT group_*_mappings` reads became one `group-resolution` call, cached as `om:grm`/`om:gdm`/`om:gtrm` (the third key, `om:gtrm`, is the symmetry key added so all three mapping classes are cached, §6.1/ADR-0007 §6.3). Everything downstream is **unchanged and stays in Core**: the `dept_memberships` upsert, the `tenant_roles` insert, the transaction boundary, the per-membership event selection, and the cache invalidation. I-10 fires only on a SAML/OIDC login carrying a group assertion — a login-time, latency-tolerant path (600–800 ms login SLO, two orders of magnitude looser than I-8), so the cache-miss round trip is negligible and a Group Mapping outage delays a single login's JIT provisioning, never steady-state authorization (ADR-0007 §6.2).

JIT applies the **identical event-selection rule as §8.4** for department roles, per resolved `(dept, role)`: `DepartmentMembershipGranted` for a new or reactivated membership, `DepartmentMembershipLevelChanged` (`previous_level`/`new_level`) when an already-active membership's `role_level` changes, and **no event** when it is unchanged (TRG-3). So a re-login whose group mappings are unchanged emits nothing, and a mapping that promotes a user emits a level-change, not a spurious re-grant. Cache invalidation mirrors §8.4: the user's membership projection **and** each affected department's member-list projection (`om:dept_members:{tenant}:{dept}`) are evicted post-commit (CACHE-3/CACHE-7).

**Tenant-role resolution (§16 A25)** runs in the same request and transaction, against the resolved `group_tenant_role_mappings` set (now the `tenant_role_mappings[]` slice of the `group-resolution` response), but follows a **different, additive-only rule** (GTRM-4) rather than §8.4's upsert-with-level-change model: each matched `role_code` not already actively held is `INSERT`ed into `tenant_roles` (`ON CONFLICT DO NOTHING` against `uq_tenant_roles_active`, `granted_by` = the reserved system principal `iam-system`), emitting `TenantRoleGranted` per new grant (TR-4); an already-held role is silently skipped, no event. **This path never revokes a `tenant_roles` row** — even if a user's current groups no longer include one that previously granted a role, that role is untouched by JIT (GTRM-4 mirrors GDRM-4/GDM-3's "future JIT only" rule, and the broader DM-1 passive-trigger philosophy running through this LLD). Revoking a tenant-level role a user no longer needs remains **exclusively** an explicit admin action via **P-28**.

### 8.8 User removal — delegate-impact resolution (resolves §16 C2; updated for ADR-0008)

**Problem.** A user can be removed from a tenant while they are the active `delegate_id` on one or more delegations, even if the Workflow Service has live tickets routed to them under those delegations. Active work can be stranded.

**Solution — and what ADR-0008 changed.** Before the user-removal cascade runs, Org & Membership synchronously asks the Workflow Service whether the user being removed is currently the delegate on any active workflow; if so, removal is refused (`409`) and an administrator must resolve the impact — reassign the delegate or stop the affected workflows — through a dedicated endpoint (P-26) before removal can proceed. **This synchronous delegate-impact gate stays in Core** (ADR-0008 §6.4): Workflow answers from its own assignment state and needs no `delegations` data, so the gate is unaffected by Core dropping the table. Two things change under Option C:

- **(a) Core no longer ends delegation rows in its own transaction.** Core has no `delegations` table any more. Once the removal commits, Core emits **`MembershipRevoked`** (per-user) and, on tenant offboarding, **`TenantMembershipsPurged`** (§7.3); the **Delegation Service** consumes these on `delegation-cascade-q` and ends the affected rows **asynchronously**, doing the DEL-6 availability pointer-clear per affected delegator and emitting `DelegationEnded{delegate_removed}` for delegate-side rows on its own topic (DEL-7; delegator-side silent). Safe to be async for the same reason as before: the stranding hazard is resolved **synchronously in Core** before removal, and the lingering `active` row is inert once the user has no membership (ADR-0008 §6.5).
- **(b) The §8.8.4 department-scope pre-filter is now a synchronous Core→Delegation call.** It used to read `delegations` locally to obtain the triggering `delegation_id`; that local read is gone, so it becomes `GET /internal/delegations/dept-delegate?tenant_id=&user_id=&dept_id=` via the `delegationcheck` client (ADR-0008 §6.4). On a Delegation Service outage the gate **degrades to tenant-wide impact** — still correct, just less precise (no `delegation_id` to scope by).

#### 8.8.1 `port.WorkflowClient` — port (unchanged by ADR-0008)

The first O&M→Workflow-Service port, introduced for §8.8 and **kept as-is** under ADR-0008 (Workflow needs no delegation data). It follows the identical shape as the other still-retained outbound clients (`port.RealmProvisionerClient`, `port.CatalogAdminClient`):

```go
// internal/core/port/workflow_client.go
package port

import (
    "context"

    "github.com/google/uuid"
)

// WorkflowClient is the outbound port for delegate-impact queries and
// resolution actions against the Workflow Service's internal API.
// Implemented by adapter/outbound/workflow/http_client.go.
type WorkflowClient interface {
    // GetDelegateImpact reports how many active workflows currently route to
    // delegateUserID as a delegate within tenantID, and their IDs. If
    // delegationID is non-nil, the count is scoped to assignments created by
    // that specific delegation only (§8.8.4 department-level trigger, §16 A12);
    // nil reports tenant-wide impact across all of the delegate's active
    // delegations (§8.8 full-removal). Under ADR-0008 the delegationID for the
    // scoped case comes from the Delegation Service's dept-delegate lookup
    // (§8.8.4), not from a local SELECT.
    GetDelegateImpact(ctx context.Context, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (DelegateImpact, error)

    // ReassignDelegate moves active-workflow assignments currently routed to
    // oldDelegateID (within tenantID) onto newDelegateID. Scoped to delegationID
    // when non-nil; tenant-wide when nil.
    ReassignDelegate(ctx context.Context, tenantID, oldDelegateID, newDelegateID uuid.UUID, delegationID *uuid.UUID) (ReassignResult, error)

    // CancelByDelegate cancels active workflows currently routed to
    // delegateUserID (within tenantID). Scoped to delegationID when non-nil;
    // tenant-wide when nil.
    CancelByDelegate(ctx context.Context, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (CancelResult, error)
}

type DelegateImpact struct {
    ActiveWorkflows int      `json:"active_workflows"`
    WorkflowIDs     []string `json:"workflow_ids"`
}

type ReassignResult struct {
    Reassigned int `json:"reassigned"`
}

type CancelResult struct {
    Cancelled int `json:"cancelled"`
}
```

**HTTP adapter** (`adapter/outbound/workflow/http_client.go`), same construction pattern as the other five outbound clients (`realmprovisioner`, `catalogadmin`, `groupmappingclient`, `delegationcheck`, `tokenservice`) — `httpx.NewClient(timeout)` for W3C trace propagation (**not** a local `propagateTraceparent` helper, **not** `gincommon.PropagateHeaders` either, corrected rev 2.5 — see §3.1), configurable timeout (`WORKFLOW_TIMEOUT_MS`, §12):

```go
package workflow

type httpClient struct {
    baseURL string
    http    *http.Client
}

func (c *httpClient) GetDelegateImpact(ctx context.Context, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (port.DelegateImpact, error) {
    // GET {baseURL}/api/v1/internal/workflows/delegate-impact?tenant_id={}&delegate_user_id={}[&delegation_id={}]
    ...
}
func (c *httpClient) ReassignDelegate(ctx context.Context, tenantID, oldDelegateID, newDelegateID uuid.UUID, delegationID *uuid.UUID) (port.ReassignResult, error) {
    // POST {baseURL}/api/v1/internal/workflows/reassign-delegate
    // body: {"tenant_id": tenantID, "old_delegate_id": oldDelegateID, "new_delegate_id": newDelegateID, "delegation_id": delegationID?}
    ...
}
func (c *httpClient) CancelByDelegate(ctx context.Context, tenantID, delegateUserID uuid.UUID, delegationID *uuid.UUID) (port.CancelResult, error) {
    // POST {baseURL}/api/v1/internal/workflows/cancel-by-delegate
    // body: {"tenant_id": tenantID, "delegate_user_id": delegateUserID, "delegation_id": delegationID?}
    ...
}
```

**New sibling port — `port.DelegationCheckClient` (`delegationcheck`, ADR-0008 §6.4).** Because §8.8.4 can no longer read `delegations` locally, Core gains a small read-only outbound port to the Delegation Service for the department-scope lookup, same construction pattern (`adapter/outbound/delegationcheck/http_client.go`, `DELEGATION_SERVICE_TIMEOUT_MS`):

```go
// internal/core/port/delegation_client.go
package port

// DelegationCheckClient is the outbound port to the Delegation Service, used ONLY on the
// admin removal path (§8.8.4) to resolve the department-scoped delegation id that the
// WorkflowClient calls need for WFI-11 precision. It never sits on a hot path.
type DelegationCheckClient interface {
    // DeptDelegate returns the id of an active scope='department' delegation naming
    // userID as delegate for (tenantID, deptID), or nil if none. Replaces the local
    // pre-filter SELECT Core lost when it dropped the delegations table (ADR-0008 §6.4).
    // GET /internal/delegations/dept-delegate?tenant_id=&user_id=&dept_id=
    DeptDelegate(ctx context.Context, tenantID, userID, deptID uuid.UUID) (*uuid.UUID, error)
}
```

**Contract confirmed with the Workflow Service (`workflow-service-integration-sync.md`, §16 A12 + §8.8.1 flag).** Two decisions: **(1) request shape** — `delegate-impact` uses **query params**, not a JSON body on `GET`; response shape unchanged (`{active_workflows, workflow_ids}`). **(2) department scoping (A12/WFI-11)** — all three methods take an optional **`delegation_id`**: when supplied, the Workflow Service scopes to assignments tagged `reason = "delegation:<id>"`; when omitted, behavior is tenant-wide. Chosen over `department_id` because `delegation_id` disambiguates exactly for every scope type. Under ADR-0008 that id is now sourced from `DelegationCheckClient.DeptDelegate` (§8.8.4), not a local SELECT — the value passed to Workflow is identical.

#### 8.8.2 `DELETE` pre-check — blocked path

**Owner gate first (rev 2.58).** Before the delegate-impact call, P-8 refuses with `403 insufficient_role` when the target holds `tenant_owner` or `tenant_admin` and the caller is not `tenant_owner` (AUTH-2 exception, HLD §6.4); it re-checks under the TM-13 lock against the role rows it is about to revoke.

```mermaid
sequenceDiagram
    participant Admin
    participant OrgMembership as Org & Membership
    participant Workflow as Workflow Service
    participant DB

    Admin->>OrgMembership: DELETE /api/v1/tenants/:id/members/:user_id (P-8) or DELETE /api/v1/internal/tenants/:id/members/:user_id (I-5)
    OrgMembership->>Workflow: GET /api/v1/internal/workflows/delegate-impact?tenant_id=&delegate_user_id={user_id} (full removal: no delegation_id)
    alt Workflow Service 5xx / timeout
        Workflow-->>OrgMembership: 5xx / timeout
        OrgMembership-->>Admin: 503 workflow_service_unavailable (no DB write, retryable)
    end
    Workflow-->>OrgMembership: 200 {active_workflows, workflow_ids}
    alt active_workflows == 0
        OrgMembership->>DB: RunInTx — existing §15.2.2 cascade + outbox.Enqueue(MembershipRevoked)
        OrgMembership-->>Admin: 200/204 removed
    else active_workflows > 0
        OrgMembership->>OrgMembership: log delegate_removal_blocked {tenant_id, user_id, workflow_count} then iam_org_membership_delegate_removal_blocked_total++
        OrgMembership-->>Admin: 409 workflow_resolution_required {active_workflows, delegate_user_id, workflow_ids, allowed_actions:[replace_delegate, stop_workflows]}
        Note over OrgMembership,DB: No membership change. No delegation change (Core has none). No event emitted (WFI-3).
    end
```

The pre-check applies to the tenant-facing removal (P-8, `tenant_admin`/`owner`-initiated), which runs `MembershipService.RemoveUser` (WFI-1). The internal Keycloak-driven removal (I-5, Event Consumer-initiated) is not gated (DEC-1): the identity is already deleted upstream, so I-5 runs `ProvisioningService.DeleteMember`, completes the cascade and emits the same `MembershipRevoked` without a Workflow call (TM-12). On the `active_workflows == 0` path the cascade now additionally enqueues **`MembershipRevoked`** in its `RunInTx` (ADR-0008 §6.4) — the signal the Delegation Service consumes to end the user's delegation rows asynchronously. There is no in-transaction `delegations` write in Core any more.

**What moved to async (ADR-0008 §6.4).** In the pre-extraction design this same `RunInTx` also ended the delegate-side `delegations` rows and enqueued `DelegationEnded{delegate_removed}` per row (DEL-7). Core no longer owns `delegations`, so the transaction now enqueues a single **`MembershipRevoked`** instead; the Delegation Service consumes it and performs the row-end + `DelegationEnded{delegate_removed}` emission on its own topic. The *synchronous stranding guarantee is unchanged* — the impact gate still runs before this transaction — only the mechanical row-ending is deferred, and it is safe to defer because the lingering row is inert once the membership is gone (ADR-0008 §6.5).

#### 8.8.3 Resolution endpoint — `POST /api/v1/tenants/:id/users/:user_id/removal-resolution` (P-26)

**Auth:** `tenant_admin` or `tenant_owner` (AUTH-2 already covers "tenant admin actions"; no new AUTH invariant needed). **Rev 2.58:** when the target holds `tenant_owner` or `tenant_admin`, `tenant_owner` only — `403 insufficient_role` before any Workflow call (AUTH-2 exception, HLD §6.4).

**Request:**
```jsonc
// action = replace_delegate
{ "action": "replace_delegate", "replacement_user_id": "<uuid>" }
// action = stop_workflows
{ "action": "stop_workflows" }
```

**`RemovalResolution` (P-26) is unblock-only — it never removes the user itself.** Per `MembershipService.RemovalResolution`'s own doc comment (`internal/core/service/membership_service.go:572-578`): *"This method does NOT itself remove the user (that's P-8); it clears the workflow-side dependency and returns success so the caller can re-issue DELETE."* It calls **exactly one** Workflow Service endpoint — `ReassignDelegate` for `replace_delegate`, or `CancelByDelegate` for `stop_workflows` — and returns `204` on success. There is no re-check of `GetDelegateImpact` inside this call, no membership cascade, no `MembershipRevoked` emission, and no cache invalidation here. The admin must **separately resubmit the original `DELETE /tenants/:id/users/:user_id` (P-8)** request, which now passes the delegate-impact pre-check (§8.8.1) because Workflow reports zero active workflows, and *that* call is what actually runs the cascade described in §8.8/§8.8.2.

```mermaid
sequenceDiagram
    participant Admin
    participant OrgMembership as Org & Membership
    participant Workflow as Workflow Service

    Admin->>OrgMembership: POST /api/v1/tenants/:id/users/:user_id/removal-resolution {action, replacement_user_id?}
    alt action == replace_delegate
        OrgMembership->>OrgMembership: validate replacement_user_id is an ACTIVE member of the SAME tenant (WFI-5)
        alt replacement invalid or not same-tenant
            OrgMembership-->>Admin: 422 invalid_replacement
        end
        OrgMembership->>Workflow: ReassignDelegate(tenant_id, old_delegate_id: user_id, new_delegate_id: replacement_user_id)
        alt Workflow Service 5xx / timeout
            OrgMembership-->>Admin: 503 workflow_service_unavailable (no DB write, retryable)
        end
        Workflow-->>OrgMembership: ok
    else action == stop_workflows
        OrgMembership->>Workflow: CancelByDelegate(tenant_id, delegate_user_id: user_id)
        alt Workflow Service 5xx / timeout
            OrgMembership-->>Admin: 503 workflow_service_unavailable (no DB write, retryable)
        end
        Workflow-->>OrgMembership: ok
    end
    OrgMembership-->>Admin: 204 No Content — unblocked; admin must resubmit DELETE (P-8) to actually remove the user
```

**Validation (`replace_delegate`):** the replacement user must (a) hold an **active** `tenant_membership` and (b) belong to the **same tenant** as the user being removed — both checked against `tenant_memberships` before calling Workflow Service. A replacement that fails either check returns `422 invalid_replacement` **without** calling Workflow Service.

**Idempotency / retry:** if an admin double-submits `removal-resolution`, `ReassignDelegate`/`CancelByDelegate` re-delivery is Workflow Service's responsibility to absorb — there is no O&M-side state to make idempotent here, since this call writes nothing to Core's own database. The subsequent P-8 retry is naturally idempotent at the membership layer: a second `DELETE` against an already-`left` membership is a `404` (nothing to remove), matching IDEMP-1.

**§8.8 invariants:**

| # | Invariant |
|---|-----------|
| WFI-1 | The delegate-impact pre-check applies to the tenant-admin removal P-8 (`MembershipService.RemoveUser`) and cannot be bypassed on that path. The Keycloak-driven I-5 is deliberately not gated (DEC-1, TM-12): it runs `ProvisioningService.DeleteMember`, which makes no Workflow call. |
| WFI-2 | `active_workflows == 0` is a **minimal change** to existing behavior: the pre-check adds one synchronous read (to Workflow Service) ahead of the §15.2.2 cascade; the only cascade change is enqueuing `MembershipRevoked` in-transaction (ADR-0008 §6.4) so the Delegation Service can end rows asynchronously — Core no longer ends `delegations` rows itself. |
| WFI-3 | On `active_workflows > 0`, the `DELETE` call is a **pure read plus refusal**: no membership row changes, no `MembershipRevoked` (or any) event is emitted, and no `RunInTx` is opened. (Core has no `delegations` rows to change either.) |
| WFI-4 | The resolution endpoint (P-26) requires `tenant_admin` or `tenant_owner` (AUTH-2) — the same authority level required to remove the user in the first place; it cannot be invoked by the affected delegate or delegator themselves as a self-service action. Rev 2.58: for a target holding `tenant_owner`/`tenant_admin`, only `tenant_owner` (AUTH-2 exception). |
| WFI-5 | A `replace_delegate` resolution is validated **before** calling Workflow Service: the replacement must hold an active `tenant_membership` in the same tenant (mirrors DEL-1). An invalid replacement never reaches Workflow Service. |
| WFI-6 | **Not implemented — documented here as a known gap, not current behavior.** The original design called for O&M to re-check `GetDelegateImpact` synchronously immediately before applying the final removal, so a workflow that attached to this delegate concurrently with the resolution step would re-block with `409` rather than let a now-stale impact assessment through. **`MembershipService.RemovalResolution` performs no such re-check** (`internal/core/service/membership_service.go:572-607`) — it calls `ReassignDelegate`/`CancelByDelegate` and returns `204` unconditionally on success, §8.8.3. The actual re-validation the admin gets is coarser: the subsequent, separately-submitted P-8 `DELETE` re-runs the **original** `GetDelegateImpact` pre-check (§8.8.2) from scratch, so a race is still caught — just one HTTP round-trip later than this invariant originally intended, and only if the admin does resubmit. |
| WFI-7 | **WorkflowClient and DelegationCheckClient calls never happen inside an open `RunInTx`.** `GetDelegateImpact`, `ReassignDelegate`, `CancelByDelegate`, and the §8.8.4 `DeptDelegate` lookup are all synchronous HTTP calls made **before** any transaction is opened — identical ordering discipline to the User Profile calls in the delegation write path (CONS-2, FAIL-1). A Workflow **or Delegation** Service outage therefore aborts cleanly with zero committed rows, never a half-applied removal. |
| WFI-8 | A Workflow Service call failure (`5xx`/timeout) at **any** step — pre-check, reassign, cancel, or re-validation — returns `503 workflow_service_unavailable` with no DB write, retryable. It is never mapped to a `409` or `422`. (Same 503-vs-422/409 discipline as `user_profile_unavailable`, §5.5.) A **Delegation Service** outage on the §8.8.4 dept-scope lookup does **not** `503` — it degrades to tenant-wide impact (WFI-11), because that call is a precision optimization, not a correctness gate. |

#### 8.8.4 Extending the check to department-level demotion and removal

**Same problem, narrower trigger.** A `scope='department'` delegation routes tickets for one department to the delegate; if that delegate is **demoted below the eligibility level the routed tickets need**, or **removed from that department entirely**, the same stranding problem can occur at department scope — without the user ever leaving the tenant. This mirrors the HLD §8.9 task-assignment demotion-vs-deletion pattern, applied to delegations.

**Trigger scope, deliberately narrow:**

| Endpoint | Triggers the check? | Why |
|---|---|---|
| `PUT /api/v1/tenants/:id/departments/:dept_id/members/:user_id` (P-10), **level decreasing** | **Yes** | A demotion can drop the delegate below the eligibility level routed department-scoped tickets require. |
| P-10, **level increasing or unchanged** | **No** | A promotion only expands what the user can do — never blocks (matches the tenant-removal flow's promotion exemption, §15.2.2). |
| `DELETE /api/v1/tenants/:id/departments/:dept_id/members/:user_id` (P-11) | **Yes** | Full removal from the department — a superset of what any demotion could revoke. |
| `PATCH /api/v1/tenants/:id/members/:user_id` (P-7, suspend/reactivate) | **Advisory only** | §8.8.5 — advisory, non-blocking (§16 C3). |
| `PUT /api/v1/tenants/:id/members/:user_id/roles` (P-28, tenant-role grant/revoke, §16 A14) | **No** | A tenant-level role grant/revoke alone never gates delegate eligibility — DEL-1 keys on active *membership*, not on which tenant-level role(s) a user holds. |

**Department-scope pre-filter — now a synchronous Core→Delegation call (ADR-0008 §6.4).** Before considering a Workflow Service call at all, Core checks whether this department change can possibly matter. In the pre-extraction design this was a **local `SELECT`** against `delegations`:

```sql
-- PRE-EXTRACTION (Core owned delegations) — no longer valid; Core has no such table:
SELECT id FROM delegations
WHERE tenant_id = $1 AND delegate_id = $2 AND status = 'active' AND deleted_at IS NULL
  AND scope = 'department' AND scope_id = $dept_id;
```

Under Option C Core no longer owns `delegations`, so this becomes a synchronous call via the `delegationcheck` client:

```
delegationID, err := delegationClient.DeptDelegate(ctx, tenantID, userID, deptID)
// GET /internal/delegations/dept-delegate?tenant_id=&user_id=&dept_id=  → *uuid.UUID | nil
```

If it returns **nil**, the user holds no department-scoped delegation for *this* department — P-10/P-11 proceed exactly as today, with **zero** added Workflow Service calls (WFI-9). A `scope='all'` delegation is deliberately excluded (the Delegation Service's `dept-delegate` lookup only matches `scope='department'` rows for the given `dept_id`): losing standing in one department doesn't affect a delegate's tenant-wide eligibility for `scope='all'` work elsewhere (WFI-10). **When it returns a `delegation_id`,** Core passes it as the optional `delegation_id` to `WorkflowClient.GetDelegateImpact(tenant_id, delegate_user_id, &delegationID)` — so the impact check, and any resulting `replace_delegate`/`stop_workflows` (P-26), are **scoped to exactly the workflows routed via that department-scoped delegation**. It blocks with the same `409 workflow_resolution_required` / routes to the same P-26 if `active_workflows > 0`.

**Delegation Service outage → degrade to tenant-wide (WFI-11).** If `DeptDelegate` `5xx`es or times out, Core **does not** fail the P-10/P-11 write with a `503`. Instead it degrades to the conservative path: proceed **without** a `delegation_id`, i.e. treat the impact check as **tenant-wide** (ADR-0008 §6.4/§9). This can only **over-block or over-act** (evaluate more workflows than strictly necessary) — never under-block — so it is safe, just less precise. This is the deliberate asymmetry with the Workflow gate (WFI-8, hard `503`): the dept-scope lookup is a precision optimization, not the stranding-correctness gate.

**§8.8.4 invariants:**

| # | Invariant |
|---|-----------|
| WFI-9 | The department-scope pre-filter runs **before** any Workflow Service call for P-10/P-11 — now as a synchronous `DelegationCheckClient.DeptDelegate` call (ADR-0008 §6.4) rather than a local SELECT. No active `scope='department'` delegation naming the user as delegate for this dept (nil result) → zero added Workflow Service calls, zero behavior change from today. |
| WFI-10 | A `scope='all'` delegation is **never** the trigger for an §8.8.4 department-level check — only `scope='department'` delegations scoped to the **exact** department being changed (the `dept-delegate` lookup matches only those). `scope='all'` impact is evaluated solely by §8.8 at full tenant removal. |
| WFI-11 | **The department-level check is scoped precisely to the triggering delegation (§16 A12).** §8.8.4 passes the `delegation_id` returned by `DeptDelegate` as the optional `delegation_id` on `GetDelegateImpact`/`ReassignDelegate`/`CancelByDelegate` (§8.8.1), confining impact/resolution to that delegation's own workflow assignments. **On a Delegation Service outage the lookup degrades to tenant-wide** (no `delegation_id` passed) — over-block/over-act, never under-block, and never a `503` (ADR-0008 §6.4). The §8.8 full-removal path passes no `delegation_id` and remains correctly tenant-wide. |
| WFI-12 | **Promotion never triggers §8.8.4** — a P-10 call that raises or holds the level unchanged is never gated, matching the tenant-removal flow's identical promotion exemption (§15.2.2). Only a level **decrease** or a P-11 removal can trigger. |
| WFI-13 | **Suspension (P-7) is advisory, never blocked (§16 C3, §8.8.5).** A P-7 suspend runs `GetDelegateImpact` **best-effort** and **always succeeds** — never refused with `409` and requiring no resolution. If the user is a delegate on active workflows, the `200` carries a **non-fatal** `delegate_impact` advisory. Unlike removal's hard Workflow dependency (WFI-8), this call is **fail-open**: a Workflow `5xx`/timeout omits the warning and the suspend still commits. The delegation itself is retained/frozen and resumes on reactivation — which is why no upfront resolution is appropriate. Reactivation runs no check. |

#### 8.8.5 Suspension delegate-impact — advisory, non-blocking (§16 C3)

**Decision (C3).** `PATCH /api/v1/tenants/:id/members/:user_id` (P-7) **suspension** does **not** gate on the delegate-impact check the way full removal (§8.8) does. Two properties drive this: it is **reversible** — the user's roles and delegations are *retained* (frozen, restored on reactivation), unlike removal's cascade which *ends* delegate-side delegations — and it is frequently an **urgent security action** (compromised account, contractor freeze) that must never be blockable behind "resolve workflows first." Blocking it would be both semantically wrong (a paused delegation should resume, not be force-reassigned) and operationally hazardous.

**Ownership note under ADR-0008.** The retain/freeze semantics of the delegation row itself now live in the **Delegation Service** (Core has no `delegations` table). A suspension emits **no `MembershipRevoked`** — the membership isn't removed, only frozen — so the Delegation Service ends nothing; the delegation stays `active` on its side, inert for routing exactly as any non-active membership's is (TM-9). Core's role at suspend time is only the advisory Workflow check plus the session-revocation call below.

**Owner gate (rev 2.58).** Suspending or reactivating a member who holds `tenant_owner` or `tenant_admin` requires a `tenant_owner` caller — `403 insufficient_role` otherwise (AUTH-2 exception, HLD §6.4). For a non-owner caller the target's roles are re-read under the TM-13 tenant lock, which P-28 also takes when it changes an admin role.

**Behaviour.** The suspend proceeds unconditionally. Around it, O&M calls `WorkflowClient.GetDelegateImpact` (§8.8.1) **best-effort**; if the user is a delegate on active workflows, the `200` response carries a non-fatal advisory:

```jsonc
// 200 OK — suspension applied; advisory only, no action required
{
  "user_id": "...", "status": "suspended",
  "delegate_impact": { "active_workflows": 3, "workflow_ids": ["..."], "advisory": true }
}
```

Key differences from §8.8 removal (all deliberate, WFI-13): (1) **never a `409`** — no resolution required or offered; (2) **fail-open** — a Workflow `5xx`/timeout omits the warning (`delegate_impact` absent or `{"checked": false}`) and the suspend **still commits**; (3) the advisory call uses the same short `WORKFLOW_TIMEOUT_MS` but is off the critical path — its failure is logged, not surfaced. Workflow's existing passive re-check reroutes/holds affected tasks for the suspension's duration; the advisory just makes that impact **visible** to the admin at suspend time so they can proactively cancel (P-20-equivalent on the Delegation Service) or reassign if they don't expect a quick reactivation.

**Observability.** A suspension that triggers the advisory increments `iam_org_membership_delegate_suspend_impact_total` (§11.2) and emits a `delegate_suspend_impact` structured log (§11.4) — distinct from `iam_org_membership_delegate_removal_blocked_total`, since nothing was blocked.

**Active-session revocation (AUTH-8, §16 A46).** Because suspension is "withhold all access now" and is frequently a security freeze, O&M does not rely solely on the authz cutoff taking effect at cache/token expiry: **after the `status='suspended'` write commits** and `om:memberships:{tenant}:{user}` is evicted, O&M makes a **best-effort** `RealmProvisionerClient.RevokeUserSessions(tenant_id, user_id)` call (§18.3) to log the user out of the tenant realm and invalidate existing access/refresh tokens. This call is **fail-open and off the critical path**: an RP `5xx`/timeout does **not** reverse or delay the suspend — it increments `iam_auth_session_revoke_failed_total{trigger="suspend"}` and the guaranteed cutoff falls back to the TTL backstop (≤ access-token lifetime + 300 s cache TTL, AUTH-8). The same best-effort revocation fires on **P-8 removal** (`trigger="removal"`) and on a **P-28 de-privilege** (`trigger="deprivilege"`) — the I-5 Keycloak hard-delete path already kills sessions at the identity layer, so it needs no separate call. **Reactivation** (P-7 back to `active`) makes no revocation call — the user re-authenticates and gets a fresh token reflecting their restored access.

### 8.10 User invitation (local account) — two-step invite→accept (§16 A11)

**Problem.** The HLD's local-account invitation flow (§8.2.2) is two-step: an admin invites (a **pending** invitation, holding a seat), and the user becomes a member only after completing Keycloak onboarding. This LLD previously collapsed that into a single direct `tenant_memberships` insert at P-6, so the "active **+ pending**" seat-cap formula (HLD §8.2.2) had no "pending" term to count (A10/rev 0.86 hardcoded it `0`), and a seat wasn't reserved until the user existed.

**Solution.** P-6 stages a `pending_invitations` row and has the Realm Provisioner create + email the invited Keycloak user; the seat is reserved from that moment (SEAT-1 counts pending, PI-3). When the user finishes Keycloak's verify→password→MFA flow, the resulting `REGISTER` webhook reaches O&M through the Event Consumer's existing I-3 call, which flips the invitation to `accepted` and materialises the real membership + queued roles/departments (PI-4). No new bus event is introduced — invitation lifecycle is audit-logged, and acceptance rides the existing `TenantRoleGranted`/`DepartmentMembershipGranted` events (PI-7, EVT-11).

```mermaid
sequenceDiagram
    participant Admin
    participant OrgMembership as Org & Membership
    participant DB as org_membership DB
    participant RealmProv as Realm Provisioner
    participant Keycloak
    participant EventConsumer as Event Consumer
    participant SNS

    Admin->>OrgMembership: POST /api/v1/tenants/:id/members {email, full_name, initial_tenant_roles, initial_dept_mappings} (P-6)
    OrgMembership->>DB: pre-flight — reject if active member (409 member_already_exists) or pending invite exists (409 invitation_already_exists)
    OrgMembership->>RealmProv: POST /api/v1/internal/tenants/:id/users {email, full_name, required_actions, tenant_slug}, Idempotency-Key header %% F8: versioned + tenant-nested, RP LLD v0.22. F5: required_actions computed by O&M from initial_tenant_roles/initial_dept_mappings, applied verbatim by RP (RP-5). Idempotency-Key is a hash of (tenant_id, email) - RP-5 requires this header (400 missing_idempotency_key otherwise) - a prior version of this call omitted it, which failed every real invite once RealmProv was actually reachable, masked in dev by a baseURL-empty fallback
    RealmProv->>Keycloak: create user (email_verified=false, required_actions as sent — [VERIFY_EMAIL, UPDATE_PASSWORD, +CONFIGURE_TOTP] when the invite grants tenant_admin/owner or an Approver level)
    Keycloak-->>RealmProv: keycloak_user_id
    RealmProv-->>OrgMembership: keycloak_user_id
    OrgMembership->>DB: RunInTx — SELECT licensed_seats FOR UPDATE, count active + pending
    Note over OrgMembership,DB: if active + pending >= licensed_seats, COMMIT a revoked row (keycloak_user_id, kc_cleanup_pending=true) rather than rollback, 409 seat_limit_reached (SEAT-1). Reconciler durably deletes the KC user (PI-9)
    OrgMembership->>RealmProv: best-effort DeleteUser(keycloak_user_id) — immediate latency optimization only; the committed kc_cleanup_pending marker (not this call) is what guarantees eventual convergence if it fails
    OrgMembership->>DB: INSERT pending_invitations (status=pending, expires_at=now()+7d, keycloak_user_id) and write InvitationCreated audit entry
    OrgMembership->>DB: COMMIT
    OrgMembership-->>Admin: 202 Accepted {invitation_id, status: pending, expires_at}
    Keycloak->>Keycloak: user clicks link — verify email, set password, enroll MFA
    Keycloak->>EventConsumer: REGISTER + VERIFY_EMAIL + UPDATE_PASSWORD webhook
    EventConsumer->>OrgMembership: POST /api/v1/internal/tenants/:id/members {user_id, email} (I-3)
    OrgMembership->>DB: RunInTx — match pending invitation FOR UPDATE (idx_pi_keycloak_user)
    OrgMembership->>DB: UPDATE pending_invitations SET status=accepted, accepted_at=now()
    OrgMembership->>DB: INSERT tenant_memberships (active) which is itself the member grant (TR-7), plus elevated initial_tenant_roles and initial_dept_mappings
    OrgMembership->>DB: outbox.Enqueue(TenantRoleGranted per role)
    OrgMembership->>DB: outbox.Enqueue(DepartmentMembershipGranted per dept)
    OrgMembership->>DB: COMMIT
    OrgMembership->>Valkey: DEL om:memberships, om:members, om:seat_usage
    Note over OrgMembership,SNS: background outbox runner
    OrgMembership->>SNS: TenantRoleGranted, DepartmentMembershipGranted → iam.membership.events
    Note over SNS: Notification consumes these — confirms onboarding to invited user and inviting admin (HLD §8.2.2 step 8, PI-7)
```

**Revoke and expiry.** A `pending` invitation can be revoked by an admin (P-31 → `revoked`, PI-6) or lapse on its own (past `expires_at` → the `invitation-expiry` CronJob sweeps it to `expired`, §13.1, PI-5) — the seat is freed the instant `expires_at` passes regardless of the sweep (SEAT-1 counts only unexpired pending rows). Both paths set `kc_cleanup_pending=true`, so the never-activated Keycloak user is **durably** scheduled for deletion by the `invitation-kc-cleanup` reconciler (PI-9) rather than relying on a best-effort inline delete — no orphaned shell account survives a revoke/expire even under partial failure. A revoked/expired email can be re-invited as a fresh row (PI-1).

### 8.11 Pre-login tenant/realm resolution (new — IAM HLD §8.2.7)

**Problem.** Both §8.1/§8.1b (signup) and the HLD's login flows (§8.2.3 local, §8.2.4 federated) assume the browser already knows which Keycloak realm to redirect to. Nothing in this LLD — or the HLD, before v1.49 — ever specified how an anonymous browser with no bookmarked `/t/<slug>` URL learns that. IAM HLD §8.2.7 closes the gap; this section documents Core's (the sole owning service's) side of it.

**Fast path (no API call).** A browser landing on `app.bcbpsolutions.com/t/<slug>` already carries the slug — the frontend derives `tenant-<slug>` (paid) or uses accompanying link context for the shared `trial` realm directly, without calling this service.

**Cold-start path — PUB-1:**

```mermaid
sequenceDiagram
    participant Browser
    participant Envoy
    participant OrgMembership as Org & Membership (PUB-1)
    participant DB as org_membership DB

    Browser->>Envoy: GET /api/v1/public/tenants/resolve?identifier=acme
    Note over Envoy: no jwt_authn/ext_authz — routed straight through, same carve-out as Keycloak's own /auth, /token (HLD §4.2)
    Envoy->>OrgMembership: GET /api/v1/public/tenants/resolve?identifier=acme  %% no x-user-id / x-tenant-id / x-tenant-roles headers at all
    Note over OrgMembership: no GUCBridge, no app.tenant_id - query runs on the BYPASSRLS sysPool
    OrgMembership->>DB: SELECT realm_id, realm_type, id FROM tenants WHERE slug = identifier UNION ALL pending invitation WHERE email = identifier (one statement, §5.4)
    alt match - dedicated realm
        DB-->>OrgMembership: tenant-acme, dedicated
        OrgMembership-->>Browser: 200 {found:true, realm:"tenant-acme", strategy:"dedicated"}
    else match - shared (trial) realm
        DB-->>OrgMembership: trial, shared, tenant_id
        OrgMembership-->>Browser: 200 {found:true, realm:"trial", strategy:"shared", tenant_id}
    else no match
        DB-->>OrgMembership: (no row)
        OrgMembership-->>Browser: 200 {found:false}  %% identical shape/latency to a match - PUBRES-2
    end
    Browser->>Browser: construct the HLD §8.2.3/§8.2.4 Keycloak authorization-endpoint redirect from the response
```

**Rate-limiting and abuse controls (PUBRES-3) are enforced at the gateway, ahead of Envoy's route to this service** — not in this service's own handler, which applies no IP-keyed throttle of its own. This mirrors the split already drawn for `platform_operator` network isolation (§10.2/AUTH-7): the gateway/Envoy layer owns a boundary this service depends on but cannot itself verify is correctly configured. Since rev 2.43 the per-IP limit and the `ext_authz` carve-out are rendered by this chart (`ingress.publicResolve`, §10.2); CAPTCHA stays a WAF item. See §16 OQ-10 for what remains open.

No event is emitted, no cache is populated (§5.4/§6.1), and no write occurs — this is a pure read, the only side effect being the `iam_org_membership_public_tenant_resolve_total` counter (§11.2).

## 9. Concurrency, Consistency, and Failure Handling

### 9.1 Optimistic concurrency

All mutation endpoints for resources with `record_version` use optimistic locking. The client round-trips the `record_version` it last read; the `UPDATE` includes `WHERE id=$1 AND record_version=$expected`. If `rows_affected == 0`, the service returns **`409 optimistic_lock_conflict`** with the current `record_version` so the client can re-read and retry. (`optimistic_lock_conflict` / `record_version` is the canonical vocabulary used throughout — API-3, TM-10, §5.5, §17; earlier "concurrent_modification" / "expected_version" wording is reconciled to this.)

```go
// Real pattern (internal/adapter/outbound/postgres/membership_repository.go's
// SetStatus/SoftDelete) — keyed on the natural (tenant_id, user_id) identity,
// not the surrogate id, and a zero-rows outcome is diagnosed rather than
// assumed to be a version conflict:
cmd, err := tx.Exec(ctx,
    `UPDATE tenant_memberships SET deleted_at = now(), status = 'left'
     WHERE tenant_id = $1 AND user_id = $2 AND deleted_at IS NULL AND record_version = $3`,
    tenantID, userID, expectedVersion,
)
if cmd.RowsAffected() == 0 {
    // probeMembership distinguishes WHY zero rows matched:
    return r.probeMembership(ctx, tx, tenantID, userID)
}

// probeMembership re-reads by natural key alone (no version filter):
//   no row at all           → 404 ErrMemberNotFound   (already gone)
//   row exists, version off → 409 ErrOptimisticLockConflict{record_version: current}
```

This distinction is load-bearing for §17/CONC-3/CONC-4: a bare "zero rows" is genuinely ambiguous between "someone deleted it first" and "someone else updated it since you read it," and only the second case is a retry-with-fresh-version situation — the first is a `404`, not a `409`.

**Concurrency invariants:**

| # | Invariant |
|---|-----------|
| CONC-1 | All mutable resources carrying `record_version` use optimistic locking on writes — post-decomposition this is the **seven** retained `record_version` tables: `tenants`, `tenant_departments`, `tenant_memberships`, `tenant_roles`, `dept_memberships`, `dept_role_labels`, `pending_invitations` (TRG-1). The monolith's list also carried `departments`, `plans`, the three `group_*_mappings`, `delegations`, and `tender_acl_entries`; all seven of those tables and their optimistic-locking obligations moved out with their owning services (Catalog / Group-Mapping / Tender-ACL / Delegation — §4 relocation note), so their `record_version` discipline now lives in those LLDs. |
| CONC-2 | A versioned mutation succeeds **only** when the stored `record_version` equals the client's expected value (`WHERE … AND record_version = $expected`); on success the `touch_row` trigger increments `record_version` (TRG-1) — the client never sets it directly. |
| CONC-3 | `RowsAffected() == 0` on a versioned `UPDATE` returns **`409 optimistic_lock_conflict`** — the row was modified or deleted by a concurrent request since the client read it. |
| CONC-4 | The `409` response includes the **current `record_version`** (and `updated_at`), so the client can re-read, reconcile, and retry with the fresh version (API-3). |

### 9.2 Idempotency strategy

**Outbound event idempotency.** UUID v7 `id` in every envelope; downstream consumers deduplicate via `processed_events`. Outbox `ClaimLease` prevents double-publish across replicas.

**Outbox publish ordering (rev 2.16/2.17).** An event with a subject is enqueued with `outbox.EnqueueOrdered` under the ordering key `<tenant_id>/<subject>` (the user for membership events, the tenant for tenant events); an event without one uses plain `outbox.Enqueue`. Before the ordered insert, `eventbus/publisher.go`'s `enqueue` takes `pg_advisory_xact_lock(hashtextextended('outbox-order:<key>', 0))` in the same transaction, on every path, so two transactions enqueuing for one key never interleave — the library's precondition for `EnqueueOrdered` (not every write path locks a row identifying the key; I-13 writes nothing). The lock is held to commit/rollback; two transactions taking two keys in opposite order deadlock and `TxRunner` retries the 40P01. The runner publishes one key's records one at a time in enqueue order, so one user's events reach SNS in commit order. **Delivery is not ordered end to end** — the topics and queues are standard, not FIFO, and consumers run concurrently — so consumers keep their own recency guards (EVT-14 here). A key whose head record keeps failing holds the rest of that key until it publishes or dead-letters (`IAMOrgMembershipOutboxOrderingBlocked`, §11.2). Dead-lettered records move to `outbox_dead_letters` after `OUTBOX_MAX_ATTEMPTS` and are retried only through `outbox.Runner.ReprocessDeadLetters` / `ReprocessDeadLettersWith` (`docs/runbook-outbox-dead-letter.md`); a replayed record rejoins the back of its key.

**Internal endpoint idempotency.** Provisioning uses `ON CONFLICT DO NOTHING` (tenant) or `ON CONFLICT DO UPDATE` (memberships, dept_memberships). **There is no `idempotency_key` anywhere in the codebase** — synchronous internal calls (I-3 acceptance, I-5 removal) are idempotent by *state*, not by a dedup ledger: I-3's acceptance flips a `pending` invitation to `accepted` in the same tx that inserts the membership, so a redelivery finds no `pending` row and falls through to the plain-add branch, which the `uq_tm_active_user` unique constraint bounces to `409 member_already_exists` (PI-10, §8.10); I-5's removal is idempotent because a second call against an already-`deleted_at`-set membership returns `404` (§9.3). `processed_events` remains the dedup mechanism, but only for the **async SQS consumer** paths (§9.2 below), not these synchronous HTTP ones.

**JIT membership idempotency.** I-10 applies the resolved `(dept, role)` set with `INSERT … ON CONFLICT (tenant_id, user_id, department_id) DO UPDATE SET role_level=…, deleted_at=NULL` — replayed with the same groups produces identical `dept_memberships`/`tenant_roles`. Post-decomposition the *resolution* (which groups map to which dept/role) is sourced from the Group-Mapping Service (§8.5), but the write and its idempotency are unchanged and remain Core's.

**Idempotency invariants:**

| # | Invariant |
|---|-----------|
| IDEMP-1 | Every externally replayable operation is **convergent**: processing it more than once yields the same final state — no duplicate rows, no double-counting. |
| IDEMP-2 | `processed_events` (composite PK `(event_id, consumer)`) is the **canonical deduplication mechanism** for bus-event consumption (EVT-4, §9.3), accessed only through platform-events' `pkg/inbox` (rev 2.16): `port.Inbox` (`postgres.InboxRepository`) wraps `inbox.Store.Process`, whose claim (`INSERT … ON CONFLICT DO NOTHING`) is the first statement of the one transaction that also runs the consumer's EVT-14 row lock, projection and relay enqueues. A concurrent duplicate blocks on the claim's row lock and is then skipped; an fn error rolls the claim back so the event is retried. This replaced a probe-outside-the-tx + mark-inside-the-tx pattern that let two concurrent deliveries both pass the probe. Retention: `inbox.Store.Prune` (`processed-events-prune`, per consumer). |
| IDEMP-3 | UPSERT-based membership writes **never create duplicate rows** under repeated delivery: `INSERT … ON CONFLICT DO UPDATE` keyed on the natural identity, plus the partial unique index `uq_dm_active_membership` (DM-3), collapses replays onto the same row. |
| IDEMP-4 | **`processed_events` dedup has a bounded window (8-day retention, §15.7) — and that is deliberately sufficient (§16 A43).** A redelivery arriving **within** 8 days is deduped here; a beyond-window duplicate (SQS max 14 days, plus DLQ dwell) is backstopped by the value-level guards — EVT-14's recency guard for lifecycle projections (a late duplicate has `time <= last_event_at` and is skipped as stale), PI-10 for acceptance, and IDEMP-3 for membership UPSERTs — so the 8-day window is a performance/space choice, not a correctness bound. |

### 9.3 Failure scenarios

| Scenario | Detection | Recovery |
|---|---|---|
| DB commit succeeds, Valkey `DEL` fails | Post-commit `DEL` error logged | Short TTL (max 300 s) self-heals; no data loss |
| Outbox runner crashes after SNS publish, before marking published | Lease expires; runner re-claims and re-publishes | Consumer `processed_events` deduplicates |
| `DELETE /tenants/:t/users/:u` cascade invoked twice | **State-based, not a ledger** — `MembershipService.DeleteMember` calls `FindByUserID`, which returns `ErrMemberNotFound` once `deleted_at IS NOT NULL` (`provisioning_service.go`). There is no `idempotency_key`/`processed_events` involvement on this synchronous HTTP path — that mechanism is for the async SQS consumers only. | Second invocation hits the not-found branch and is treated as a no-op |
| RLS GUC not set | `rls_check_tenant` slow path → violation log | 0 rows returned; `iam_rls_violations_total{violation_type="missing_or_invalid_guc"}` rises (`IAMOrgMembershipRLSMissingGUC`) |
| SNS throttle during outbox publish | `platform-events` retryable error | Automatic retry with backoff; after `OUTBOX_MAX_ATTEMPTS` (5) the record moves to `outbox_dead_letters` (EVT-5) and pages; ordered records behind it on the same key wait (§9.2) |
| A database error during a request | `wrapConnErr` / `HandleError` (§17) | Connection/resource failure → `503 db_unavailable`; `statement_timeout`/`lock_timeout`/deadline → `503 request_timeout`; deadlock/serialization after pgcommon's retries → `409 conflict` (`concurrent_update`); all retryable |
| §8.8 removal: Workflow Service call fails | `WorkflowClient` returns non-2xx / times out | `503 workflow_service_unavailable`; no membership/delegation change (WFI-8), admin retries |
| I-10 JIT: Group-Mapping Service call fails on `om:grm`/`om:gdm`/`om:gtrm` miss | `groupmappingclient` returns non-2xx / times out | Login-time JIT provisioning delayed for that login only; the user still authenticates and keeps memberships they already hold (§8.5, ADR-0007 §6.2) |
| I-8 effective-flags: Catalog `GET /internal/plans` fails on `om:plans` miss | `catalogadmin` client error, no cached value | `planDefaults` serves the last-known-good `om:plans` snapshot (stale-if-error); I-8 never hard-fails on a Catalog blip (ADR-0007 §12 mitigation) |
| Department-activation write: Catalog `GET /internal/departments` fails on `om:departments` miss | `catalogadmin` client error | Admin/JIT write path degrades; **not** on I-8's read path (ADR-0007 §6.3) |
| §8.8.4 dept-scope pre-filter: Delegation `GET /internal/delegations/dept-delegate` fails | `delegationcheck` client error / timeout | Gate degrades to **tenant-wide** delegate-impact (still correct, less precise — ADR-0008 §6.4); admin removal path only |

**Failure invariants:**

| # | Invariant |
|---|-----------|
| FAIL-1 | **Dependency failures never leave partial business state.** Cross-service writes are ordered so a failure aborts cleanly with no committed row (the §8.8 removal aborts *before* any state change on a Workflow error), and same-service multi-row writes are a single `RunInTx` (all-or-nothing — I1-4). |
| FAIL-2 | **Cache failures degrade latency only.** A miss, timeout, or Valkey outage falls through to PostgreSQL; correctness is unaffected because the DB is the source of truth (CACHE-2 / CACHE-9). The read-through caches (`om:plans`/`om:departments`/`om:grm`/`om:gdm`/`om:gtrm`) additionally fall through to their owning service on a miss, and to a last-known-good snapshot if that service is also unreachable (§9.3, ADR-0007 §12). |
| FAIL-3 | **Outbox publication may repeat; effects are exactly-once at the consumer.** The publisher is at-least-once (it re-publishes after a crash before marking `published`); consumers dedup on `processed_events` (EVT-4 / EVT-10 / IDEMP-2). |
| FAIL-4 | **Scheduled jobs are safe to restart and re-run.** The 8 real K8s CronJobs (`trial-cleanup`, `invitation-expiry`, `invitation-kc-cleanup`, `realm-config-sync`, `outbox-prune`, `processed-events-prune`, `parked-events-replay`, `trial-ledger-prune`, §13.1) are idempotent — a re-run re-selects only still-eligible rows and repeats no completed work. `schema-gov prune` is a **separate execution substrate** — a GitHub Actions CI workflow (`.github/workflows/schema-prune.yml`), not a `cmd/reconciler` job — but is likewise safe to re-run (dry-run by default, archive-then-delete on `--execute`, §7.3.1). (The delegation-expiry / review CronJobs and `seat-overage-reconcile` are retired — the former moved to the Delegation Service, the latter retired under CD-54.) |
| FAIL-5 | **Missing tenant context fails closed.** An unset or malformed `app.tenant_id` yields zero rows and permits no writes via RLS (RLS-2). |
| FAIL-6 | **A cross-service dependency being down never corrupts Core state, and never affects the I-8 read hot path.** All the new synchronous edges (Catalog cache-population, Group-Mapping resolution, Delegation dept-scope check) are on admin/login/removal write paths; each fails cleanly (fall-through-to-cache, defer-the-login, or degrade-to-tenant-wide) and none appears in I-8's four-table read (ADR-0007 §14 / ADR-0008 §14). |

### 9.4 Consistency guarantees

- **Membership → event**: `INSERT tenant_memberships` (which is itself the `member` grant, TR-7 — no `member` row is written, §16 A29) plus any elevated `INSERT tenant_roles` + their `outbox.Enqueue(TenantRoleGranted)` are in the same `RunInTx`. A plain member with no elevated role commits a `tenant_memberships` row and **no** `tenant_roles` rows/events. A role grant/revoke via `PUT .../roles` (P-28) is a `tenant_roles`-only write; it enqueues its `TenantRoleGranted`/`TenantRoleRevoked` in the same `RunInTx` as the write (TR-4).
- **JIT membership → dept membership**: all `(dept, role)` assignments for a user+tenant resolved in one I-10 call are applied in a single `RunInTx`; partial failure rolls back all (§8.5).
- **Capacity gate**: this service holds no quota state (§16 A26). The one hard resource limit it enforces — seat counts, `tenants.licensed_seats` (§16 A10) — uses `SELECT … FOR UPDATE` on the tenant row within `RunInTx` (P-6, SEAT-1), transactionally, not advisorily.

**Consistency invariants:**

| # | Invariant |
|---|-----------|
| CONS-1 | **Write + event are atomic.** A business write and its integration event(s) are committed together through the transactional outbox — the domain row and its `outbox_events` row share one `RunInTx` (EVT-10). No event without its state change; no committed state change without its event. |
| CONS-2 | **JIT membership is per-request atomic.** All `(dept, role)` memberships resolved for a user in one I-10 call are applied in a single `RunInTx` (§8.5); a partial assignment is impossible (FAIL-1). *(The monolith's availability-first delegation invariant that formerly held this ID moved to the Delegation Service LLD with the delegation lifecycle — see §4 relocation note.)* |
| CONS-3 | **Advisory display vs. transactional hard limits.** Metered quotas are owned by the **Usage & Metering Service** (§16 A26) — O&M holds no quota state. The one **capacity** limit O&M gates — **seat counts, `tenants.licensed_seats`** — is enforced **transactionally** at P-6 (SEAT-1): `SELECT ... FOR UPDATE` on the tenant row within `RunInTx`, never from the advisory `om:seat_usage:{tenant}` display cache (CACHE-5), so concurrent invites cannot race past the cap. |

### 9.5 Operational invariants

*(Consolidated as §7.5's EVT-1..9 were: exact duplicates of already-stated invariants are cross-referenced rather than re-numbered.)*

| Suggested | Disposition |
|---|---|
| **OPS-1** — "Outbox dead letters require human intervention and trigger immediate paging." | **Duplicate — already EVT-5 + the §11.2 alert rule + §20.1.** No new ID. |
| **OPS-2** — "Scheduled reconcilers must be safe to retry and may execute multiple times without changing the final state." | **Duplicate — already FAIL-4.** The delegation-expiry example the monolith cited here moved to the Delegation Service; the generalization (all Core reconcilers idempotent) is unchanged. No new ID. |
| **OPS-3 / OPS-4** — quota accounting correctness / gateway batching. | **No longer applicable to this service (§16 A26).** Quota accounting lives in the Usage & Metering Service. Retained as a historical cross-reference; no ID. |

---

## 10. Security

### 10.1 Tenant isolation — three layers

**Layer 1** — Keycloak realm boundary. **Layer 2** — PostgreSQL RLS with `app.tenant_id` GUC, `FORCE ROW LEVEL SECURITY`, `WITH CHECK`. **Layer 3** — audit-tagged cross-tenant detection via `rls_violation_log`, exported as `iam_rls_violations_total` and alerted in Prometheus (§20.2). Identical mechanism to `iam-user-profile` and — post-decomposition — to the RLS bridge the Group-Mapping, Tender-ACL, and Delegation services now replicate over their own tenant-scoped schemas (ADR-0007 §8, ADR-0008 §8).

**Special: `tenants` table policy.** The RLS policy on `tenants` matches `id = current_setting('app.tenant_id', true)::uuid` — a tenant can only read/write its own row, enforced at the DB level.

### 10.2 Network isolation

Internal routes (`/api/v1/internal/*`) protected by Kubernetes NetworkPolicy. Only IAM-namespace service accounts may reach them, plus explicit, route-scoped grants from other namespaces: the Commercial callers (`commercialCallers`, I-11/I-17/I-18), the Workflow services (`workflowCallers`, `workflow-app`, I-13/I-15/I-19), the Tender Service (`tenderCaller`, `tender-app`, I-20), the LLM Workers (`llmWorkersCaller`, `llm-workers`, I-8, rev 2.69), the LLM API (`llmApiCaller`, `tender-app`/`llm-retrieval-generation` SA, I-8, rev 2.70), the **LLM Ingestion erase workers** (`ingestionCaller`, `llm-ingestion-workers` namespace / `llm-ingestion-workers-erase` SA, I-17, rev 2.77), and the **Signup BFF** (`signupBffCaller`, rev 2.37). The Signup BFF is the one public-facing caller, so it is admitted **per pod, never per namespace** (Signup BFF decision BFF-1, C-5): the NetworkPolicy admits only pods labelled `app.kubernetes.io/name: bff-signup` in namespace `bff` (the chart fails on an empty `podSelector`), and the Istio AuthorizationPolicy admits only the `cluster.local/ns/bff/sa/bff-signup` principal on the exact paths `POST /api/v1/internal/tenants` (I-1) and `GET /api/v1/public/tenants/resolve` (PUB-1, the slug pre-check — rev 2.38). Any other workload placed in `bff` gets nothing without its own explicit grant. Public Envoy does not route `/internal/*`.

**CD-19 access matrix — staging equals prod, pinned in CI (rev 2.40).** The Istio AuthorizationPolicy renders in **staging and prod** with identical rules (staging previously had `commercialCallers.istio.enabled: false`, leaving only the NetworkPolicy and the app-layer allow-list there). It is one ALLOW policy whose rules are exactly:

| Source | Admitted operations |
|---|---|
| namespaces `iam`, `gateway`, `observability` | any (mirrors the base NetworkPolicy; the only unrestricted rule) |
| `cluster.local/ns/billing/sa/commercial-billing` | GET `*/seat-usage`, `*/plan-change-check`; `notPaths` `/api/v1/tenants/*` (I-11, I-18) |
| `cluster.local/ns/commercial/sa/commercial-entitlements` | GET `*/plan-context` (I-17) |
| `cluster.local/ns/bff/sa/bff-signup` | POST `/api/v1/internal/tenants` (I-1), `/api/v1/internal/trial-eligibility` (CR-4, rev 2.44); GET `/api/v1/public/tenants/resolve` (PUB-1) |
| namespace `workflow-app` | POST `*/assignee-override` (I-13); GET `*/exists`, `*/eligibility` (I-15, I-19) |
| namespace `tender-app` | GET `*/departments`; `notPaths` `/api/v1/tenants/*` (I-20) |
| `cluster.local/ns/llm-workers/sa/llm-workers` | GET `*/memberships`; `notPaths` `/api/v1/tenants/*` (I-8, rev 2.69) |
| `cluster.local/ns/tender-app/sa/llm-retrieval-generation` | GET `*/memberships`; `notPaths` `/api/v1/tenants/*` (I-8, rev 2.70) |
| `cluster.local/ns/notification/sa/notification-router` | GET `*/members`, `*/plan-context`, `*/locale`; `notPaths` `/api/v1/tenants/*`, `/api/v1/operator/*` (I-21, I-17, I-9); GET `*/memberships`; `notPaths` `/api/v1/tenants/*` (I-8) — rev 2.72 |
| `cluster.local/ns/llm-ingestion-workers/sa/llm-ingestion-workers-erase` | GET `*/plan-context` (I-17 — erasure check, rev 2.77; erase-worker pods only, Ingestion reply 2026-12-11 §2) |
| `cluster.local/ns/platform-token-issuer/sa/platform-token-issuer` | GET `*/plan-context`, `*/memberships`; `notPaths` `/api/v1/tenants/*`, `/api/v1/operator/*` (I-17, I-8; rev 2.79; `tokenIssuerCaller`, disabled by default and in every environment overlay) |

At L4 the NetworkPolicy admits `billing`, `commercial`, `bff`, `llm-workers`, `notification` (pod label `notification-router`) and `llm-ingestion-workers` (pod label `llm-ingestion-workers-erase`) only together with their caller's pod labels (`app.kubernetes.io/name` = `commercial-billing` / `commercial-entitlements` or `commercial-entitlements-reconciler` / `bff-signup` / `llm-workers` / `notification-router` / `llm-ingestion-workers-erase`), on the API port only; no rule admits them by namespace alone. The Entitlements reconciler CronJob pods share the `commercial-entitlements` SA, so the Istio principal rule above covers them (rev 2.68). All six LLM worker Deployments (one per task queue) share the `llm-workers` label and ServiceAccount (rev 2.69). At the app layer the `commercial-system` principal reaches only I-11, I-17 and I-18 (`commercialSystemAllowedRoutes`), the `llm-system` principal only I-8 (`llmSystemAllowedRoutes`), the `notification-system` principal only I-21, I-17, I-9 and I-8 (`notificationSystemAllowedRoutes`, rev 2.74), and the `ingestion-system` principal only I-17 (`ingestionSystemAllowedRoutes`, rev 2.77), and the `token-issuer-system` principal only I-17 and I-8 (`tokenIssuerSystemAllowedRoutes`, rev 2.79); `RejectSystemPrincipal` refuses all six reserved principals on tenant-facing and operator routes. CI enforces all five: `test/helm/access_matrix_test.go` (`make helm-access-check`, after `helm-check.sh` in `validate-quality.yml`) renders the chart with the staging and prod values, using the same `--set` stubs as `helm-check.sh`, and fails on any extra or missing principal, namespace, method or path; `TestCommercialSystemAllowedRoutes_StableKeys`, `TestLlmSystemAllowedRoutes_StableKeys`, `TestNotificationSystemAllowedRoutes_StableKeys`, `TestIngestionSystemAllowedRoutes_StableKeys` and `TestTokenIssuerSystemAllowedRoutes_StableKeys` pin the app-layer lists. A live 2xx/403 probe of the same matrix still runs at the first staging deployment. The new internal endpoint **I-15** (`members/:user_id/exists`) inherits this boundary exactly — it is reachable only mesh-internally (mTLS), by the Tender-ACL and Delegation services, and carries no external ingress (IAPI-1).

When `tokenIssuerCaller.enabled` (rev 2.79), the NetworkPolicy also admits pods labelled `app.kubernetes.io/name: platform-token-issuer` in namespace `platform-token-issuer`, on the API port only (the chart fails on an empty `podSelector`; the issuer's relay and job pods carry other labels and are not admitted), and the `token-issuer-system` principal reaches only I-17 and I-8 (`tokenIssuerSystemAllowedRoutes`, pinned by `TestTokenIssuerSystemAllowedRoutes_StableKeys` and, over every registered route, `TestTokenIssuerSystem_EveryRegisteredRoute`).

**The new public endpoint PUB-1 has the opposite network posture from every other route in this catalogue.** Instead of being walled off from the public Envoy, it must be walled off from `ext_authz`/AuthZ Enrichment — Envoy needs to route `GET /api/v1/public/tenants/resolve` to this service **without** the `jwt_authn`/`ext_authz` filter chain applied, the same carve-out already made for Keycloak's own `/auth`/`/token` endpoints (IAM HLD §4.2). **The carve-out is in the chart since rev 2.43** (`deploy/helm/templates/publicresolve.yaml`, `ingress.publicResolve.enabled`, off by default; HTTPRoute mode only — the chart fails on `ingress.type: Ingress`). Three Envoy Gateway resources, rendered together or not at all:

| Resource | What it does |
|---|---|
| HTTPRoute `<release>-public-resolve` | One rule: path **Exact** `/api/v1/public/tenants/resolve`, method **GET**, the main route's hostnames, backend this service |
| SecurityPolicy `<release>-public-resolve` | Targets only that route, **no `mergeType`**, no `jwt`/`extAuth` (CORS only, mirroring `ingress.securityPolicy.cors` origins, GET). A route-level policy without `mergeType` replaces the Gateway-level policy for its route, so neither `jwt_authn` nor `ext_authz` runs there. The main route's own policy keeps `mergeType: StrategicMerge`, so the gateway auth stays on everything else |
| BackendTrafficPolicy `<release>-public-resolve` | PUBRES-3's limit: `rateLimit.global.rules[]`, one rule per CIDR family (`0.0.0.0/0`, `::/0`) with `clientSelectors[].sourceCIDR.type: Distinct` (one bucket per client IP), `20`/`Hour` by default (`ingress.publicResolve.rateLimit`; the chart fails on `requests <= 0`). Envoy Gateway carries rate limits on BackendTrafficPolicy, not SecurityPolicy |

**Why the main route cannot re-apply auth or bypass the limit.** The main HTTPRoute matches `PathPrefix /api/v1` on the same hostnames. Gateway API resolves overlapping matches across all HTTPRoutes on a listener by precedence — hostname, then an **Exact** path match over any prefix match, then the longest prefix, then method — so a `GET` to exactly this path always selects the public rule. Every other request falls through to the main route and its gateway JWT + `ext_authz`: another method on this path (the rule is GET-only), a trailing slash, any other `/api/v1/public/*` path. So the only unauthenticated way in carries the limit; the query string plays no part in matching. PUB-1 is a CORS simple request (GET, no custom headers), so no preflight needs a route of its own — the SDK must not add custom headers to this call.

**Main route's gateway limit.** The coarse, shared burst limit on the main route (`ingress.rateLimit`, off by default) is likewise a route-level BackendTrafficPolicy `<release>` (`templates/backendtrafficpolicy.yaml`), never part of the main SecurityPolicy, which carries CORS only (rev 2.43).

**Platform prerequisites (not in this repo):** Envoy Gateway's global rate-limit service (Redis) must be enabled, and a ClientTrafficPolicy must make the client IP the browser's (`clientIPDetection` via trusted `X-Forwarded-For`, or proxy protocol behind the NLB) — otherwise every request shares the load balancer's IP and the 20/hour bucket is global. CAPTCHA escalation is a WAF item (PUBRES-3). The `gateway` namespace is already admitted by the NetworkPolicy and the Istio namespace rule, so no L4/L7 change is needed for this route. Remaining open items: §16 OQ-10.

**Operator-route isolation is real at the handler layer; the network layer is not modeled in this chart today.** `deploy/helm/templates/networkpolicy.yaml` defines **one** generic ingress rule covering the whole service port for traffic from "the ingress controller / gateway namespace" — there is no separate operator-vs-public-ingress object anywhere in this repo's Helm chart (`httproute.yaml`/`ingress.yaml`/`values.yaml` likewise template one path list, not two). So `/api/v1/operator/*` is **not** currently isolated from `/api/v1/*` at the K8s NetworkPolicy layer the way this section previously claimed. What *is* real and verified is **AUTH-6**: `RequireOperatorRole` (`internal/adapter/inbound/http/middleware.go`) re-checks `platform_operator` from `rc.Roles` before any DB access, on every operator-route request, regardless of network path. If a genuinely separate operator ingress/NetworkPolicy exists, it would have to be defined outside this repo (a platform-level Gateway resource this chart doesn't own) — treat AUTH-7's "network layer" as an operational expectation to confirm with the platform team, not a guarantee this chart enforces. Post-decomposition only two operator routes remain in Core (O-4 feature-flags, O-7 reassign-owner); the departments/plans operator routes moved to the Catalog Service.

### 10.3 Input validation

`slug` — DNS-label rules, 3–63 chars: `^[a-z0-9]([a-z0-9-]{1,61}[a-z0-9])?$` plus a length check (`provisioning_service.go`'s `isValidSlug`; a failure is `400 validation_error`), immutable after set. `default_locale` — BCP-47. `role_level`/`role_code` — ENUM. All UUID fields validated at the handler layer. (`scope` and `keycloak_group_name` validation moved out with the Delegation and Group-Mapping services respectively.)

### 10.4 Authorization rules

| Action | Required roles |
|---|---|
| Read tenant details | Any authenticated tenant member |
| Update tenant name/locale | `tenant_owner` |
| Toggle `local_accounts_enabled` | `tenant_owner` only |
| Update `mfa_freshness_seconds` (P-2, §16 A20) | `tenant_owner` only |
| Invite user to tenant (P-6, two-step invite→accept, §16 A11) | `tenant_admin`, `tenant_owner`; `initial_tenant_roles` containing `tenant_owner`/`tenant_admin` requires `tenant_owner` (AUTH-2 exception, HLD §6.4) |
| List / revoke pending invitations (P-30 / P-31, §16 A11) | `tenant_admin`, `tenant_owner` |
| Remove user; suspend/reactivate (P-8, P-7) | `tenant_admin`, `tenant_owner`; removing, suspending or reactivating a member who holds `tenant_owner`/`tenant_admin` requires `tenant_owner` (AUTH-2 exception, rev 2.58); last-owner protected (TM-8) |
| Grant/revoke tenant-level role(s) (P-28, §16 A14) | `tenant_admin`, `tenant_owner`; granting or revoking `tenant_owner`/`tenant_admin` requires `tenant_owner` (AUTH-2 exception, HLD §6.4); last-owner protected (TM-8) |
| Assign user to department (P-10/P-11) | `tenant_admin`, `tenant_owner` |
| Activate/deactivate a tenant department (P-24/P-25) | `tenant_admin`, `tenant_owner` |
| Update a dept-role display label (P-13) | `tenant_admin`, `tenant_owner` |
| Resolve a blocked removal/demotion (`replace_delegate`/`stop_workflows`, P-26) | `tenant_admin`, `tenant_owner` (§8.8.3/§8.8.4, WFI-4); `tenant_owner` only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58) |
| Reset a member's MFA (P-34, §16 OQ-8/F6) | `tenant_admin`, `tenant_owner`; `tenant_owner` only when the target holds `tenant_owner`/`tenant_admin` (rev 2.58); fail-closed on RP-9 outage |
| Read own session context (P-35) | Any active member, about themself only (no parameter names anyone else) |
| View seat usage (P-27) | `tenant_admin`, `tenant_owner`; Billing internally (I-11) |
| Change `licensed_seats` | Billing only, via `TenantSeatsChanged` (§16 A10, SEAT-4) |
| Set/clear per-tenant `feature_flags` overrides (O-4, §16 A18) | `platform_operator` only (T-9, OP-6) |
| Reassign owner of an ownerless tenant (O-7, §16 A39) | `platform_operator` only (TM-12, T-13) |
| List/search tenants, read a tenant's feature-flag overrides, list its active members (O-8, O-9, O-10, rev 2.71) | `platform_operator` only |
| Provision tenant (I-1/I-2) | Internal service only (NetworkPolicy) |
| Membership-existence check (I-15) | Internal service only (NetworkPolicy) — Tender-ACL and Delegation services |
| Resolve tenant/realm pre-login (PUB-1) | **None** — anonymous, pre-authentication caller by design (PUBRES-1/PUBRES-2) |

Authorization rows for the extracted concerns — create/cancel/extend/reassign delegation, grant tender ACL, configure group mappings, create/update system departments, edit the plan catalog — have moved to their services' LLDs (§4 relocation note); they are no longer Core authorization decisions.

---

## 11. Observability

### 11.1 SLOs (HLD §3.4)

| Endpoint class | SLO (p99) |
|---|---|
| `GET /api/v1/internal/users/:id/memberships` (I-8, cache hit) | 15 ms |
| `GET /api/v1/internal/users/:id/memberships` (I-8, cache miss) | 30 ms — a **four-table** join post-decomposition (delegations removed, ADR-0008 §14); comfortably inside budget, strictly faster than the monolith's five-table join |
| `GET /api/v1/internal/tenants/:id/members/:user_id/exists` (I-15) | 15 ms (single indexed lookup, short-TTL cached) |
| `GET /api/v1/tenants/:id/members` (P-4) | 30 ms |
| `POST /api/v1/tenants/:id/members` (P-6, includes the SEAT-1 `FOR UPDATE` + count) | 100 ms |
| `DELETE /api/v1/tenants/:id/members/:user_id` (P-8, includes the §8.8 `WorkflowClient.GetDelegateImpact` call, and — on a dept-scoped path — the `delegationcheck` dept-delegate call) | 200 ms |
| `POST /api/v1/tenants/:id/users/:user_id/removal-resolution` (P-26, one Workflow round-trip — `ReassignDelegate` or `CancelByDelegate`, never both, §8.8.3) | 350 ms |
| `PATCH /api/v1/tenants/:id/members/:user_id` (P-7 suspend — best-effort, fail-open advisory `GetDelegateImpact`, WFI-13) | 150 ms |
| **Inbound lifecycle projection freshness** (producer publish → `tenants` projection reflects it) — `tenant-orgm-q` / `billing-orgm-q` (§16 A42, SLO-3) | 30 s p99 |

*(The monolith's `DelegationStarted` publish-half and end-to-end SLOs, SLO-2, moved to the Delegation Service LLD with the delegation event.)*

**SLO measurement invariants:**

| # | Invariant |
|---|-----------|
| SLO-1 | Latency SLOs are measured at the public/internal API boundary and include all synchronous work — cache/DB access **and** any synchronous downstream call the operation blocks on (e.g. P-8 includes the Workflow round-trip). Event SLOs are measured end-to-end from outbox commit to the downstream business effect. |
| SLO-3 | **Inbound lifecycle projection freshness is an explicit, alerted SLO (§16 A42).** A tenant/billing lifecycle event should reflect in the `tenants` projection within **30 s p99** of publish — measured as consumer lag on `tenant-orgm-q`/`billing-orgm-q` (`iam_org_membership_lifecycle_event_lag_seconds`). Because EVT-14 now *silently* skips stale events (§16 A33), a **consumer-lag alert is the primary drift signal**, not the DLQ (the lag-threshold rule itself is not yet in `deploy/monitoring/`, §11.2). Timeliness, not correctness — the projection is eventually consistent regardless. |

### 11.2 Prometheus metrics

**This table reflects what `internal/adapter/outbound/metrics/business.go` actually registers today.** An earlier revision of this table presented a larger, aspirational Phase-6 metric surface as if already implemented — corrected below, with the aspirational set called out separately at the end of this subsection.

Per the IAM Platform Observability Standard's three-tier hierarchy (platform-gincommon v1.5.0). **Every series carries the same three const labels — `domain` (`iam`), `service` (`iam-org-membership`) and `environment` (`APP_ENV`: local|dev|test|staging|prod)** — injected by gincommon's constructors, never by a call site; `metrics.Register` is a no-op until gincommon is initialised. The generated, CI-checked inventory of every series this service exposes (including the library-emitted ones) is [`docs/observability/metric-registry.md`](../observability/metric-registry.md) (`make metrics-inventory`); `docs/observability/` also carries the implementation notes (`README.md`), renamed/removed names (`migration.md`) and per-alert runbooks (`runbooks.md`).

- **Tier 1 — `platform_*`**: a concept common across domains (IAM, Workflow, Billing, Tender Management, ...) with identical semantics. Name, help, labels and buckets come from the central Platform Observability Registry (`platform-gincommon` `internal/obsregistry/registry.json`). Most are emitted by the platform libraries themselves (platform-gincommon HTTP, platform-events SQS/SNS/outbox, platform-pgcommon DB pool); this service builds only the three it also writes into, with `gincommon.NewShared*Vec`, adopting the library's collector when it is already registered.
- **Tier 2 — `iam_*`**: a concept shared across IAM-domain services. Since v1.5.0 the four this service emits are registry entries (status `proposed`), built the same way with `gincommon.NewShared*Vec` (`business.go`'s `registerShared`).
- **Tier 3 — `iam_org_membership_*`**: unique to this service, built with `gincommon.NewCounterVec`/`NewGauge`/`NewHistogramVec` (`registerServiceMetrics`), which validate the prefix (derived from `ServiceName`), suffix and labels. No raw `prometheus.New*` constructor remains.

**Library-emitted metrics this service relies on (not built here):** `platform_messages_received_total{queue}`, `platform_messages_processed_total{queue,event_type}`, `platform_messages_failed_total{queue,event_type,reason}`, `platform_retry_total`, `platform_dlq_messages_total{operation,event_type,reason}` (approved — counted once per DLQ forward by platform-events: `max_receive`, `malformed`/`decode_error`, `explicit` for this service's permanent-reject forwards, and `operation="outbox_publish"`/`max_attempts`; this service never increments it, rev 2.15), `platform_duplicate_messages_total{queue,event_type}` (proposed — recorded by `pkg/inbox` on each duplicate), `platform_queue_depth`/`platform_dlq_depth{queue}` (proposed — sampled every `SQS_QUEUE_DEPTH_INTERVAL`, 60s), `platform_event_propagation_seconds`, `platform_outbox_pending_events`/`_oldest_pending_age`/`_ordering_blocked_events`, `platform_db_pool_*` and `platform_db_transaction_retries_exhausted_total` (pgcommon), the `platform_http_*` server metrics (gincommon), and `platform_audit_*` (platform-audit, registered by `audit.InitMetrics` in `cmd/server`: audit-outbox backlog, delivery outcomes and lag, runner liveness; rev 2.50).

| Metric | Tier | Type | Labels | Description |
|---|---|---|---|---|
| `platform_dependency_request_seconds` | 1 | Histogram | `dependency` (`catalog`\|`group_mapping`\|`delegation`\|`realm_provisioner`\|`workflow`\|`token_service`), `operation` (snake_case client endpoint), `outcome` (`success`\|`error` — transport failure or 5xx) | Synchronous peer-service call latency, recorded by `metrics.ObserveDependencyCall` from all six outbound clients; platform-events records its own SNS/SQS/codec calls on the same collector. **Status: Proposed** (`registry.go`) — shadow-emitted; the Tier-3 pair below is authoritative until ratified |
| `iam_org_membership_dependency_call_duration_seconds` | 3 | Histogram | `target_service`, `endpoint` | Tier-3 predecessor of `platform_dependency_request_seconds`, from the same call site — this repo's alerting/SLO source. Direct source for the §18.7–§18.9 latency budgets |
| `iam_org_membership_dependency_call_failures_total` | 3 | Counter | `target_service`, `endpoint`, `reason` | Authoritative cross-service failure counter. `reason` = `timeout`\|`transport`\|`http_4xx`\|`http_5xx`\|`http_other`\|`fallback_served` (`fallback_served` recorded by `CatalogService`/`GroupMappingService`, which alone know a stale value was served). The registry concept is `platform_dependency_request_seconds_count{outcome="error"}`; no `platform_dependency_errors_total` is emitted (rev 2.16) |
| `iam_org_membership_processed_events_duplicates_total` | 3 | Counter | `consumer` | SQS redeliveries filtered by the `processed_events` composite PK (IDEMP-4) — authoritative until `platform_duplicate_messages_total` ratifies |
| `iam_org_membership_consumed_event_rejected_total` | 3 | Counter | `event_type`, `reason` | Consumed events rejected straight to the DLQ: `future_time_clamp` (EVT-15) or `schema_violation` (EVT-17), counted at the reject site (rev 2.15) |
| `iam_org_membership_unknown_event_acknowledged_total` | 3 | Counter | `event_type` (rev 2.17: the always-`unknown` `topic` label was dropped) | Consumed events with no wired handler (`ackUnknown`) — sustained nonzero means a producer added a new type |
| `iam_rls_violations_total` | 2 | Counter | `violation_type` (`cross_tenant_access`\|`missing_or_invalid_guc`\|`missing_primary_email`\|`other`) | RLS violations read from `rls_violation_log` every 5 min by the exporter goroutine (`GaugeRepository.RLSViolationCounts`, Layer 3, §4.2/§10); an out-of-set value is recorded as `other` |
| `iam_auth_session_revoke_failed_total` | 2 | Counter | `reason` (`transport`\|`http_4xx`\|`http_5xx`\|`http_other`) | Best-effort Realm-Provisioner session-revocation failures on suspend/removal/de-privilege (AUTH-8), **no `tenant_id` label** |
| `iam_org_membership_lifecycle_event_skipped_total` | 3 | Counter | `event_type` | Lifecycle events skipped by the recency guard (EVT-14) |
| `iam_org_membership_lifecycle_event_lag_seconds` | 3 | Histogram | `event_type` | Seconds between `event.time` and consumer apply time, including retries — the SLO-3 drift signal (§16 A42). Overlaps `platform_event_propagation_seconds` (envelope time to first receipt) |
| `iam_org_membership_delegate_suspend_impact_total` | 3 | Counter | `checked` (`true` — the advisory fired; `false` — Workflow unavailable, suspension committed unchecked) | P-7 suspension delegate-impact advisories (§8.8.5, WFI-13) — advisory, never a block |
| `iam_org_membership_tenant_ownerless_escalated_total` | 3 | Counter | `reason` (`user_removed`\|`user_suspended`) | Tenants that just entered the ownerless state (TM-12: I-5 removal, or I-4 suspend, DEC-2), incremented after commit in `provisioning_service.go` — every increment should page |
| `iam_org_membership_seat_limit_reached_total` | 3 | Counter | `plan` | P-6 invites refused by the SEAT-1 cap |
| `iam_org_membership_invite_throttled_total` | 3 | Counter | `reason` (`reinvite_too_soon`\|`tenant_rate_limited`\|`actor_rate_limited`) | P-6 invites refused by the abuse guards (§16 A41, PI-11/PI-12, SECURITY-5) |
| `iam_org_membership_realm_sync_failed_total` | 3 | Counter | `stage` (`patch_realm_config`\|`clear_marker`) | `realm-config-sync` reconciler failures (T-15) |
| `iam_org_membership_delegate_removal_blocked_total` | 3 | Counter | `scope` (`tenant_removal`\|`dept_removal`\|`dept_demotion`) | Removals/demotions refused with `409 workflow_resolution_required` (WFI-3, §8.8/§8.8.4) |
| `iam_org_membership_delegate_reassignment_total` | 3 | Counter | `action` (`replace_delegate`\|`stop_workflows`) | P-26 removal-resolution completions |
| `iam_org_membership_membership_exists_check_total` | 3 | Counter | `caller` (the calling service; `tender-acl` and `delegation` pre-warmed), `result` (`active`\|`inactive`) | I-15 grant-time membership-existence checks served |
| `iam_org_membership_tenant_provisioning_backstop_total` | 3 | Counter | `result` (`created`\|`already_exists`) | `TenantIdentityProvisioned` events handled by the signup provisioning backstop (rev 2.33). `created` means the signup's own I-1 call had not completed — a rising rate means signups are leaning on the backstop. Rejections count on `iam_org_membership_consumed_event_rejected_total{reason="provisioning_rejected"}` |
| `iam_org_membership_tenant_events_parked_total` | 3 | Counter | `event_type` | Lifecycle/billing events parked because their tenant had no row yet (EVT-18, rev 2.41) |
| `iam_org_membership_tenant_events_replayed_total` | 3 | Counter | `event_type`, `trigger` (`provisioning`\|`sweep`) | Parked events replayed once the tenant existed — by I-1 right after creating the row, or by the `parked-events-replay` CronJob (rev 2.41) |
| `iam_org_membership_parked_tenant_events_stale` | 3 | Gauge | — | Events parked for over 10 minutes (EVT-18): a signup that never completed or a replay that keeps failing. Exporter goroutine over `GaugeRepository` on `sysPool` (rev 2.41) |
| `iam_org_membership_tenant_header_path_mismatch_total` | 3 | Counter | `route` (gin route template, bounded), `method`, `action` (`overridden`\|`rejected`) | `/internal/tenants/:id/*` requests whose `x-tenant-id` differed from the path tenant (IAPI-6, rev 2.31). Tier-3 stand-in for the proposed domain-shared `iam_tenant_header_path_mismatch_total`, pending a platform-gincommon registry entry. Alert `IAMOrgMembershipTenantHeaderPathMismatch` (info) |
| `iam_org_membership_assignee_eligibility_check_total` | 3 | Counter | `result` (`eligible`\|`not_member`\|`member_not_active`\|`department_not_active`\|`not_in_department`\|`level_insufficient`, all pre-warmed) | I-19 assignee-eligibility reads served to the Workflow Services (rev 2.30) |
| `iam_org_membership_public_tenant_resolve_total` | 3 | Counter | `result` (`found`\|`not_found`) | PUB-1 lookups served (IAM HLD §8.2.7). The `identifier` is never a label value |
| `iam_org_membership_tenant_ownerless` | 3 | Gauge | — | Tenants with `ownerless_since IS NOT NULL` (T-13). Sustained > 0 pages |
| `iam_org_membership_realm_sync_pending` | 3 | Gauge | — | Tenants with `realm_sync_pending=true` (T-15); the failure counter is `iam_org_membership_realm_sync_failed_total` above |
| `iam_org_membership_pending_invitations_stale` | 3 | Gauge | — | Pending invitations past `expires_at` that `invitation-expiry` hasn't flipped yet — no `tenant_id` label |

The four gauges and `iam_rls_violations_total` are fed by the five exporter goroutines in `cmd/server/exporters.go` (5-minute ticker over the BYPASSRLS `sysPool`). The reconciler shares the server's `service="iam-org-membership"` identity and pushes each run's metrics to `PROMETHEUS_PUSHGATEWAY_URL`, grouped by `cronjob`.

**Not implemented:** `iam_org_membership_membership_joins_total`/`_leaves_total`, `iam_group_mapping_resolution_errors_total`, `iam_org_membership_memberships_cache_hit_ratio`, `iam_org_membership_membership_lookup_latency_seconds`, `iam_org_membership_invitations_created_total`/`_accepted_total`/`_expired_total`/`_revoked_total`, `iam_org_membership_invite_kc_cleanup_pending`/`_failed_total`. None exists in `internal/adapter/outbound/metrics/business.go`; treat them as targets, not current fact. *(Corrected rev 2.18: `platform_queue_depth`/`platform_dlq_depth` and `platform_retry_total`, previously listed here as deliberately not implemented, are emitted by platform-events — queue-depth sampling is on, `SQS_QUEUE_DEPTH_INTERVAL` 60s.)*

*(The monolith's `iam_delegation_*` metrics — created/expired/review-pending/review-expired/expiry-deferred/exceeding-tenant-cap — moved to the Delegation Service LLD with the delegation lifecycle.)*

**Alerts — implemented rules.** `deploy/monitoring/app-alerts.yml` (28 alerts), `deploy/monitoring/slo-rules.yml` (6 recording rules + 5 burn-rate/SLO alerts), `deploy/monitoring/schema-registry-alerts.yml` (4), `deploy/monitoring/platform-audit-rules.yml` (18 recording rules + 13 `PlatformAudit*` alerts, vendored from platform-audit v0.1.0 with service/mode filled — re-vendor on upgrade; runbooks are the library's, rev 2.50) and the Helm `PrometheusRule` (`deploy/helm/templates/prometheusrule.yaml`, 25 — the in-cluster subset of `app-alerts.yml`). Dashboards: `deploy/monitoring/dashboards/` (`business-health`, `data-integrity`, `i8-latency`, `platform-audit`). Per-alert runbooks: `docs/observability/runbooks.md`.

| Area | Alerts (`app-alerts.yml`) |
|---|---|
| Availability / HTTP | `IAMOrgMembershipDown`, `…ReplicasMissing`, `…HighErrorRate`, `…CriticalErrorRate`, `…I8HotPathLatency`, `…HighLatency`, `…CriticalLatency` |
| Inbound events | `IAMFutureLifecycleEventRejected` (EVT-15), `IAMConsumedEventSchemaViolation` (EVT-17), `IAMMalformedInboundMessage`, `IAMSignupProvisioningRejected` (warning — backstop dead-lettered a signup, rev 2.38), `IAMStaleLifecycleEventSkippedElevated` (EVT-14), `IAMUnknownEventType`, `IAMOrgMembershipConsumerDead` (`platform_messages_received_total` rate 0 per queue), `IAMOrgMembershipDLQBacklog` (`platform_dlq_depth > 0`), `IAMParkedTenantEventsStale` (warning — `iam_org_membership_parked_tenant_events_stale > 0` for 15 min, EVT-18, rev 2.41) |
| Outbox | `IAMOrgMembershipOutboxDeadLetters`, `IAMOrgMembershipOutboxOrderingBlocked` (`platform_outbox_ordering_blocked_events > 0` for 15m), `IAMOrgMembershipOutboxBacklog` (`platform_outbox_oldest_pending_age_seconds > 300`) |
| Database | `IAMOrgMembershipDBPoolSaturated` (acquired / max connections), `IAMOrgMembershipDBAcquireErrors` (critical), `IAMOrgMembershipDBRetriesExhausted` (`platform_db_transaction_retries_exhausted_total`) |
| Data integrity / business | `IAMOrgMembershipTenantHeaderPathMismatch` (info, IAPI-6), `IAMCrossTenantRLSViolation`, `IAMTenantOwnerless`, `IAMRealmSyncPendingSustained`, `IAMPendingInvitationsStale`, `IAMSessionRevokeFailedSustained` (AUTH-8) |

The rev 2.17 additions — `OutboxOrderingBlocked`, `OutboxBacklog`, `DLQBacklog`, `DBPoolSaturated`, `DBAcquireErrors`, `DBRetriesExhausted` — and the HTTP SLIs in `slo-rules.yml`/`prometheusrule.yaml` read registry metrics still at status `proposed`, so they carry the label `metric_status: proposed`. `slo-rules.yml` carries `IAMSLO1_I8LatencyFastBurn`/`SlowBurn`, `IAMSLO2_WriteErrorRateFastBurn`, `IAMSLO3_ReconcilerMarkersElevated` and `IAMSLO1b_CacheHitRateLow`; the SLO-3 lifecycle-lag signal (`iam_org_membership_lifecycle_event_lag_seconds`) and the `iam_org_membership_dependency_call_failures_total`, `delegate_removal_blocked`, `seat_limit_reached` and `public_tenant_resolve` series below are not referenced by any rule or dashboard yet.

**Alerting policy (intent; the rows not listed above are not yet codified as rules):** `iam_org_membership_tenant_ownerless > 0` → page `platform_operator` (§16 A39/TM-12); `iam_org_membership_consumed_event_rejected_total{reason="future_time_clamp"}` rate > 0 → page (producer clock skew, EVT-15); `IAMConsumedEventSchemaViolation` — `sum by (event_type) (rate(iam_org_membership_consumed_event_rejected_total{reason="schema_violation"}[5m])) > 0` for 5m → page (producer contract break or stale local `asyncapi.yaml`, EVT-17); `iam_org_membership_lifecycle_event_lag_seconds > 30` sustained → page (SLO-3 drift, §16 A42); `iam_org_membership_realm_sync_pending > 0` sustained (or any un-applied `local_accounts_enabled` **disable**) → page (§16 A58/T-15); a sustained `iam_auth_session_revoke_failed_total` rate → page (fast privilege-cutoff degraded, AUTH-8); **a sustained `iam_org_membership_dependency_call_failures_total{target_service="catalog", reason="fallback_served"}` rate → warn** (Catalog degraded; `planDefaults`/department checks are serving stale last-known-good — correctness holds, freshness doesn't); **`iam_org_membership_dependency_call_failures_total{target_service="group_mapping"}` sustained, or `reason="http_5xx"` above 5/min → warn** (JIT resolution failing open, §8.5 — there is no separate `iam_group_mapping_resolution_errors_total`); **`iam_org_membership_dependency_call_failures_total{target_service="delegation"}` sustained → warn** (dept-scope removal precision degraded to tenant-wide, §8.8.4 — still correct); a sustained rise in `iam_org_membership_delegate_removal_blocked_total` without matching resolutions → warn (UX/Workflow friction); a spike in `iam_org_membership_seat_limit_reached_total` for one tenant → informational note to the account's CSM/Billing contact (SEAT-1 blocked an add; prepaid model, no overage possible — CD-54); a sustained high share of `result="not_found"` in `iam_org_membership_public_tenant_resolve_total` → informational note (likely tenant-enumeration probing — PUB-1's actual throttling and CAPTCHA gate are enforced at the gateway, PUBRES-3, not by this service). Every rule queries the Tier-3 predecessor, never the Tier-1 `platform_dependency_request_seconds`/`platform_duplicate_messages_total` candidates directly — those remain Status: Proposed (`registry.go`) until ratified, enforced by `.github/scripts/metrics-registry-lint.sh` in CI.

**Metric naming / cardinality posture (§16 A50/A48).** This service emits metrics per the IAM Platform Observability Standard's three-tier hierarchy (`platform_*`/`iam_*`/`iam_org_membership_*` — see above), enforced in CI by `.github/scripts/check-metric-naming.sh` (no `prometheus.New*`; `registerShared` builds only registry names, `registerServiceMetrics` only Tier-3 names) and by `.github/scripts/metricslint.sh` (`make metrics-lint` — platform-gincommon's `metricslint` over a real `/metrics` scrape, the alert/dashboard refs, and drift of the generated `docs/observability/metric-registry.md`). A metric unique to this service's own business logic is named `iam_org_membership_<metric>`, disambiguating it from any equivalently-shaped metric another IAM service might emit without relying on a label; a metric representing a concept common across IAM-domain services (RLS violations, session revocation, lifecycle-event bookkeeping) stays generic (`iam_<metric>`); a metric common across every domain (message lifecycle, cross-service dependency calls) stays fully generic (`platform_<metric>`); all three tiers carry the same `domain`/`service`/`environment` const labels. No metric carries `tenant_id` or any other unbounded or user-supplied label (`event_type` values are bounded by the library — `unknown` when empty, `__oversized__` past 128 bytes); should a `tenant_id` label ever be added, the revisit threshold (drop it from the highest-churn counters past ~10k tenants, HLD §14.5) applies.

**Registry ratification (§16 A50, rules 11/12).** Two Tier-1 candidates (`platform_dependency_request_seconds`, `platform_duplicate_messages_total`) are shadow-emitted alongside a Tier-3 predecessor (the former `platform_dependency_errors_total` submission was withdrawn, rev 2.16) — `PlatformRegistry` (`internal/adapter/outbound/metrics/registry.go`) carries each candidate's full ratification packet (semantic definition, label vocabulary, cardinality justification, aggregation expectations) at `Status: StatusProposed`. `.github/scripts/metrics-registry-lint.sh` (CI) fails if a Proposed candidate is ever referenced inside a live `expr:` in `deploy/monitoring/app-alerts.yml`, `deploy/monitoring/slo-rules.yml`, or `deploy/helm/templates/prometheusrule.yaml` — only its Tier-3 predecessor may source a rule until the entry's `Status` flips to `StatusCanonical` following real governance approval, at which point the standard's Backward Compatibility migration order applies (dashboards → alerts → recording rules → SLOs → HPA → deprecate the Tier-3 predecessor → remove after sunset). Mirrors `iam-realm-provisioner`'s own `registry.go`/lint-script pair.

### 11.3 OpenTelemetry tracing

`platform-gincommon.InitTracingWithConfig` (service, build version, `domain`, resolved environment — rev 2.15) + `gincommon.NewSpanTracer` on `pgcommon.Config.Tracer` for both pools (rev 2.16 — replaced a hand-written equivalent). Outbound calls also forward the inbound `x-request-id` (`httpx` transport, `requestctx.WithRequestID`). Consumed events get an internal `consumer.<type>` span under platform-events' `sqs.receive` span, linked to the originating request through the envelope's `trace_id`/`correlation_id`. Cross-service calls appear as `otelhttp` client spans (and their `db.query` siblings) under the inbound request's server span — e.g. I-10's Group-Mapping `group-resolution` call, and §8.8 removal's Workflow `delegate-impact` and (on the dept-scoped path) Delegation `dept-delegate` calls. The service starts no named business spans of its own beyond the consumer span (the "jit.resolve"/"membership.remove" spans an earlier revision described do not exist in code). W3C `traceparent` is propagated to every downstream via each of the six outbound clients' shared `httpx.NewClient(timeout)` transport (`otelhttp.NewTransport`) — **not** a per-package `propagateTraceparent` helper, and **not** `gincommon.PropagateHeaders` either (corrected rev 2.5 — see §3.1). *(The monolith's "delegation.create" span moved to the Delegation Service.)*

### 11.4 Structured logs

Zap-backed (platform-gincommon logger; `LOG_LEVEL`, `LOG_SAMPLING`; `loggerEnv` maps `APP_ENV=test` onto development output). Slow queries (> `PG_SLOW_QUERY_THRESHOLD`, 200 ms) are logged at WARN by pgcommon through `Config.Logger`. RLS violations are recorded (1% sampled) in `rls_violation_log`, not the application log, and surface as `iam_rls_violations_total`. Unhandled errors that reach `HandleError`'s 500 branch are logged at ERROR (`unhandled 500 error`, with the error type).

Named §8.8 / TM-12 log events actually emitted today:

| Log event | Emitted when |
|---|---|
| `delegate_suspend_impact — advisory fired on P-7` (INFO) | P-7 suspension of a user who is a delegate on active workflows (§8.8.5, WFI-13) — advisory; carries `active_workflows`. A Workflow outage on this path logs a WARN (`WFI-13 delegate-impact advisory: workflow-service unavailable — suspend still committed`) |
| `tenant_header_path_mismatch` (WARN) | An `/internal/tenants/:id/*` request's `x-tenant-id` differs from the path tenant (IAPI-6). Fields: `route`, `method`, `request_id`, `caller_user_id`, `caller_roles`, `path_tenant_id`, `header_tenant_id`, `action` (`overridden`\|`rejected`) |
| `tenant_ownerless_escalation` (ERROR) | The I-5 cascade sets `ownerless_since` (§16 A39, TM-12) |

The `delegate_removal_blocked`, `delegate_reassigned`/`delegate_workflows_cancelled` and `tenant_owner_reassigned` log events an earlier revision listed are **not emitted** under those names; the blocks and resolutions are observable through `iam_org_membership_delegate_removal_blocked_total{scope}` and `iam_org_membership_delegate_reassignment_total{action}` (§11.2) and the request access log.

*(Delegation create/cancel INFO logs moved to the Delegation Service.)*

---

## 12. Configuration

**This table reflects the real variable names, the defaults applied in code, and the values `.env-example` (local) and `deploy/helm/values.yaml` (`env:` / `secretValues:`) set** — verified against the code 2026-10-03 (rev 2.18). Where the code default and the shipped value differ, both are given.

| Variable | Default | Description |
|---|---|---|
| `APP_NAME` | `iam-org-membership` | The service name on every metric, span and log line (passed explicitly as `ServiceName`); the one source — `OTEL_SERVICE_NAME` is not set (rev 2.17) |
| `APP_ENV` (fallback `ENVIRONMENT`) | `dev` (Helm `prod`) | One resolved environment (`resolveAppEnv`, trimmed and lowercased; must be local\|dev\|test\|staging\|prod), passed explicitly to metrics, tracing and logging (rev 2.15); dev-like values relax `validateRequiredEnv` |
| `OBSERVABILITY_DOMAIN` | `iam` | Set in `.env-example`/Helm for the libraries; the binaries pass `Domain = "iam"` explicitly, so it is only gincommon's fallback |
| `BUILD_VERSION` | `buildVersion` ldflag (`make build` / Docker) | Version on `platform_build_info` and spans |
| `APP_PORT` / `METRICS_PORT` | `8080` / `9090` | API listener / dedicated `/metrics` listener (`gincommon.MetricsHandler`) |
| `RUN_MIGRATIONS` | `true` (Helm: `false` while `migrations.job.enabled`) | cmd/server migrates at startup only when unset or true; in Kubernetes the `cmd/migrate` pre-install/pre-upgrade hook Job owns the schema (rev 2.17) |
| `MIGRATE_TIMEOUT` | `10m` (Helm `migrations.job.timeout`) | cmd/migrate's whole-run bound, advisory-lock wait included; kept below the Job's `activeDeadlineSeconds` (900) |
| `DATABASE_URL` | (empty; DSN built from `PG_*` if unset) | PostgreSQL DSN for `org_membership`, via `pgcommon.ConfigFromEnv()`. Required (or `PG_HOST`+`PG_USER`+`PG_PASSWORD`) |
| `PG_HOST` / `PG_PORT` / `PG_USER` / `PG_PASSWORD` / `PG_DBNAME` / `PG_SSLMODE` | `.env-example`: `localhost` / `5533` / `org_membership_app` / `devpassword` / `org_membership` / `disable`; Helm: `5432`, `require` | DSN components read by `pgcommon.ConfigFromEnv()` when `DATABASE_URL` is unset — **no fallback database name**: leaving `PG_USER`/`PG_DBNAME` both unset yields an empty DSN by design (fail-fast) |
| `PG_MAX_CONNS` / `PG_MIN_CONNS` | `20` / `0` | Pool sizing. The `sysPool` (always PgBouncer mode) defaults to 0 min conns unless `PG_MIN_CONNS` is set |
| `PG_SLOW_QUERY_THRESHOLD` | `200ms` | pgcommon slow-query log threshold |
| `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` | `5s` / `2s` | pgcommon `Config.StatementTimeout` / `LockTimeout`, applied per transaction on both pools — never a DSN startup option; not applied to migrations (rev 2.16/2.17) |
| `PG_BOUNCER_MODE` | `true` | On in every shipped config (`.env-example`, Helm) |
| `MIGRATION_DATABASE_URL` | (falls back to the app DSN) | Direct Postgres DSN for migrations, bypassing PgBouncer (CONFIG-2). Required at startup whenever `PG_BOUNCER_MODE=true` (rev 2.15); the only DSN the migrate Job receives |
| `SYSTEM_DATABASE_URL` | (empty; falls back to the app DSN, with a warning) | BYPASSRLS pool for reconciler jobs, cross-tenant exporters, I-16 and PUB-1 (RLS-4). Required outside dev/local/test — unset, cross-tenant queries silently RLS-filter to zero rows |
| `VALKEY_URL` | `localhost:6379` in code; `localhost:6380` in `.env-example` | Valkey endpoint. Required in every environment by `validateRequiredEnv`; in staging/prod it must be `rediss://`. **There is no `VALKEY_TIMEOUT_MS`** |
| `SNS_TOPIC_MEMBERSHIP_ARN` / `SNS_TOPIC_TENANT_ARN` | (required outside dev) | SNS ARNs for `iam.membership.events` / `iam.tenant.events`; unset → `NoopPublisher` on that lane (dev) |
| `SQS_TENANT_ORGM_QUEUE_URL` / `SQS_BILLING_ORGM_QUEUE_URL` | (empty → that consumer is not started) | `tenant-orgm-q` / `billing-orgm-q` URLs |
| `SQS_CATALOG_ORGM_QUEUE_URL` | required in staging/prod; optional in dev | `catalog-orgm-q` URL — the `CatalogConsumer` (`DepartmentCatalogChanged`, `PlanCatalogChanged`). Unset in staging/prod fails startup (rev 2.39); unset in dev leaves catalog caches TTL-only. Queue and subscription are SRE/platform Terraform. (`SQS_CATALOG_ORGM_PLANS_QUEUE_URL` was removed in rev 2.39.) |
| `SQS_TENANT_ORGM_CONCURRENCY` / `SQS_BILLING_ORGM_CONCURRENCY` / `SQS_CATALOG_ORGM_CONCURRENCY` | `4` / `2` / `2` | Per-queue handler concurrency (not set in `.env-example`/Helm) |
| `SQS_MAX_RECEIVE_COUNT` | `4` | Receive count at which platform-events forwards a message to its DLQ; must stay below the RedrivePolicy's `maxReceiveCount` (5) |
| `SQS_DRAIN_TIMEOUT` / `SQS_HANDLER_TIMEOUT` / `SQS_QUEUE_DEPTH_INTERVAL` | `15s` / `20s` / `60s` | Consumer drain at shutdown / bound on one handler call, below the 30s visibility timeout (rev 2.16) / `platform_queue_depth`·`platform_dlq_depth` sampling interval (rev 2.17) |
| `AWS_REGION` | `ap-south-1` | Shared across SNS/SQS/Glue clients |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_ENDPOINT_URL` | (dev: floci creds / `http://localhost:4567`) | AWS SDK credentials/endpoint override for local dev; in-cluster the pod's IRSA role is used |
| `GLUE_REGISTRY_MEMBERSHIP_NAME` / `GLUE_REGISTRY_TENANT_NAME` | (empty → `NoopCodec`, plain JSON on that topic) | `iam-membership-events` / `iam-tenant-events` registry names. When set, each produced schema's version UUID is resolved once at startup via `glue:GetSchemaByDefinition` (§7.3.1) — an unregistered definition fails startup |
| `GLUE_REGISTRY_MEMBERSHIP_ARN` / `GLUE_REGISTRY_TENANT_ARN` | — | Declared in `.env-example`, `docker-compose.yml` and Helm `secretValues`, but **not read by any binary** (the codec addresses registries by name) |
| `SCHEMA_GOV_IMAGE` | `ghcr.io/bcbp-solutions-fzc-llc/platform-schemagov:0.4` | Local `make` targets only, not read by the running service |
| `OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_EXPORTER_OTLP_INSECURE` | `localhost:4317` / `true` (dev); collector / `false` (Helm) | OTLP/gRPC trace export, read by platform-gincommon. An empty value is treated as unset and falls back to `localhost:4317` — in v1.5.0 no value disables export |
| `OTEL_TRACES_SAMPLER_RATIO` | `0.1` (Helm) / `1.0` (dev) | Head sampling ratio in [0,1] |
| `OTEL_PROPAGATOR_BAGGAGE` / `OTEL_TRACES_IGNORE_REMOTE_PARENT_SAMPLED` | `false` / `false` | W3C baggage propagation; whether a sampled remote parent is re-sampled (true only on edge services) |
| `LOG_LEVEL` / `LOG_SAMPLING` | `info` (Helm) / `debug` (dev); `false` | platform-gincommon logger level and zap sampling, all three binaries (the migrate Job gets them too; rev 2.17) |
| `OUTBOX_POLL_INTERVAL` | `500ms` | Go duration string, **not** a bare millisecond integer |
| `OUTBOX_BATCH_SIZE` | `50` | — |
| `OUTBOX_MAX_ATTEMPTS` | `5` | Outbox dead-letter threshold (EVT-5) |
| `OUTBOX_DRAIN_TIMEOUT` | `30s` | Duration string |
| `OUTBOX_PUBLISH_CONCURRENCY` | `4` | — |
| `OUTBOX_PUBLISH_TIMEOUT` | `10s` | Duration string |
| `OUTBOX_STARTUP_JITTER` | `2s` | Duration string |
| `OUTBOX_CLAIM_LEASE_DURATION` | `10m` | Duration string |
| `PROCESSED_EVENTS_TTL_DAYS` | `8` | PE-1 retention (§4.2), used by `processed-events-prune` |
| `CACHE_TTL_SECONDS` | `300` | **Declared in `.env-example` but not read anywhere in code** — all `om:*` TTLs are hardcoded constants in the owning service file (e.g. `catalog_service.go`'s `catalogCacheTTL = 600s`). Either wire it up or remove the unused declaration |
| `WORKFLOW_SERVICE_BASE_URL` | (required in prod; staging warns) | Internal URL of Workflow Service (§8.8 `port.WorkflowClient`). Unset makes delegate-impact report zero workflows (fail-open), which is why production refuses to start without it |
| `WORKFLOW_TIMEOUT_MS` | `3000` | HTTP timeout — **not** `WORKFLOW_SERVICE_TIMEOUT_MS` |
| `REALM_PROVISIONER_BASE_URL` | (required in prod; staging warns) | Internal URL of the Realm Provisioner (§18.3) |
| `REALM_PROVISIONER_TIMEOUT_MS` | `3000` | HTTP timeout for Realm Provisioner calls |
| `CATALOG_ADMIN_BASE_URL` | (required in every environment) | Internal URL of the Catalog / Admin Config Service — source for `planDefaults` and the department catalog; not fail-open, so there is no local fallback |
| `CATALOG_ADMIN_TIMEOUT_MS` | `3000` | HTTP timeout for `GET /internal/plans` / `GET /internal/departments`. **There are no `CATALOG_*_CACHE_TTL_S`/`CATALOG_STALE_IF_ERROR_TTL_S` env vars** — the primary 600s and stale-fallback 24h TTLs are hardcoded in `catalog_service.go` |
| `GROUP_MAPPING_BASE_URL` | (empty; not startup-checked — every call then errors and JIT resolution fails open) | Internal URL of the Group-Mapping Service — I-10 JIT resolution (§8.5) |
| `GROUP_MAPPING_TIMEOUT_MS` | `300` | HTTP timeout; deliberately short since GM-I1's own p99 target is ≤50ms. **No `GROUP_MAPPING_CACHE_TTL_S`** — TTLs are hardcoded in `group_mapping_service.go` |
| `DELEGATION_BASE_URL` | (empty → startup warning; every removal degrades to tenant-wide scoping) | Internal URL of the Delegation Service — the §8.8.4 dept-scope check |
| `DELEGATION_TIMEOUT_MS` | `1000` | HTTP timeout (raised from 300, Appendix Fix 3); on an admin-initiated removal path, not a hot read; degrades to tenant-wide on failure. *(Corrected rev 2.18 — this row said 300.)* |
| `TOKEN_SERVICE_BASE_URL` | (empty → startup warning; the AUTH-9 check fails open) | Internal URL of the Token Service — `IsServiceAccount` (TS-5, AUTH-9/IB-3) on membership-create and role-grant; fails open |
| `TOKEN_SERVICE_TIMEOUT_MS` | `1000` | HTTP timeout for the service-account check |
| `AUDIT_LOG_BASE_URL` | (empty → delivery disabled; staging warns) | iam-audit-log AL-5 base URL for the platform-audit runner. Empty: entries still queue in `pending_audit_entries` (`PlatformAuditDeliveryDisabled`), nothing reaches Audit Log |
| `AUDIT_LOG_TIMEOUT` | `5s` | Go duration; per-delivery HTTP timeout (replaces `AUDIT_LOG_TIMEOUT_MS`, rev 2.50) |
| `AUDIT_SOURCE_SERVICE` | `iam-org-membership` | AL-5 `source_service`; must match the chart's `serviceAccount.name` and Audit Log's `internalCallerPrincipals` entry |
| `AUDIT_CALLER_DOMAIN` | `iam` | platform-audit caller domain. Other `AUDIT_*` keep the library defaults (platform-audit LLD §12) |
| `INVITATION_EXPIRY_DAYS` | `7` | `pending_invitations.expires_at` window (§16 A11, PI-5) — must equal Keycloak's invite action-token lifespan |
| `INVITE_REINVITE_COOLDOWN_MINUTES` | `60` in code; `15` in `.env-example` and Helm | Per-email re-invite cooldown (§16 A41, PI-11). The shipped configs set 15; an unset variable gets the code's 60. A value ≤ 0 is ignored (the default applies) — the cooldown cannot be disabled through this variable |
| `INVITE_MAX_PER_TENANT_PER_HOUR` | `200` in code; `60` in `.env-example` and Helm | Per-tenant invite ceiling (§16 A41, PI-12); same ≤ 0 → default behaviour |
| `INVITE_MAX_PER_ACTOR_PER_HOUR` | `10` | Per-actor invite ceiling (SECURITY-5), checked after the tenant ceiling; `429 invite_rate_limited`. In `.env-example`, not in Helm values |
| `BRANDING_S3_BUCKET` / `BRANDING_PRESIGN_EXPIRY_SECONDS` | (empty) / `300` | Tenant logo bucket (rev 2.73): P-36 presigns a PUT into `tenants/<tenant_id>/branding/`, P-37 HEADs and deletes there. Unset: P-36/P-37 answer `503 dependency_unavailable`, reads are unaffected, production refuses to start (staging warns). Presign TTL 30..900 s. Pod role: IAM `TenantLogoObjects` (`s3:PutObject`/`GetObject`/`DeleteObject` on `<bucket>/tenants/*/branding/*`) |
| `SUBSCRIPTION_GRACE_DAYS` | `30` | I-16's (§16 OQ-9/RP-C3) cancellation-to-suspension grace window — the threshold `ListSubscriptionLapses` filters `cancelled_at` against. O&M owns this value so RP's sweep never keeps its own copy. **CD-23 (TL decision 2026-10-15):** must equal RP's CANCELLED_GRACE_DAYS; do not change without a joint RP+Core release. Now in Helm values (added CD-23). Also sets P-1/P-35 `read_only_until` (`cancelled_at + SUBSCRIPTION_GRACE_DAYS`, rev 2.58). |
| `SHARED_TRIAL_REALM` | `trial` | Name of the shared Keycloak trial realm (rev 2.64). I-1 records it as `realm_id` for every new trial tenant, and the `TrialReactivated` consumer (live and parked replay, in `cmd/server` and `cmd/reconciler`) resets a tenant to it after an RP-4 revert, so PUB-1 names it. **Must equal Realm Provisioner's `SHARED_TRIAL_REALM`** in the same environment. Empty or whitespace means `trial`. The shard is not configured: it stays `shard-0`, since there is no shared shard setting. |
| `MAX_LIFECYCLE_EVENT_SKEW_SECONDS` | `300s` | Future-time clamp for the EVT-14 recency guard (§16 A40, EVT-15). Despite the name it is parsed as a **Go duration**: the shipped bare `300` does not parse and falls back to the 300s default, so a different value must be written with a unit (e.g. `600s`) |
| `DOCS_ENABLED` / `DOCS_AUTH_TOKEN` | `false` / (empty) | Gates the AsyncAPI/Swagger doc pages |
| `STRICT_TENANT_PATH_VALIDATION` | `false` (Helm `iam.strictTenantPathValidation`) | IAPI-6. `false`: an `/internal/tenants/:id/*` request whose `x-tenant-id` differs from the path tenant is served for the path tenant, logged and counted. `true`: rejected with `400 TENANT_MISMATCH` before the handler. Enable per environment only after `iam_org_membership_tenant_header_path_mismatch_total` has stayed at zero there |
| `PROMETHEUS_PUSHGATEWAY_URL` | (empty → no push) | Pushgateway for reconciler run metrics, grouped by `cronjob` (rev 2.16) |
| `RECONCILER_JOB` | — | Job name when `--job` is not passed (cmd/reconciler) |
| `RECONCILER_TIMEOUT` | `5m` | Whole-run deadline of one reconciler job |
| `RECONCILER_STATEMENT_TIMEOUT` | `2m` (`120s` in `.env-example`/Helm) | cmd/reconciler's per-transaction statement timeout for batch sweeps, replacing the inherited `PG_STATEMENT_TIMEOUT` on both of its pools (rev 2.17) |
| `RECONCILER_BATCH_LIMIT` | `500` | Rows per reconciler batch (also the prune batch size) |
| `TRIAL_GRACE_DAYS` | `15` | `trial-cleanup` grace after `trial_expired` before the hard delete (§15.3) |
| `OUTBOX_RETENTION_DAYS` | `8` | `outbox-prune` retention for published `outbox_events` rows |

**Removed:** `SEAT_OVERAGE_GRACE_DAYS` — retired with CD-54 (LLD rev 2.49); prepaid seats mean overage cannot occur; `seat-overage-reconcile` CronJob, `TenantSeatOverage*` events, and `membership-billing-q` are all removed (IAM-1/IAM-5). `DELEGATION_REVIEW_WINDOW_DAYS` — the delegation review window moved to the Delegation Service's `delegation_tenant_settings` (ADR-0008 §6.6); Core no longer reads it. `USER_PROFILE_SERVICE_BASE_URL`/`USER_PROFILE_TIMEOUT_MS` — removed with the deleted `userprofile` adapter (§16 OQ-5, resolved). `OTEL_SERVICE_NAME` (rev 2.17 — `APP_NAME` is the one source) and the `OTEL_TRACES_EXPORTER`/`OTEL_METRICS_EXPORTER`/`OTEL_LOGS_EXPORTER=none` lines (rev 2.17 — nothing read them) are gone from `.env-example`.

**Configuration invariants:**

| # | Invariant |
|---|-----------|
| CONFIG-1 | All infrastructure endpoints — including the six outbound client base URLs — are environment-supplied; no environment-specific value is compiled into the binary (only `BUILD_VERSION`). The same image runs everywhere. |
| CONFIG-2 | Migrations use `MIGRATION_DATABASE_URL` and bypass PgBouncer (DDL is incompatible with transaction pooling). |
| CONFIG-3 | A Valkey operation error or timeout is treated as a **cache miss** and falls through to Postgres (CACHE-9) — never an error surfaced to the caller. There is no dedicated `VALKEY_TIMEOUT_MS` env var; timeout behavior is governed by the go-redis/v9 client's own defaults and the request's context deadline. |
| CONFIG-4 | Outbox publisher behaviour is fully runtime-configurable via `OUTBOX_*` (Go duration strings, not bare integers); `OUTBOX_MAX_ATTEMPTS` is the DLQ threshold (EVT-5). |
| CONFIG-5 | Glue registry names map 1:1 to the SNS-topic ownership model — one registry per topic (§7.3, SCHEMA-7); an unset name falls back to `NoopCodec` on that topic. Consumers need no registry config (`events.GlueDecodeCodec` only strips the header), and DLQ routing needs no env var — each DLQ is resolved from its source queue's `RedrivePolicy` (IAM: `GetQueueAttributes` + `SendMessage` on the DLQs, already in `deploy/iam/policy.json`; `glue:GetSchemaByDefinition` on both registries likewise). |
| CONFIG-6 | **Each cross-service client has an independent timeout, and every one is sized so its worst case is off the I-8 read path.** Cache TTLs for `om:*` keys are hardcoded per owning service, not independently configurable per client. A misconfigured or slow dependency degrades an admin/login/removal write path (fall-through or defer), never the 15/30 ms hot read. |

---

## 13. Deployment and Scaling

### 13.1 Kubernetes resources

Identical Helm chart structure to `iam-user-profile`, plus the `<release>-migrate` hook Job (rev 2.17): `cmd/migrate` runs `MigrateSchema` once per release (pre-install/pre-upgrade, weight 0; the chart-managed Secret is a hook at weight -10 so `MIGRATION_DATABASE_URL` exists first), the Deployment runs with `RUN_MIGRATIONS=false`, and a failed migration fails the release instead of crash-looping 2–8 replicas contending for the advisory lock. `terminationGracePeriodSeconds = 75`: HTTP drain (≤ 30s) and every SQS consumer's Stop (≤ `SQS_DRAIN_TIMEOUT` 15s) run in parallel, then the outbox drain (30s) in parallel with the platform-audit runner's `Stop` (`auditStopTimeout` 10s, rev 2.50), then the exporter goroutines are cancelled, then both pools' `DrainAndClose` run in parallel on a fresh 10s budget (`poolDrainTimeout`; rev 2.16/2.17 — consumers used to stop one after another and the pools reused the spent HTTP context): max(30, 15) + 30 + 10 = 70s, a 5s buffer. The migrate Job (`deploy/helm/templates/migrate-job.yaml`; `backoffLimit` 1, `activeDeadlineSeconds` 900, `MIGRATE_TIMEOUT` 10m) runs `/migrate` with only `MIGRATION_DATABASE_URL`, `APP_ENV`, `LOG_LEVEL`/`LOG_SAMPLING`; its pod deliberately does **not** carry the chart's selectorLabels, so the Service, PDB and NetworkPolicy never select it. `RUN_MIGRATIONS` is rendered as `not migrations.job.enabled`, so disabling the Job falls back to migrate-at-startup. Reconciler CronJobs push their metrics to `PROMETHEUS_PUSHGATEWAY_URL` grouped by `cronjob`, under the server's `service="iam-org-membership"` identity, and publish with the same envelope `Source`. HPA: 2–8 replicas on CPU (`targetCPUUtilizationPercentage: 70`) + memory (`targetMemoryUtilizationPercentage: 75`), plus an optional RPS-per-replica metric (`targetRPSPerReplica: 500`; `platform_http_requests_per_second`, from `platform_http_requests_total`) gated behind a prometheus-adapter rule (`deploy/monitoring/prometheus-adapter-rule.yaml`) — no cache-hit-ratio metric feeds the HPA (no such metric is emitted, §11.2). PDB: `minAvailable: 1`.

**Exactly 8 CronJobs** (post-decomposition — the delegation CronJobs moved to the Delegation Service, the ACL cleanup to the Tender-ACL Service; `seat-overage-reconcile` retired under CD-54). Schedules below are taken from `deploy/helm/values.yaml`'s `cronjobs:` map (rendered by `templates/cronjobs.yaml`, each running the reconciler binary with `--job=<name>`), matched 1:1 to `cmd/reconciler/jobs/*.go`:

| CronJob | Schedule | Purpose |
|---|---|---|
| `invitation-expiry` | `*/5 * * * *` | Move `pending_invitations` past `expires_at` to `expired` + set `kc_cleanup_pending=true` (PI-5/PI-9), in one sysPool tx (`jobs.Context.SysTxRunner`) with one `invitation.expired` AL-5 entry per row (`RETURNING id, tenant_id, expires_at`; actor `iam_system` `…00a1`, `OccurredAt` = `expires_at`); candidates locked `FOR UPDATE SKIP LOCKED` and re-checked `status = 'pending'`, so a concurrent revoke/accept is never overwritten; evicts `om:seat_usage` |
| `invitation-kc-cleanup` | `*/10 * * * *` | Saga-compensation reconciler: delete never-activated Keycloak users off `kc_cleanup_pending` (PI-9) |
| `realm-config-sync` | `*/10 * * * *` | Realm-config reconciler (§16 A58, T-15): converge `local_accounts_enabled` etc. off `realm_sync_pending`; prioritises disables |
| `trial-cleanup` | `0 2 * * *` | Phase-2 DB executor (§15.3): per-tenant `TxRunner.RunInTx` loop — **hard-`DELETE`** each `trial_expired` tenant past the 15-day grace (`TRIAL_GRACE_DAYS`) via `HardDeleteTenant` (`ON DELETE CASCADE` wipes child tables), and emits `TenantMembershipsPurged` atomically in the same transaction so Delegation, Tender-ACL, and Group-Mapping can cascade-delete their own tenant-scoped rows (ADR-0008 §6.4). PAID-1: trial lifecycle terminates at `trial_expired` → hard delete, unlike the paid lifecycle's soft-delete-and-retain-for-audit at `offboarded` |
| `outbox-prune` | `0 3 * * *` | platform-events' `outbox.Runner.PrunePublished` (the library's own batched delete of published `outbox_events` older than `OUTBOX_RETENTION_DAYS`, 8 days), called in batches of `RECONCILER_BATCH_LIMIT` (500) until a batch comes back short (rev 2.16 — hand-rolled outbox SQL is CI-banned, `check-outbox-access.sh`) |
| `processed-events-prune` | `0 4 * * *` | `InboxRepository.Prune` → `inbox.Store.Prune` per consumer: `processed_events` rows older than `PROCESSED_EVENTS_TTL_DAYS` (8), batched until empty |
| `parked-events-replay` | `*/5 * * * *` | EVT-18 backstop (rev 2.41): `ReconcilerStore.ListTenantsWithParkedEvents` (sysPool — tenants with parked events **and** a `tenants` row) then the consumer's `ReplayParkedSweep` per tenant on the app pool. Replays what I-1's own replay missed (crash after commit, failed replay); events for a tenant with no row stay parked. Has no Catalog client, so a parked `TrialReactivated` fails here and waits for I-1 |
| `trial-ledger-prune` | `30 4 * * *` | CR-4 retention: deletes `trial_signup_ledger` rows older than `TRIAL_LEDGER_RETENTION_DAYS` (default 730), in batches, so the email HMAC is not kept forever (GDPR storage limitation); a pruned email can start a new trial |

`quota-reset` / `quota-utilization-metrics` remain removed (§16 A26). `delegation-expiry`, `delegation-review`, `delegation-cleanup` (Delegation Service) and `acl-cleanup` (Tender-ACL Service) are **not** in Core. **`seat-overage-reconcile` is retired (CD-54, LLD rev 2.49)** — prepaid seats mean overage cannot occur; the job, its schema, and `SEAT_OVERAGE_GRACE_DAYS` env var are all removed (IAM-1/IAM-5). **No `rls-violation-prune` or `invitation-cleanup` CronJob exists** — `rls_violation_log` and hard-deletion of terminal `pending_invitations` currently have no automated pruning mechanism in code; see §15.7 for the retention-claim correction.

| Resource | Request | Limit |
|---|---|---|
| CPU | 100m | 500m |
| Memory | 256Mi | 512Mi |

### 13.3 Migration safety

Rolling deploy (HPA 2–8 replicas). Migrations run once per release in the `cmd/migrate` hook Job before the new replicas start (§13.1); pgcommon's `migrate.Runner` waits at most its default `lock_timeout=30s` for the migration advisory lock, inside `MIGRATE_TIMEOUT`. Additive changes are zero-downtime. `UNIQUE` additions use `CREATE UNIQUE INDEX CONCURRENTLY` + `ALTER TABLE … ADD CONSTRAINT … USING INDEX` in separate releases. The decomposition's own table-drop migrations (originally `000013`–`000016`, now folded into the single `000000_initial_schema` migration) are covered in §19.

---

## 14. Testing Strategy

### 14.1 Unit tests

Domain logic (`domain/`, `service/`): seat-cap arithmetic (SEAT-1), idempotency key generation, group-resolution application (mapping the Group-Mapping response onto `dept_memberships`/`tenant_roles`). `testify/mock` for port interfaces, including the new `CatalogAdminClient` (and the narrower domain-typed `DepartmentCatalogReader`/`PlanCatalogReader` interfaces that consuming services actually depend on), `GroupMappingClient`, and `DelegationCheckClient` ports.

**§8.8 delegate-impact gate (retained; delegation rows now live in the Delegation Service):**

- `MembershipService.RemoveUser` with `WorkflowClient.GetDelegateImpact` mocked `active_workflows: 0` → proceeds to the cascade; **emits `MembershipRevoked`** (asserted in the outbox), no `ErrWorkflowResolutionRequired`, and — crucially — **no delegation-row write is attempted** (Core has no `delegations` table; the Delegation Service ends rows asynchronously off `MembershipRevoked`).
- `RemoveUser` with `GetDelegateImpact` mocked `active_workflows: 12` → returns `ErrWorkflowResolutionRequired{...}`; no repository/outbox mock is called (WFI-3, `AssertNotCalled`).
- `ResolveRemoval` with `action=replace_delegate`: replacement not active/not same-tenant → `ErrInvalidReplacement` **before** `WorkflowClient.ReassignDelegate` (WFI-5).
- `RemovalResolution` with `action=stop_workflows`: `CancelByDelegate` success → returns `nil` (`204`) — **no re-check, no cascade, no `MembershipRevoked` in this call** (§8.8.3, WFI-6 is a documented non-implementation). `CancelByDelegate` failure → `ErrWorkflowServiceUnavailable`. The cascade only happens later, on a separately-submitted `RemoveUser` (P-8) call that now passes the pre-check.
- **§8.8.4 dept-scope** — `MembershipService` dept-demotion/removal (P-10 decrease / P-11) calls `DelegationCheckClient.DeptDelegate` for the `(tenant, user, dept)`; mock it returning a match + `GetDelegateImpact` `>0` → `ErrWorkflowResolutionRequired`; mock `DelegationCheckClient` to **error** → asserts the gate degrades to a tenant-wide `GetDelegateImpact` (not a hard failure), per ADR-0008 §6.4. A level **increase** consults neither client (`AssertNotCalled`, WFI-12).

**§8.8.5 suspension advisory:** unchanged from the monolith — P-7 suspend of a delegate commits, `200` carries `delegate_impact`, no `409`; a `GetDelegateImpact` 5xx still commits (fail-open, WFI-13); reactivate never calls Workflow.

**§16 A10 seat-cap enforcement / §16 A11 invitation flow:** unchanged from the monolith (SEAT-1 boundary, pending-counts-toward-cap, invite→accept materialisation with no `member` row written, revoke/expiry KC-cleanup, throttle guards). These tables (`tenant_memberships`, `pending_invitations`) all stay in Core.

**Cross-service client application:**

- I-10 group-resolution: mock `GroupMappingClient.Resolve` returning a `(dept, role, tenant-role)` set → assert Core applies it in one `RunInTx` (`dept_memberships` upserts + `tenant_roles` inserts) and emits the same `DepartmentMembershipGranted`/`TenantRoleGranted` events as the monolith; a resolution cache hit (`om:grm`/`om:gdm`/`om:gtrm`) skips the client call.
- Effective feature flags: mock `PlanCatalogReader.Plans` (`om:plans`) → assert `effective = planDefaults(plan) ⊕ tenants.feature_flags` with override-winning-per-key; a Catalog error with a warm `om:plans` serves from cache; with a cold cache serves last-known-good (§9.3).

**Event pipeline (rev 2.12):**

- `internal/adapter/inbound/sqspipeline/dlq_test.go` — through a real platform-events consumer: EVT-15 poison pill and schema violation forward the original message (body + attributes) via `DLQPublisher.SendToDLQ` and ack; a malformed body is forwarded, not dropped; a failed send leaves the message on the queue; no source message → original error; other outcomes pass through untouched; `requireDLQ` (resolved / missing RedrivePolicy fatal / transient warn); max-receive default stays below the redrive count; `buildSQSConsumer` decodes a Glue-encoded upstream payload.
- `internal/adapter/inbound/sqspipeline/inbound_schema_test.go` — valid / open-schema-extra-fields payloads reach `Handle`; violations are rejected before it; unknown type passes through for `ackUnknown`; handler errors propagate unchanged; end-to-end `inboundHandler` sends a violation to the DLQ; `TenantRealmReady` matches Realm Provisioner's producer shape.
- `test/integration/pipeline_dlq_test.go` — the production pipeline (`sqspipeline.NewConsumer` + `Handler` + a real `DLQPublisher`) against floci: an EVT-15 poison pill is forwarded on its first delivery (`DLQReason=future_time_clamp`), a transient failure is forwarded at the 4th receive, before the RedrivePolicy's 5 (rev 2.17).
- `eventbus/validating_codec_test.go` — `Validate` wraps `ErrNoSchema` for unknown types and enforces consumed schemas.
- `eventbus/glue_codec_test.go` — startup sends the registered definition; non-`AVAILABLE` version and missing embedded file fail startup; `events.GlueDecodeCodec` strips the header and its `Encode` always fails; `TestRegisteredDefinition_MatchesSchemaGov` pins `registeredDefinition` byte-for-byte against real Python `json.dumps(…, separators=(",", ":"))` over all 28 embedded schemas (plus an `asciiEscape` ↔ `ensure_ascii` parity test).

### 14.2 Integration tests (testcontainers-go)

Two build-tagged (`integration`) suites, each on real containers via `testcontainers-go` (Docker required; `-short` skips): `test/postgres` (`make test-postgres` — real PostgreSQL + Valkey, the full migration set `000000`–`000002` applied through `pgadapter.RunMigrations`, RLS cases, repositories, services, consumers, reconcilers; shared seeding in `test/dbseed`) and `test/integration` (`make test-integration` — cross-layer, with SNS/SQS/Glue on floci). `test/e2e` (`e2e` tag, `make test-e2e`) runs separately. Cover:

- RLS fail-closed (missing GUC → 0 rows; cross-tenant write → policy violation; malformed GUC → 0 rows).
- Operator-route defense-in-depth (§16 C1, AUTH-7): an `/api/v1/operator/*` request without `platform_operator` in `rc.Roles` → `403 insufficient_role` before DB access (AUTH-6), including when `platform_operator` is present only in a client-supplied `x-tenant-roles` header. Applies to the two retained operator routes (O-4, O-7).
- `tenants` table RLS: single-row visibility. `touch_row` trigger fires only on real changes. `ON CONFLICT DO UPDATE` for JIT membership. `processed_events` dedup. Optimistic lock stale `record_version` → `ErrConflict`.
- Projection recency guard (§16 A33/EVT-14) and future-time clamp / poison-pill guard (§16 A40/EVT-15): unchanged.
- Tenant-state relay (§16 A61/EVT-16): unchanged.
- **Glue version resolution by definition (rev 2.12, `test/integration/glue_codec_test.go`, floci Glue):** register v1, then a BACKWARD-compatible v2 of the same schema → a codec built from the v1 embedded file still stamps v1's UUID (never latest); every produced schema resolves; an unregistered definition fails startup.
- I-13 ineligible assignee is `422 assignee_ineligible`, not `409`; non-`tender_admin` → `403`; eligible → `200 {eligible:true}` + one `TenderAssigneeOverridden`, nothing persisted (OVR-1). (I-13 stays in Core — it is not one of the extractions.)
- **Composite membership FK (§16 A28):** `dept_memberships` whose `tenant_membership_id` exists but whose `(tenant_id, user_id)` differs from that membership's own → rejected by `fk_dm_tenant_membership` even with RLS satisfied. *(The monolith's second FK on this table, `fk_dm_department → departments`, is gone with the Catalog split — dept validity is now the `om:departments` app-level check, ADR-0007 §4; add a test that an unknown `department_id` is rejected by that check rather than a DB FK — noted discrepancy: ADR-0007 §9's FK-loss list omits `fk_dm_department`.)*
- **`tenant_roles` composite FK (§16 A31):** unchanged — `fk_tnr_tenant_membership` (TR-8) rejects a grant whose `(tenant_id, user_id)` disagrees with the referenced membership.
- **`dept_memberships.granted_by` (§16 A32(e)/DM-5):** P-10 persists the admin's `sub`; JIT (§8.5) / acceptance (§8.10) persist the `iam-system` principal; never consulted in authz (audit-only).
- **I-8 four-table contract (new):** seed a membership with elevated roles and dept memberships; assert `GET /internal/users/:id/memberships` returns the four-table projection and contains **no `active_delegations[]` key** at all (regression guard for ADR-0008 Option C); assert the underlying query plans four joins, not five.
- **I-15 membership-existence (new):** an active member → `{active:true, tenant_membership_id:<uuid>}`; a soft-deleted/left member → `{active:false, tenant_membership_id:null}`; a non-member → `{active:false, ...}`; RLS-scoped so a caller for tenant A cannot probe tenant B.
- **Last-owner escalation (§16 A39/TM-12), active-session revocation (§16 A46/AUTH-8), realm-config reconcile (§16 A58/T-15), removal soft-deletes `tenant_roles` (§16 A45/TR-9), last-owner concurrency serialization (§16 A44/TM-13), O-7 recovery:** all unchanged from the monolith — these exercise only retained tables. In the removal test (TR-9), additionally assert exactly one `MembershipRevoked` is emitted (the signal the Delegation/Tender-ACL services now consume to run their own async cascades) and that **no** delegation/ACL row is touched in Core's transaction.
- *(Removed: the monolith's `plans`-catalog FK test, the `tender_acl_entries` composite-FK test, and the `delegations` two-sided composite-FK test — those tables no longer exist in Core's DB; the equivalent tests live in the Catalog / Tender-ACL / Delegation service suites.)*

### 14.3 Contract tests

- `port.WorkflowClient` (§8.8.1): verify `GetDelegateImpact` / `ReassignDelegate` / `CancelByDelegate` shapes and the `5xx`/timeout → `workflow_service_unavailable` mapping (WFI-8).
- `port.RealmProvisionerClient` (§16 A11/§18.3): verify `CreateInvitedUser` / `DeleteUser` / `PatchRealmConfig` / `RevokeUserSessions` / `ResetMFA` shapes and the invite-time / MFA-reset-time `realm_provisioner_unavailable` mapping (`ResetMFA` fail-closed, §16 OQ-8/F6).
- **`port.CatalogAdminClient` (new):** verify `GET /internal/plans` / `GET /internal/departments` request/response shapes against the Catalog Service's internal API, and the `5xx`/timeout → last-known-good / `catalog_unavailable` behaviour.
- **`port.GroupMappingClient` (new):** verify `POST /internal/tenants/:id/group-resolution` shape and the `5xx`/timeout → login-JIT-deferred behaviour.
- **`port.DelegationCheckClient` (new):** verify `GET /internal/delegations/dept-delegate` shape and the `5xx`/timeout → degrade-to-tenant-wide behaviour.

### 14.4 E2E / smoke tests

Full-stack staging: tenant provisioning → member add → dept assign (JIT via a real Group-Mapping Service) → validate `iam.membership.events` within 5 s p99. Extended path: provision at `licensed_seats=1`, second invite → `409 seat_limit_reached` against a real Billing-event-driven `licensed_seats`; then a tenant removal against a real Workflow Service reporting an active workflow → `409 workflow_resolution_required` → `POST .../removal-resolution {stop_workflows}` unblocks (`204`, no removal yet, §8.8.3) → **the same `DELETE` (P-8) is resubmitted**, now passing the pre-check → removal completes and a `MembershipRevoked` appears on `iam.membership.events`, and (cross-service) the Delegation Service ends the affected rows and emits `DelegationEnded{delegate_removed}` on `iam.delegation.events` within the same 5 s bar.

### 14.5 RLS test cases (canonical)

```sql
-- Case 1: Missing GUC → 0 rows
RESET app.tenant_id;
SELECT count(*) FROM tenant_memberships;  -- expect: 0

-- Case 2: Cross-tenant write rejected
SET LOCAL app.tenant_id = 'aaaaaaaa-...';
INSERT INTO tenant_memberships (tenant_id, user_id)
VALUES ('bbbbbbbb-...', gen_random_uuid());  -- expect: ERROR

-- Case 3: tenants table — single-row visibility
SET LOCAL app.tenant_id = 'aaaaaaaa-...';
SELECT count(*) FROM tenants;  -- expect: 1

-- Case 4: dept_memberships write with wrong tenant rejected
SET LOCAL app.tenant_id = 'aaaaaaaa-...';
INSERT INTO dept_memberships (tenant_id, user_id, department_id, role_level)
VALUES ('bbbbbbbb-...', gen_random_uuid(), gen_random_uuid(), 'preparator');  -- expect: ERROR
```

Case 4 replaces the monolith's `delegations` cross-tenant-write case (that table moved to the Delegation Service, whose own RLS suite carries the equivalent); it exercises the same fail-closed property over a retained tenant-scoped table.

**Case 5 — no cross-tenant GUC leak across a pooled connection (§16 A47, RLS-6).** Unchanged. Run against a pool pinned to a single backend (MaxConns=1, or a testcontainer PgBouncer in transaction mode):

```
1. As tenant A: RunInTx { set app.tenant_id=A (is_local); INSERT a tenant_memberships row for A } → COMMIT
2. As tenant B: RunInTx { set app.tenant_id=B (is_local); SELECT count(*) FROM tenant_memberships } → assert ONLY B's rows
3. As tenant B, WITHOUT any GUC set: SELECT count(*) FROM tenant_memberships → assert 0 (RLS-2 fail-closed)
4. As B, UPDATE A's row by id → assert 0 rows affected (WITH CHECK / USING excludes it)
```

Step 3 is decisive: a mis-written non-transactional read must fail closed (0 rows), never inherit A's stale session GUC. CI also greps for a non-`LOCAL` `SET app.tenant_id` as a forbidden pattern (RLS-6).

### 14.6 Coverage and test targets

`make test` runs unit + postgres + integration in parallel; `make test-ci` runs the same with `-race` and merged statement coverage over `./internal/...` and `./pkg/...` (`-coverpkg`), gated at **95%** by `.github/scripts/coverage-gate.sh` (`COVERAGE_THRESHOLD`). The last `make test-ci` run (2026-12-26) reported **99.9%** merged coverage. White-box package tests only run if their package is listed in the Makefile's `TEST_INTERNAL_PKGS` (which includes `internal/adapter/inbound/sqspipeline`, `internal/core/port` and `internal/adapter/outbound/httpx`); a package missing from that list is instrumented by `-coverpkg` but its own tests never execute. `make test-smoke` is the CI-only Docker image gate (size ≤ 200MB + startup check), not a functional test.

---

## 15. GDPR, Data Lifecycle, and Compliance

§15 covers the data-lifecycle and compliance behaviour for the resources Org & Membership **still** owns post-decomposition (tenants, memberships, department activation, tenant/dept roles, invitations). Delegation rows, tender-ACL overlays, and the group-mapping / plan / department catalogs — and their GDPR treatment — now live in their own services' LLDs. It is organized by scenario; each scenario's authoritative cross-service flow lives in a companion workflow doc.

### 15.1 Scenario → workflow reference

| Scenario | O&M subsection | Workflow doc |
|---|---|---|
| User deletion & role demotion | §15.2 | `IAM HLD/user-deletion-role-demotion-workflow.md` |
| Trial expiry & cleanup | §15.3 | `IAM HLD/trial-expiry-cleanup-workflow.md` |
| Trial reactivation | §15.4 | `IAM HLD/trial-reactivation-workflow.md` |
| Tenant offboarding (paid) | §15.5 | `IAM HLD/tenant-offboarding-workflow.md` |

### 15.2 User deletion & role demotion

The cross-service flow — active-workflow detection, Impact Review, synchronous re-validation, coordinated cascade — is specified in `IAM HLD/user-deletion-role-demotion-workflow.md`. This subsection states O&M's own behaviour.

#### 15.2.1 User deletion architecture decision

Unchanged: soft-delete across domain services. Keycloak hard-deletes the identity (security boundary); User Profile scrubs its PII; Org & Membership sets `status='left'`, `deleted_at=now()` (retains the `user_id` UUID — not PII in isolation — for audit); Audit Log retains immutable history. Rationale unchanged from the monolith.

#### 15.2.2 User deletion

**Trigger:** Two independent paths converge on the same Org & Membership action, idempotent via `processed_events`.

```
Keycloak hard-delete → USER_DELETE webhook
  ▼
Event Consumer (verifies HMAC, dedups by Keycloak event ID)
  → DELETE /api/v1/internal/tenants/:id/members/:user_id   (one call per tenant)
  ▼
Org & Membership (this service) — RunInTx
  1. UPDATE tenant_memberships SET status='left', deleted_at=now() WHERE user_id=$1
  1b. UPDATE tenant_roles SET deleted_at=now() WHERE user_id=$1 AND deleted_at IS NULL   -- §16 A45, TR-9
      → outbox.Enqueue(TenantRoleRevoked) per revoked ELEVATED grant
  2. UPDATE dept_memberships SET deleted_at=now() WHERE user_id=$1
     → outbox.Enqueue(DepartmentMembershipRevoked) per affected department
  3. outbox.Enqueue(MembershipRevoked{tenant_id, user_id, actor_id})   -- NEW (ADR-0008 §6.4)
  4. LAST-OWNER ESCALATION (TM-12, §16 A39) — I-5 path only:
       recount active tenant_owner grants; if now 0 →
       UPDATE tenants SET ownerless_since=now() WHERE id=$tenant AND ownerless_since IS NULL;
       iam_tenant_ownerless_total++; log tenant_ownerless_escalation (ERROR)
  ▼
Valkey: invalidate om:memberships:*:{user_id}
  ▼
AuthZ Enrichment (via DepartmentMembershipRevoked) purges the user from its cache
Delegation Service (via MembershipRevoked, async) ends the user's delegation rows and
  emits DelegationEnded{delegate_removed}; Tender-ACL Service (via MembershipRevoked) soft-deletes
  the user's ACL overlays — each on its own processed_events ledger (§18.9, ADR-0008 §6.4)
```

**What changed from the monolith.** The monolith did steps 3–4 of its cascade — `UPDATE delegations SET status='ended'` and `UPDATE tender_acl_entries SET deleted_at=now()` — **inside this transaction**, because it owned those tables. Post-decomposition Core owns neither table, so it no longer ends delegation rows or ACL rows itself. Instead it emits **`MembershipRevoked`** and the Delegation and Tender-ACL services run their **own asynchronous cascades** off that signal (ADR-0008 §6.4). This is safe for the same reason ADR-0008 §6.5 gives: a lingering delegation/ACL row for a departed user is inert — it neither routes nor mis-authorises (nothing reads it for an authz decision, least of all I-8, which no longer touches delegations) — and the stranding hazard (a delegate on active workflows) is resolved **synchronously in Core, before removal**, by the §8.8 delegate-impact gate. Steps 1, 1b, 2, and 4 (last-owner escalation, `tenant_roles` soft-delete + `TenantRoleRevoked`) are unchanged and still Core's.

**Mandatory active-workflow reconciliation and synchronous re-validation** (§8.8): unchanged — a delete/demotion touching a user who holds active workflow tasks cannot complete until the admin resolves every affected workflow, re-checked synchronously via `WorkflowClient` immediately before applying (`409` on a concurrent race). The gate is entirely Core's; only the ending of the delegation *rows* it protects is now asynchronous and elsewhere.

#### 15.2.3 Same user registers again later

Unchanged: a re-registered user gets a new `sub` UUID; `uq_tm_active_user` (partial on `deleted_at IS NULL`) admits the new active row; old rows remain immutable (TM-11); identities are never linked at the DB layer.

### 15.3 Trial expiry & cleanup

Realm Provisioner owns the realm-side sweep (detects expiry, disables/deletes shared-trial-realm users, emits `TrialExpired`/`TrialReactivated`); O&M consumes `TrialExpired` for the Phase-1 `status='trial_expired'` flip and runs its own `trial-cleanup` CronJob for the Phase-2 **hard delete** after the 15-day grace (`TRIAL_GRACE_DAYS`, default 15 days).

**Phase-2 implementation** (`cmd/reconciler/jobs/trial_cleanup.go`): `ListExpiredTrialTenants` (sysPool SELECT — cross-tenant scan identifying candidates) followed by a per-tenant `TxRunner.RunInTx` loop that (a) calls `HardDeleteTenant` (`DELETE FROM tenants WHERE id = $1`; `ON DELETE CASCADE` wipes all six child tables — `tenant_memberships`, `tenant_roles`, `dept_memberships`, `pending_invitations`, `tenant_departments`, `dept_role_labels` — in the same transaction) and (b) enqueues `TenantMembershipsPurged{tenant_id, actor_id: SystemActorID}` atomically so the Delegation, Tender-ACL, and Group-Mapping services can cascade-delete their own tenant-scoped rows in their separate databases (ADR-0008 §6.4 fan-out pattern, §15.5). Per-row failures accumulate into `Result.Failed` without aborting the batch. This mirrors the paid-offboarding path (§15.5) which also emits `TenantMembershipsPurged` — the event now has two producer paths.

Per-user `USER_DELETE` events drive I-5 (membership soft-delete) and User Profile's own PII scrub. The `trial_signup_ledger` hash is retained (one-lifetime-trial rule, HLD TRIAL-2/6). PAID-1: the trial lifecycle terminates at `trial_expired` → hard delete, unlike the paid lifecycle's soft-delete-and-retain-for-audit at `offboarded`.

### 15.4 Trial reactivation

Within the 15-day grace, a `trial_expired` tenant may reactivate **once** via a single-use RP-validated signed link; O&M consumes `TrialReactivated` and applies `status='trial'`, `trial_ends_at` = the event's `new_trial_ends_at` (authoritative when present and valid, rev 2.63; otherwise `now() + plan.trial_duration_days`), `trial_reactivation_count++` (capped by `CHECK (… <= 1)`, T-14). One-time guarantee is layered (single-use token + counter check + `processed_events` dedup).

RP also emits `TrialReactivated` when it reverts a conversion (RP-4): it moves the users back into the shared trial realm and deletes the dedicated one. So the projection first points the tenant back at the shared realm (`realm_id` = `SHARED_TRIAL_REALM`, default `trial`, rev 2.64; `realm_type='shared'`; `keycloak_shard='shard-0'`), in the same transaction and regardless of the cap, which keeps PUB-1 from resolving the workspace to the deleted realm (Realm Provisioner open item RP-14, rev 2.60). When the payload's optional `reason` is `conversion_revert` (rev 2.61), the rest of the projection undoes the conversion instead of reactivating a trial (and, since rev 2.65, also restores the trial `plan` from `trial_plan` and the trial seat allowance of 10, raising the seat and plan watermarks to the revert's time — agreed with Billing, which sends no `billing.events` after a reversal): `status='trial'`, a fresh `trial_ends_at`, `subscription_started_at` cleared, and the one-time cap neither checked nor incremented — a revert is not a second trial. Without a reason the capped reactivation above applies, as it did before RP sent the field.

**Fallback only (rev 2.63):** when the event carries a valid `new_trial_ends_at` none of the following runs. Otherwise `plan.trial_duration_days` is resolved via a `CatalogService.PlanByCode` call to the Catalog Service — an HTTP call, so, per FAIL-1 and mirroring §8.1 TrialSignup's own pre-tx `Catalog.PlanByCode` call, it must complete **before** the write transaction opens (no outbound call runs inside an open Postgres tx). The consumer's `Handle` does this as a short, separate read-only peek transaction (reads the tenant's current `plan`) followed by the Catalog call, then opens the real write transaction that applies the three field changes above atomically. This was carried over unfixed from the monolith through the ADR-0007 catalog extraction — the original handler read `plan.trial_duration_days` via a local SQL subquery against the `plans` table, which the extraction dropped from this service's schema entirely, so every `TrialReactivated` event failed at the query planner (`relation "plans" does not exist"`) until this was found and fixed (with new integration test coverage — previously zero).

### 15.5 Tenant offboarding (paid)

Mostly unchanged in its Billing-owned status machine (`cancelled → suspended → offboarded`); O&M reacts. On `TenantSubscriptionCancelled` it sets `cancelled_at` and coordinates the AuthZ read-only flag (for a tenant whose conversion was reverted, it and `TenantPaymentPastDue` are acked as no-ops with a warning instead; for a never-converted trial they are retried until `TenantConverted` lands, rev 2.67 C-3); on `TenantSuspended` it reflects suspended, and — **new, resolves RP-11** — also records `suspension_source` (`billing_lapse` or `operator`, T-16), since RP-14 (§8.12 of the Realm Provisioner LLD) can emit `TenantSuspended` administratively straight from `active`/`trial`, bypassing this grace path entirely; `cancelled_at` is only stamped for the `billing_lapse` branch, so an operator-sourced suspension never starts the grace/retention clock below. on `TenantReactivated` (pre-offboarding only) it restores `active` and clears `suspension_source` alongside `cancelled_at`, regardless of which path led to `suspended`; on **`TenantOffboarded`** — the HLD's terminal tenant event, **produced by the Realm Provisioner** (EVT-7) — it performs the GDPR tenant wipe of O&M-owned data:

1. `UPDATE tenants SET status='offboarded', deleted_at=now() WHERE id=$1` (`offboarded` terminal, PAID-1; `id` retained for audit; this service stores no PII on the `tenants` row itself beyond opaque UUIDs, §15.8, so there is nothing further to scrub here).
2. **Explicit `DELETE FROM <table> WHERE tenant_id=$1`, one statement per table, in the same transaction** — `tenant_memberships`, `tenant_roles`, `dept_memberships`, `dept_role_labels`, `tenant_departments`, `pending_invitations` (corrected: **not** an `ON DELETE CASCADE` side effect — the `tenants` row above is only soft-deleted, never actually `DELETE`d, so no FK cascade can ever fire from it; this was a real bug — the deletes previously never ran at all — caught by an LLD-vs-code audit and fixed with real-Postgres integration test coverage).
3. Best-effort invalidation of the tenant's exactly-known Valkey keys (`om:tenant`, `om:locale`, `om:roles`, `om:seat_usage`, `om:members:{tenant}:50`, `om:grm`/`om:gdm`/`om:gtrm` + their `:stale` variants) after the transaction commits — advisory only (CACHE-2/9), a failure here never rolls back the wipe that already committed. Two per-secondary-key families (`om:memberships:{tenant}:{user}`, `om:dept_members:{tenant}:{dept}`) are deliberately left to their existing TTL rather than enumerated, since neither this service nor Valkey supports a cheap wildcard delete for an unbounded key set. Consequence: an offboarded tenant's I-8 projection can still be served from `om:memberships` until that key's TTL expires (300 s ± 30 s).

**New under decomposition — the tenant-purge fan-out.** The extracted services' tenant-scoped rows (`delegations`, `tender_acl_entries`, the group-mapping tables) live in **their own databases**, out of reach of Core's `ON DELETE CASCADE`. So, in the same handler, Core emits a distinct Core-owned tenant-level signal — **`TenantMembershipsPurged{tenant_id, actor_id}`** — which the Delegation, Tender-ACL, and Group-Mapping services consume to run their own asynchronous tenant-scoped cascade-deletes (ADR-0008 §6.4 pattern, ADR-0007 §12 last row). **Core does not re-emit `TenantOffboarded`** — it only *consumes* the Realm-Provisioner-produced one (EVT-7). This preserves the monolith's "one producer per event name" rule while still giving the extracted services a Core signal to cascade on.

> **Resolved (see §16 OQ-1):** the outbound schema ships as `tenant_memberships_purged.json`, matching the resolution above — Core produces `TenantMembershipsPurged`, not `TenantOffboarded`.

Offboarding remains a verified, resumable saga: RP publishes `TenantOffboarded` only after the export+delete is verified; every consumer (O&M, User Profile, Audit, and now the three extracted services) applies its own scrub idempotently (`processed_events`/EVT-4). Tenant state-by-phase table unchanged from the monolith.

### 15.6 Audit requirements

All state changes captured as outbox events, persisted by Audit Log. P-2, P-6, P-31 and `invitation-expiry` additionally write AL-5 entries directly through platform-audit's outbox (`pending_audit_entries`, same transaction as the change, at-least-once delivery by the sysPool runner — rev 2.50). Retention: retention schedule 7 y (approval/signature) / 3 y (security) / 90 d (access logs); S3 with cross-region compliance-account replication; security/financial records override GDPR erasure per jurisdiction.

### 15.7 Data retention (operational)

| Table | Retention | Mechanism |
|---|---|---|
| `processed_events` | 8 days | `processed-events-prune` CronJob, daily `0 4 * * *`, `inbox.Store.Prune` per consumer (IDEMP-4 dedup window) |
| `rls_violation_log` | — | **No pruning mechanism exists.** No CronJob touches this table (`cmd/reconciler/jobs/` has no `rls-violation-prune` job); the earlier claim of an hourly/30-day prune was aspirational, not implemented. Needs either a job built or this row removed until it is. |
| `outbox_events` (published) | 8 days (`OUTBOX_RETENTION_DAYS`) | `outbox-prune` CronJob, daily `0 3 * * *`, `outbox.Runner.PrunePublished` in batches of `RECONCILER_BATCH_LIMIT` until a short batch (rev 2.16) |
| `pending_audit_entries` | Until delivered | platform-audit's `auditoutbox.Runner` deletes a row on Audit Log 200/201; a parked row stays until an operator disposes of it with `iam-org-membership audit-admin` (`requeue`/`discard`/`resolve`, §20.7) — rev 2.50, 2.52 |
| `pending_invitations` (terminal) | Never hard-deleted today | `invitation-expiry` CronJob (`*/5 * * * *`) only flips status to `expired`; **no separate hard-delete job exists** — the earlier claim of a monthly `invitation-cleanup` job is aspirational, not implemented. |

*(Removed: the monolith's `delegations` and `tender_acl_entries` retention rows — those tables' retention is now their services' concern.)*

### 15.8 PII & data-ownership boundary

Org & Membership stores **no PII beyond opaque UUIDs for members** — `user_id` (the Keycloak `sub`) and `tenant_id`. Personal data for members is owned by User Profile and Keycloak and scrubbed there on deletion. Retained membership rows are lifecycle facts plus immutable UUIDs (TM-11).

**The one exception — `pending_invitations` (§16 A11/A38).** Because an invitee is not yet a Keycloak/User-Profile identity, `pending_invitations` holds their `email` and `full_name` (PII) until acceptance. Erasure handling unchanged: tenant-offboarding cascade; 90-day terminal hard-delete; and a person-level GDPR erasure for someone invited-but-never-accepted must scrub `pending_invitations` rows **by `email`** (`citext`) — the only table keyed on email, not `user_id`, in the erasure runbook. Any not-yet-activated Keycloak shell is torn down via `kc_cleanup_pending` (PI-9) — set durably on revoke, expiry, and the invite seat-lost-race alike.

**Second, bounded exception — `pending_audit_entries` (platform-audit, rev 2.50).** P-2/O-4/P-6/P-31 AL-5 entries carry the actor's user UUID plus client IP and user agent (the invitation entries never carry the invitee's email or name). They stay until delivery — the runner deletes the row on Audit Log 200/201 — or, for a row parked (`failed`/`skew`/`not_admitted`), until an operator disposes of it with `iam-org-membership audit-admin` (`requeue`/`discard`/`resolve`, §20.7). A disposed row (`resolved`/`discarded`) is scrubbed at disposal and purged after `AUDIT_DISPOSED_RETENTION` (default 90 days; PA-OQ-5/PA-D28), so the retention is temporary. Owner: the iam-org-membership on-call. The library excludes this table from the GDPR scrub.

*(The monolith listed `delegations`/`tender_acl_entries` here as additional PII-referencing tables via `delegator_id`/`delegate_id`/`reason` and `granted_by`/`reason`. Those now live in the Delegation and Tender-ACL services, whose §18-equivalent GDPR sections carry their offboarding + erasure treatment — see the §4 relocation note.)*

---

## 16. Open Questions and Sign-off Register

The monolith's §16 A-register (A1–A72) recorded the decisions that built the pre-split service; those remain the authoritative rationale for every retained table, endpoint, and invariant and are **referenced, not restated**, throughout this document. This section records only the questions the **decomposition itself** opens and the sign-offs it needs.

| # | Open question / decision | Owner | Status |
|---|---|---|---|
| OQ-1 | **`TenantOffboarded` vs `TenantMembershipsPurged` event name.** ADR-0008 §6.4 needs a Core-emitted tenant-level cascade signal; the monolith reserves `TenantOffboarded` for the Realm Provisioner (EVT-7, "O&M does not re-emit"). This LLD resolves it by having Core emit **`TenantMembershipsPurged`** and only consume RP's `TenantOffboarded` (§7.3, §15.5). **Resolved** — the outbound schema now ships as `internal/adapter/outbound/eventbus/schemas/tenant_memberships_purged.json`; `tenant_offboarded.json` remains only as a consumed (validation) schema, never produced. | IAM platform + RP | Resolved |
| OQ-2 | **Confirm no consumer read I-8's removed `active_delegations[]` for a decision.** ADR-0008 §6.1 asserts (and a grep/trace confirmed) that AuthZ Enrichment only passed the field through and no policy evaluated on it. Re-confirm at integration time that the AuthZ Enrichment change to stop projecting/injecting it lands together with (or before) Core dropping it (ADR-0008 §11 ordering constraint). | IAM platform + AuthZ | Open (low risk) |
| OQ-3 | **I-15 response shape.** This LLD specs `{active, tenant_membership_id}` (the Tender-ACL LLD §7.6.2 shape) rather than ADR-0007 §6.5's original bare `{active}`, because the Delegation Service needs the `tenant_membership_id` to populate its two `*_membership_id` columns (ADR-0008 §6.3). Confirm both consumers accept the enriched shape. | IAM platform + Tender-ACL + Delegation | Open |
| OQ-4 | **`fk_dm_department` FK-loss.** ADR-0007 §9's FK-loss enumeration omits `dept_memberships.fk_dm_department → departments`; the Catalog split drops it too. This LLD replaces it with the `om:departments` app-level check (§4, §14.2). Confirm the ADR's list is corrected and the check is sufficient (no orphan dept references escape validation). | IAM platform | Open (bookkeeping) |
| OQ-5 | **Vestigial User-Profile client.** The delegation availability coordination (the monolith's only `port.UserProfileClient` caller) moved to the Delegation Service. **Resolved** — `internal/adapter/outbound/userprofile/`, `port.UserProfileClient`, and `USER_PROFILE_BASE_URL` have all been deleted from the codebase; no retained Core path calls User Profile. | IAM platform | Resolved |
| OQ-7 | **`TenantSuspended.source` field/value mapping (resolves RP-11). Resolved — confirmed by RP.** RP-14 (§8.12 of the Realm Provisioner LLD) emits `TenantSuspended(source=operator)` for administrative suspensions that can land directly on `active`/`trial`, skipping the billing grace path; RP's own lapse sweep (RP-C3, §8.8) emits `source=billing_lapse` explicitly. RP confirmed the field is named `source`, is present on **every** `TenantSuspended` (not just the operator path), and its value is always exactly `billing_lapse` or `operator` — matching this LLD's `tenants.suspension_source` enum (T-16) verbatim, no mapping/translation needed. O&M no longer defaults a missing `source` (BUG-14): `TenantSuspendedPayload.source` is required and an event without it is refused (`schema_violation` → DLQ) — RP confirmed the field is always sent. RP also cross-referenced this LLD's T-16 in their own §8.8 (auto-offboard exclusion for the operator/never-converted-trial branch) and §8.12 (the admin-suspend emission itself). | IAM platform + RP | Resolved |
| OQ-6 | **Event schema shape: CLOSED, then reversed to OPEN (rev 2.11) after a real platform-policy conflict surfaced.** Originally: this LLD's rev ~2.3–era text and `api/asyncapi.yaml`'s `info.description`/`x-forward-compatibility` blocks documented a **deliberate** CLOSED-schema contract (`additionalProperties: false` on all 13 then-produced payloads) — no free forward-compatibility, every field addition a coordinated producer+consumer rollout and Glue version bump. That text was internally consistent and correctly reflected the code at the time (first resolved as such, historically, before this entry was rewritten). **Reversed 2026-09-21 (rev 2.11)**: running the real pinned `platform-schemagov:0.4` image directly proved its Pass 5 (open-schema guard) hard-blocks *any* closed schema with no per-service exception mechanism — a genuine, unresolvable conflict between this service's documented architecture and current platform tooling policy, not a bug fixable by editing files alone. Decision: adopt the OPEN-schema model instead (all 14 produced payloads now `additionalProperties: true`, matching `iam-user-profile`), since the platform's own governance tool leaves no room for a documented exception. `asyncapi.yaml`'s `info.description`/`x-forward-compatibility` blocks and this LLD's SCHEMA-5 (§7.3.1) are rewritten accordingly. Consumers of this service's 14 produced events must now tolerate unknown fields (lenient deserialization, per `asyncapi.yaml`'s `required-settings`) — this is the real, one-time rollout cost of the reversal. | IAM platform | Resolved |
| OQ-8 | **RP-9 (MFA reset) caller (F6 of the RP↔O&M alignment review) — Resolved.** RP confirmed (against their own HLD §8.2.6) that RP-9 is genuinely O&M-initiated: a tenant-admin user-management action, same class as invite (P-6) and remove (P-8). **P-34** `POST /api/v1/tenants/:id/members/:user_id/reset-mfa` (§5.4) is now the built trigger: it authorizes the actor (`tenant_admin`/`tenant_owner`, AUTH-2), validates the target is an active member, calls the now-interface-promoted `RealmProvisionerClient.ResetMFA` (RP-9) **fail-closed** (`503 realm_provisioner_unavailable` on outage — unlike `RevokeUserSessions`' best-effort posture, there is no reconciler for "eventually reset MFA"), and on success emits `MFAReset` (§7.3) for the Audit Log consumer. The actor's-own-MFA-step-up half of RP's confirmed flow is **out of this service's code scope** — it is a gateway/AuthZ Enrichment routing concern (mirrors AUTH-7's "gateway/AuthZ enforces, O&M configures" split for other layers), not something `pkg/requestctx` or this service's handlers can check. | IAM platform + RP | Resolved |

| OQ-9 | **RP-C3 (subscription-lapse sweep) blocker — Resolved.** RP's own lapse sweep (RP-C3, T-16/OQ-7) emits `TenantSuspended(source=billing_lapse)` once a `cancelled` tenant's grace period elapses, but RP reported it had no way to learn `cancelled_at` at all — O&M's only production onto `iam.tenant.events` (the one topic RP partially consumes, via `tenant-realm-q`) is `TenantCreated`/`TrialStarted`; nothing carries cancellation data. **New: I-16** `GET /api/v1/internal/subscription-lapses` (§5.4) — RP polls this instead of tracking `cancelled_at` itself. O&M computes the grace-period math (`SUBSCRIPTION_GRACE_DAYS`, default 30, §12) so the rule stays single-sourced instead of drifting between two independently-configured services; the response carries `{tenant_id, realm_id, realm_type, cancelled_at}`, enough for RP to act with no second lookup. **Deliberately pull, not push, unlike RP-4's resolution (§18.3) for the analogous trial-expiry case** — `trial_ends_at` is one-directional (a trial only ever expires, never un-expires) so RP can safely cache it once via `TrialStarted` and sweep locally forever after; a subscription cancellation is reversible (`TenantReactivated` before grace elapses), which would force a push model to also model "un-cancel" as a second event RP must consume and reconcile against its own local state, with the attendant missed-delivery/ordering risk. Pull avoids that: O&M's `tenants` row is already the single source of truth, so RP simply asks it fresh on every sweep. Self-idempotent — once RP acts (emitting `TenantSuspended`), the tenant's `status` flips to `suspended` and it naturally drops off the next poll, no ack/cursor needed. **Header correction (found + fixed):** despite being cross-tenant, RP's poll still sends a sentinel `x-tenant-id: 00000000-0000-0000-0000-000000000000` (uuid.Nil) — an initial version of the client sent no `x-tenant-id` header at all, which is correct in isolation but is unconditionally rejected (`401`) by `platform-gincommon`'s shared `RequireAuth` middleware on every `/api/v1` route in every IAM service, with no per-route opt-out. O&M's handler never reads the header's value (it queries the BYPASSRLS `sysPool` regardless of tenant context); the sentinel exists purely to satisfy that platform-wide contract. | IAM platform + RP | Resolved |
| OQ-10 | **PUB-1 (`GET /api/v1/public/tenants/resolve`) — Envoy/NetworkPolicy carve-out and disclosure review (IAM HLD §17.2).** (1) **Chart part done (rev 2.43):** the `ext_authz` bypass route and the per-IP limit are in `deploy/helm/` (`ingress.publicResolve`, §10.2) — still to do per environment: enable it, and the platform prerequisites (Envoy Gateway global rate-limit service; ClientTrafficPolicy so the limit keys on the real client IP). **Infra, open:** the CAPTCHA escalation (PUBRES-3) — an AWS WAF rate-based rule on `/api/v1/public/tenants/resolve` with a `CHALLENGE`/`CAPTCHA` action; Envoy cannot do it — and confirming the 20/hour starting limit. (2) **Open — human decision:** a security review confirming the matched-trial-tenant response's `tenant_id` hint (PUBRES-4) does not over-disclose beyond what a shared-realm login genuinely requires. Both are HLD-level open items (IAM HLD §17.2); recorded here too since PUB-1 is Core's endpoint to build. | IAM platform + Core | Open (item 1 chart part done; WAF CAPTCHA and item 2 open) |
| OQ-11 | **PUB-1 email resolution scope — Resolved (rev 2.14), option A.** As first specified, PUB-1 claimed to resolve "a work email address", but this service stores no email for an already-active member: `tenant_memberships` keys on the Keycloak `sub`, and the only email column is `pending_invitations.email` (cleared in practice by acceptance). **Decision (A):** resolve a company slug (any live tenant) or a still-pending, unexpired invitation's email only. An active member's email returns `found:false`, the same as any unknown identifier, so the user falls back to a bookmarked `/t/<slug>` link or asks an admin (IAM HLD §8.2.7's generic "workspace not found" message). **Not taken (B):** an iam-user-profile email → `user_id` → `tenant_memberships` lookup. It would add a new outbound client and a cross-service dependency on a path that has none, with its own timeout/fail-mode design, and a second service's latency on the critical path makes PUBRES-2's constant-time guarantee much harder to hold. Revisit if product needs email lookup for active members; `TestPUB1_ResolveByIdentifier_ActiveMemberEmail_NotFound` (Postgres) and `PUB1-W-04` (integration) pin today's behaviour and are the tests that would flip. | IAM platform + Core | Resolved (A) |
| OQ-13 | **`om:grm`/`om:gdm`/`om:gtrm` invalidation SLO — Accepted limitation (rev 2.78, 2026-12-24).** Core's three group-mapping read-through caches have **no external invalidation signal** — a GMS admin write (`PUT /department-roles`, `/departments`, `/tenant-roles`) commits to GMS's Postgres immediately, but Core's cached resolution only expires after the **600 s primary TTL** (24 h stale tier as backstop). A tenant reconfiguring group mappings may see stale JIT resolution for up to 10 minutes. This is intentional and documented in GMS LLD §6/GM-D3: GMS publishes zero events, so the TTL is the only invalidation mechanism. The 600 s window is acceptable at MVP (group-mapping changes are low-frequency operator actions, not user-driven). If a tighter SLO is needed in future, GMS would publish a `GroupMappingChanged` event for Core's `catalog-orgm-q` (or a new queue) to consume and evict `om:grm/gdm/gtrm`. **No code change required today.** | IAM platform + GMS | Accepted — TTL-only |
| OQ-12 | **`PlanCatalogChanged` handling vs T-9 (Commercial item 4, IAM→Commercial reply 2026-10-26) — Resolved (rev 2.39).** The plans consumer merged plan defaults into `tenants.feature_flags`, breaking T-9 (a removed grant would never leave tenants). Decision: no `feature_flags` write; `om:plans` invalidation plus a per-plan generation that retires cached I-8 projections (CACHE-11); `catalog-orgm-plans-q` folded into `catalog-orgm-q`. Open follow-up outside this repo: Catalog's `deploy/messaging` Terraform example must add `PlanCatalogChanged` to `catalog-orgm-q`'s filter, and SRE provisions the queue. | IAM platform + Commercial | Resolved |

Every A-register item that concerned an extracted table/endpoint/event (delegation A65/A66/A70/A71, tender-ACL A16/A17/A27/A32(c)/A51, group-mapping A25/A64, plan/catalog A18(partial)/A19) is now the owning service's to maintain; this LLD keeps only the A-items that govern retained surface (A4, A10, A11, A14, A20, A22–A24, A28–A31, A33–A34, A38–A48, A50, A52, A54, A57–A62, A72), cited inline where relevant.

---

## 17. Appendix — Error Taxonomy

All errors returned via `gincommon.ErrorResponse`:

```jsonc
{ "type": "https://errors.company.com/platform/conflict", "title": "Conflict", "status": 409, "detail": "A member with this identity already exists.", "errorCode": "MEMBER_ALREADY_EXISTS", "traceId": "4bf92f3577b34da6a3ce929d0e0e4736", "timestamp": "2026-10-18T10:45:22Z" }
```

| HTTP | Code | Description |
|---|---|---|
| 400 | `invalid_uuid` | Malformed UUID in path or body |
| 400 | `TENANT_MISMATCH` | Strict mode only (`STRICT_TENANT_PATH_VALIDATION=true`): `x-tenant-id` differs from the path tenant on `/internal/tenants/:id/*` (IAPI-6). Type `{base}/iam/tenant-mismatch`; the handler is not run |
| 400 | `invalid_locale` | Not a valid BCP-47 tag |
| 400 | `invalid_slug` | Declared in the taxonomy but **not raised by current code** — a slug failing `isValidSlug` (§10.3) returns `400 validation_error` |
| 400 | `invalid_role_level` | Not in `{preparator, reviewer, approver}` |
| 400 | `invalid_role` | Tenant-level `role_code` unknown, **or `member`** (derived, not assignable — §16 A29, TR-7). Returned by P-28; DB-backstopped by `chk_tr_no_member`. |
| 400 | `batch_limit_exceeded` | Declared in the taxonomy but **not raised by current code** — no endpoint takes a batch today |
| 400 | `invalid_limit` | P-4 `limit` outside `[1, 100]` (§16 A4, PAGE-4) |
| 400 | `invalid_cursor` | P-4 `cursor` malformed/tampered/unrecognized (§16 A4, PAGE-3) |
| 400 | `invalid_status_filter` / `invalid_plan_filter` / `invalid_ownerless_filter` / `invalid_query` | O-8 filter value not accepted (`status` not a subscription status, `plan` not a lower-case token ≤ 32, `ownerless` not `true`/`false`, `q` over 100 chars). O-8, O-10 also use `invalid_limit`/`invalid_cursor` |
| 400 | `invalid_identifier` | PUB-1: `identifier` query param missing, empty, or fails length/shape validation (§5.4) |
| 400 | `unknown_feature_flag` | O-4 body's `feature_flags` contains a key outside the fixed allow-list (§16 A18, OP-6) |
| 400 | `invalid_feature_value` | O-4 feature-flag value not a scalar (`boolean`/`string`/`number`) — keeps the effective-set merge a flat per-key replacement (§16 A18) |
| 400 | `invalid_mfa_freshness_seconds` | P-2 `mfa_freshness_seconds` outside `[60, 900]` (§16 A20, T-10) |
| 400 | `invalid_residency_mode` | P-2 `residency_mode` not in `{standard, strict}` (CD-37, T-17) |
| 400 | `no_mutable_field` | A `PATCH` body contains no field this endpoint is allowed to change — nothing to apply |
| 400 | `validation_error` | Generic — the widely-used catch-all for field-level input validation across services (unknown `role_code`/`role_level`, non-scalar feature-flag value, missing required field on a resolution action, etc.); the message text, not the code, distinguishes cases |
| 400 | `invalid_request_context` | gincommon's ContextMiddleware rejected the identity context (code added by `NormalizeAuthErrors`, rev 2.17) |
| 401 | `missing_identity_headers` | `x-user-id` or `x-tenant-id` absent or malformed |
| 401 | `ambiguous_identity_headers` | An identity header was sent more than once (rev 2.16) |
| 499 | — | Client closed the request before a response; recorded, never read (rev 2.16) |
| 403 | `insufficient_role` | Caller role insufficient for the action |
| 403 | `cannot_remove_owner` | Attempt to remove the only `tenant_owner` |
| 403 | `service_account_not_grantable` | Membership-create (P-6/I-3) or role-grant (P-10/P-28) target resolves to a `service_account`-typed Keycloak principal (the per-tenant `platform-automation` automation principal, HLD §5.8) — non-members cannot be enrolled or granted a role (AUTH-9). Defense-in-depth ahead of the composite-FK bar (TR-8/DM-4); no state change. |
| 403 | `tenant_trial_expired` | `RequireActiveTenant` middleware defense-in-depth (TRIAL-4, §16 A53): refuses API access on an expired-trial tenant even if an upstream Keycloak session-disable or JWT expiry hasn't yet taken effect |
| 403 | `tenant_suspended` | Same middleware, for a suspended tenant |
| 403 | `tenant_read_only` | Same middleware, for a tenant in the read-only lifecycle state (§16 A53) |
| 403 | `member_suspended` | The caller's own membership is suspended: `RequireActiveMembership` on `/tenants/:id/*` and P-35 (rev 2.58). Final — no `Retry-After` |
| 404 | `tenant_not_found` | No tenant matching given ID |
| 404 | `member_not_found` | User not an active member of this tenant |
| 404 | `department_not_found` | Department not found or not active for tenant |
| 404 | `invitation_not_found` | P-31 revoke: no pending invitation matches (§16 A11, PI-6) |
| 404 | `plan_not_found` | Catalog Service has no plan matching the given `code` (`catalog_service.go`'s `PlanByCode`) |
| 415 | `unsupported_media_type` | `POST`/`PUT`/`PATCH` with a body whose `Content-Type` is not `application/json` (`RequireJSONContentType`, `/api/v1` group) |
| 409 | `slug_already_taken` | `slug` conflicts with existing tenant |
| 409 | `member_already_exists` | User already has active membership |
| 409 | `dept_membership_already_exists` | User already assigned to department |
| 409 | `conflict` (`details.code = "concurrent_update"`) | Deadlock or serialization failure that persisted through pgcommon's retries (rev 2.15); safe to retry |
| 409 | `optimistic_lock_conflict` | `record_version` mismatch; includes the current `record_version` for retry (CONC-3/CONC-4) |
| 409 | `workflow_resolution_required` | Refused — full removal (P-8, §8.8; I-5 is not gated, DEC-1), dept-level demotion (P-10 decrease, §8.8.4), or dept removal (P-11): the user is a delegate on active workflows. Body: `active_workflows`, `delegate_user_id`, `workflow_ids`, `allowed_actions:[replace_delegate, stop_workflows]`. No state change, no event (WFI-3). |
| 409 | `seat_limit_reached` | P-6 refused: active members **plus pending invitations** at/above `licensed_seats` (SEAT-1). Body: `licensed_seats`, `active_users`, `pending_invitations`. Transactional (`FOR UPDATE`), never from cache. |
| 409 | `invitation_already_exists` | P-6 refused: a pending invitation already exists for `(tenant_id, email)` (PI-1, `uq_pi_pending`) |
| 409 | `tenant_offboarded` | O-7 refused: tenant soft-deleted / `offboarded` (terminal, PAID-1) |
| 409 | `conflict` | Generic — a transaction context is unexpectedly unavailable at a write site that requires one (`"tx unavailable"`, several services); not tied to a specific resource like the more specific 409 codes above |
| 409 | `department_already_activated` | Attempt to activate a `tenant_departments` row that is already active for this tenant — use the P-25 `SetActive` path to toggle instead |
| 409 | `role_already_granted` | Declared in the taxonomy and mapped to 409, but **not currently raised by any service code** — reserved for a future duplicate tenant-role-grant check |
| 422 | `assignee_ineligible` | I-13 refused: the proposed tender-node override assignee is not an active member holding the required `role_level` in `department_id` (§16 A55/A62). `422`, not `409` — a well-formed request failing a `(department, level)` business rule. Body echoes `new_user_id`/`department_id`/`required_level`. |
| 422 | `cannot_delete_system_department` | Attempt to delete `is_system=true` department |
| 422 | `department_not_active_for_tenant` | Department not activated for tenant |
| 422 | `department_retired` | Target department has been retired in the Catalog Service's global catalog — no longer assignable |
| 422 | `department_deactivated` | Target department is deactivated tenant-side (`tenant_departments.is_active=false`) — assignable again only via reactivation |
| 422 | `invalid_action` | P-26 removal-resolution: `action` is neither `replace_delegate` nor `stop_workflows` |
| 422 | `invalid_replacement` | P-26 `replace_delegate`: `replacement_user_id` not an active same-tenant member (§8.8, WFI-5) |
| 422 | `invalid_owner_candidate` | O-7: the `user_id` to promote is not an active member (§16 A39) |
| 422 | `invalid_plan` | I-1/I-2 tenant provisioning/patch: `plan` is not a valid `tenant_plan` ENUM value |
| 422 | `invalid_realm_type` | I-2: `realm_type` is not a valid `realm_type` ENUM value (`shared`\|`dedicated`, §16 A22) |
| 422 | `field_immutable` / `system_name_immutable` | Declared in the taxonomy and mapped to 422 (verified by `middleware_extra_test.go`'s status-mapping tests), but **neither is currently raised by any service code** — reserved for a future immutable-field guard |
| 422 | `system_department_cannot_be_retired` | Attempt to retire an `is_system=true` department — system departments are permanent |
| 422 | `member_not_active` | Dept-membership grant/change target user has no *active* tenant membership — grantee must be an active member first |
| 422 | `last_owner_removal` | P-8/P-28 would leave zero active `tenant_owner` (TM-8) |
| 429 | `reinvite_too_soon` | P-6 refused in pre-flight: prior invitation within `INVITE_REINVITE_COOLDOWN_MINUTES` (PI-11). Body: `retry_after_seconds`. |
| 429 | `invite_rate_limited` | P-6 refused: tenant exceeded `INVITE_MAX_PER_TENANT_PER_HOUR` (PI-12), or the acting admin exceeded `INVITE_MAX_PER_ACTOR_PER_HOUR` (SECURITY-5). Body: `retry_after_seconds`. |
| 429 | `quota_exceeded` | Issued by the gateway / Usage & Metering, **not** by any O&M endpoint (§16 A26); cross-reference only |
| 503 | `workflow_service_unavailable` | Workflow call (`delegate-impact`/`reassign-delegate`/`cancel-by-delegate`) 5xx/timeout (§8.8, WFI-8); operation aborted, no DB write, retryable; includes `upstream_status` |
| 503 | `realm_provisioner_unavailable` | P-6 invite: Realm Provisioner invited-user creation 5xx/timeout (§16 A11, §8.10); no `pending_invitations` row, retryable. Also P-34 MFA reset: RP-9 5xx/timeout (§16 OQ-8/F6) — fail-closed, no `MFAReset` emitted, retryable |
| 503 | `catalog_unavailable` | Catalog `GET /internal/plans` or `/internal/departments` 5xx/timeout with a **cold** cache and no last-known-good snapshot (§9.3). A warm cache or a stale-if-error snapshot never surfaces this — it is the rare cold-cache+outage intersection on an admin/JIT write path; the I-8 read never returns it. |
| 503 | `group_mapping_unavailable` | Declared in the taxonomy for I-10 JIT-resolution failures, but **`GroupMappingService.resolveMappings` deliberately fails OPEN** on a cold cache + live-call failure (ADR-0007 Action Item 4 — a SAML login must never fail on this call) and never actually returns this code today |
| 503 | `dependency_unavailable` | Generic — declared and status-mapped (503), but **not currently raised by any path** (corrected, rev 2.3): `wrapConnErr` used to default every *unrecognized* low-level error to this code, silently masking a caller's own business error under a misleading 503 — a bug found and fixed in `iam-realm-provisioner`'s identical helper, then found here too and fixed the same way; an unrecognized error now passes through unchanged instead. Reserved for a future dependency needing its own code distinct from `db_unavailable`. |
| 503 | `request_timeout` | A database operation hit the request deadline (30s), `statement_timeout` (57014) or `lock_timeout` (55P03) (rev 2.15/2.16). When the request deadline itself expired, the response is gincommon's own timeout body (`{"error":"request timeout",...}`), counted on `platform_http_request_timeouts_total`. Retryable |
| 503 | `db_unavailable` | Postgres `/readyz` health-check failure. **Also** what `TxRunner.RunInTx`/`withPool`'s `wrapConnErr` (`db.go`) maps a connection/resource failure into: SQLSTATE class 08, 53, 57 (except 57014) or 58, or a closed pool — platform-pgcommon's `IsConnectionException`/`IsInsufficientResources`/`IsOperatorIntervention`/`IsSystemError`/`IsPoolClosed` (rev 2.16). The original PgError stays in the cause chain. A `*domain.DomainError` already produced by the wrapped callback passes through unchanged — `wrapConnErr` never masks it. `HandleError` applies the same helpers to a raw PgError that escaped untranslated (and maps a leaked 57014/55P03 to `request_timeout`, 40P01/40001 to `concurrent_update`). |
| 503 | `cache_unavailable` | Valkey health check failed (degraded) |
| 500 | `INTERNAL_ERROR` | An error no mapping recognises — gincommon's `FromError` fallback (500 via `AbortWithProblem`); the AsyncAPI doc page's spec-load failure now also uses `problem.NewInternalError` |

**RFC 9457 migration completed (CD-31 resolved, rev 2.29).** All HTTP error responses now use `application/problem+json` via `platform-gincommon v2`'s shared implementation (`gincommon.AbortWithProblem`, `problem.NewXxxError(…).WithCode(code)`). The wire format is the RFC 9457 standard envelope: `{"type":"…","title":"…","status":N,"detail":"…","errorCode":"…","traceId":"…","timestamp":"…"}`. Every domain sentinel maps to an UPPER_SNAKE `errorCode` (e.g. `"TENANT_NOT_FOUND"`, `"SEAT_LIMIT_REACHED"`, `"WORKFLOW_RESOLUTION_REQUIRED"`) — clients should branch on `errorCode`, never on `title` or `detail`. Domain errors that carry structured extension context (§8.8 `active_workflows`/`allowed_actions`, CONC-4 `record_version`, SEAT-1 `licensed_seats`, PI-11/PI-12 `retry_after_seconds`) include those fields as RFC 9457 §3.2 extension members alongside the standard envelope fields — attached with platform-gincommon v2.1.0's `WithExtensions` and serialised by the library (rev 2.35), never by hand.

**Removed** (moved to the extracted services' error taxonomies): `invalid_delegation_scope`, `delegation_not_found`, `self_delegation`, `invalid_delegate`, `delegate_unavailable`, `delegation_window_inverted`, `delegation_start_in_past`, `delegation_start_too_far_future`, `delegation_window_too_long`, `not_review_tracked`, `extend_days_out_of_range`, `scope_id_required`, `invalid_delegation_max_duration_days`, `invalid_delegation_review_window_days`, `user_profile_unavailable` (delegation-create only — moved with the Delegation Service; confirmed no retained Core path calls User Profile, OQ-5 resolved) → **Delegation Service**; `invalid_access_level`, `invalid_expires_at` → **Tender-ACL Service**. The §8.8.4 dept-scope Delegation-check failure degrades to tenant-wide rather than surfacing an error code (ADR-0008 §6.4), so it adds no new 503.

---
## 18. Integration Details

Post-decomposition, Org & Membership's integration surface has two halves: the **retained** integrations it always had (User Profile, AuthZ Enrichment, Realm Provisioner, Event Consumer, Workflow Service, Billing), and the **new cross-service dependencies** the decomposition introduced (Catalog, Group-Mapping, Delegation), plus the one new **inbound** internal endpoint Core exposes (I-15). §18.10 collates all of it in one dependency table.

### 18.1 Integration with `iam-user-profile`

| Direction | Mechanism | Description |
|---|---|---|
| Event Consumer → This | HTTP `DELETE /api/v1/internal/tenants/:t/users/:u` | User-deletion membership soft-delete cascade (synchronous; O&M does not subscribe to `iam.user.events`) |

The monolith's outbound `PUT /api/v1/internal/users/:id/availability` call was made **only** by the delegation-create/cancel/expire coordination (DEL-6). That coordination moved to the Delegation Service (ADR-0008 §6.2), which is now the holder of `port.UserProfileClient` for availability. **Core has no remaining outbound User-Profile call on any retained path — resolved (§16 OQ-5).** The `userprofile` outbound adapter, `port.UserProfileClient`, and `USER_PROFILE_BASE_URL` have all been deleted from the codebase as dead code; there is no `internal/adapter/outbound/userprofile/` package any more.

### 18.2 Integration with `authz-enrichment`

| Direction | Mechanism | Description |
|---|---|---|
| AuthZ → This | HTTP `GET /api/v1/internal/users/:id/memberships` (I-8) | Hot-path membership context lookup — now a **four-table** projection with **no `active_delegations[]`** (ADR-0008 §6.1/§14). AuthZ Enrichment correspondingly stops projecting/injecting that field and drops the `UserAvailabilityChanged`-drives-delegation-refresh handling that existed only to keep it fresh. |
| This → (events) → AuthZ | `iam.membership.events` (`membership-authz-q` filter policy, §7.3.2) | Cache invalidation on role/membership changes, including whole-membership removal — `DepartmentMembershipGranted`/`Revoked`/`LevelChanged`, `TenantRoleGranted`/`TenantRoleRevoked`, `MembershipRevoked`. `MembershipRevoked` was added to the SNS filter policy / `api/asyncapi.yaml` binding to match this LLD's §7.3.2 registry (previously a spec-only drift — the registry always listed it, the binding hadn't caught up) |
| Billing / Realm Provisioner → (events) → AuthZ | `billing.events` `TenantPlanChanged`; `iam.tenant.events` `TenantConverted` | Plan-gate flag updates — AuthZ consumes these directly; O&M is not the producer |

### 18.3 Integration with `realm-provisioner`

`POST /api/v1/internal/tenants` (I-1) and `PATCH /api/v1/internal/tenants/:id` (I-2) inbound for tenant provisioning / realm-id set; outbound `port.RealmProvisionerClient` — `CreateInvitedUser` / `DeleteUser` (invited-user lifecycle, §16 A11/A34), `PatchRealmConfig` (`local_accounts_enabled` propagation with `realm_sync_pending` reconcile, §16 A7/A58), `RevokeUserSessions` (privilege-reduction session-kill, best-effort/fail-open, §16 A46/AUTH-8), `ResetMFA` (RP-9, MFA-credential removal for **P-34**, fail-closed — §16 OQ-8/F6). RP produces the `iam.tenant.events` lifecycle events (`TenantRealmReady`, `TenantConverted`, `TenantSuspended`, `TenantOffboarded`, `TrialExpired`, `TrialReactivated`, `TenantReactivated{source=operator}` — new, resolves F1 of the RP↔O&M alignment review, RP-10 reversing RP-14) that O&M consumes via `tenant-orgm-q`. **This → (events) → RP** (**new — resolves RP-4**): O&M produces `TrialStarted{tenant_id, plan, trial_ends_at}` on `iam.tenant.events`, which RP consumes on its own `tenant-realm-q` (filter policy `EventType IN [TrialStarted]`) to seed the trial timer it tracks locally on `tenant_realms` and sweeps itself — O&M exposes no batch "expired trials" endpoint and neither side polls the other; O&M's only inbound signal is the `TrialExpired` RP produces back on `tenant-orgm-q` once its own sweep detects the expiry (§7.3). **RP → (I-16) → This** (**new — resolves RP-C3/§16 OQ-9**): unlike trial-expiry, RP's subscription-lapse sweep *does* poll O&M — `GET /api/v1/internal/subscription-lapses` (§5.4) — because a cancellation is reversible (`TenantReactivated`) in a way trial expiry never is, making a push/event model materially more complex than a fresh pull against O&M's own source-of-truth row.

```go
// internal/core/port/outbound_clients.go — actual signatures
type RealmProvisionerClient interface {
    CreateInvitedUser(ctx context.Context, req CreateInvitedUserRequest) (*CreateInvitedUserResponse, error)  // tenantID is a field on the request struct; TenantSlug → RP-5 tenant_slug (rev 2.43)
    DeleteUser(ctx context.Context, tenantID, keycloakUserID uuid.UUID) error
    PatchRealmConfig(ctx context.Context, tenantID uuid.UUID, patch RealmConfigPatch) error
    RevokeUserSessions(ctx context.Context, tenantID, keycloakUserID uuid.UUID) error
    ResetMFA(ctx context.Context, tenantID, keycloakUserID uuid.UUID) error  // RP-9, P-34, fail-closed — §16 OQ-8/F6
}
```

### 18.4 Integration with `event-consumer`

Unchanged. Inbound: `POST /api/v1/internal/tenants/:id/members` (I-3, add / invitation-acceptance), `PATCH …/members/:user_id` (I-4), `DELETE …/members/:user_id` (I-5, not gated by the delegate-impact pre-check, DEC-1), `POST …/dept-memberships` (I-10, SAML group assertions — now resolved via the Group-Mapping Service, §8.5).

### 18.5 Integration with `workflow-service` (§8.8)

Unchanged and **retained in Core** — the delegate-impact gate did not move. Outbound `port.WorkflowClient`: `GetDelegateImpact` (pre-removal / re-validation), `ReassignDelegate` (`replace_delegate`), `CancelByDelegate` (`stop_workflows`); all synchronous request/response, no new inbound subscription (WFI-7). Also inbound: I-13 (`POST …/assignee-override`), the Workflow Service's call to have O&M authorize+validate a node reassignment and emit `TenderAssigneeOverridden` (O&M persists nothing, OVR-1).

```go
// internal/core/port/outbound_clients.go — actual signatures. All three take an
// optional delegationID, added to support §8.8.4's WFI-11 department-scoped
// precision lookup (nil for the full-removal path, which stays tenant-wide).
type WorkflowClient interface {
    GetDelegateImpact(ctx context.Context, tenantID, userID uuid.UUID, delegationID *uuid.UUID) (*DelegateImpact, error)
    ReassignDelegate(ctx context.Context, tenantID, oldUserID, newUserID uuid.UUID, delegationID *uuid.UUID) error
    CancelByDelegate(ctx context.Context, tenantID, userID uuid.UUID, delegationID *uuid.UUID) error
}
```

### 18.6 Integration with `billing-service`

Unchanged. Inbound events on `billing-orgm-q`: `TenantSeatsChanged` (unconditional `licensed_seats` projection, SEAT-2/SEAT-4; reductions land only at renewal and never below seats in use — IAM-4), `TenantPlanChanged`, `TenantPaymentPastDue`, `TenantSubscriptionCancelled`, `TenantReactivated`. Inbound HTTP: `GET /api/v1/internal/tenants/:id/seat-usage` (I-11, Billing's pre-check before a seat reduction). **CD-54 (LLD rev 2.49):** `TenantSeatOverageStarted`/`TenantSeatOverageResolved` events and `membership-billing-q` are retired (IAM-1). Write direction is event-driven, only the seat-usage read is synchronous.

### 18.7 Integration with `iam-catalog-admin` (new, ADR-0007)

Core is a **read-through client** of the Catalog Service for the two global reference tables it no longer owns.

| Direction | Mechanism | Description |
|---|---|---|
| This → Catalog | HTTP `GET /internal/plans` | `planDefaults(plan)` source for the I-8 effective-feature merge; populated into `om:plans` on miss (600 s TTL) |
| This → Catalog | HTTP `GET /internal/departments` | Department-catalog validity for the `tenant_departments`/`dept_memberships` write paths (replaces the dropped `fk_td_department`/`fk_dm_department`); populated into `om:departments` on miss |

`port.CatalogAdminClient`, implemented by `adapter/outbound/catalogadmin/http_client.go`, is the raw HTTP client (`Departments`/`Plans`). Callers do not depend on it directly — the domain-typed `DepartmentCatalogReader`/`PlanCatalogReader` interfaces they actually consume (`department_service.go`, `dept_membership_service.go`, `tenant_service.go`) are implemented one hop further in, by `service.CatalogService`, which wraps `CatalogAdminClient` with the primary/stale-if-error cache below. **Neither call sits on the I-8 read path** (ADR-0007 §6.3/§14): `om:plans` is consulted at the projection layer, not inside the SQL join, and `om:departments` gates admin/JIT writes only. On a cache miss coincident with a Catalog outage, `planDefaults`/department-validity serve the last-known-good snapshot from the dedicated `om:plans:stale`/`om:departments:stale` cache tier (a hardcoded 24h TTL in `catalog_service.go`, not an env var) rather than hard-failing (§9.3, ADR-0007 §12).

### 18.8 Integration with `iam-group-mapping` (new, ADR-0007)

| Direction | Mechanism | Description |
|---|---|---|
| This (I-10) → Group Mapping | HTTP `POST /internal/tenants/:id/group-resolution {groups[]}` | SAML/OIDC JIT resolution: returns `{dept_mappings[], dept_role_mappings[], tenant_role_mappings[]}`; cached in `om:grm`/`om:gdm`/`om:gtrm` (600 s). Core still writes `dept_memberships`/`tenant_roles` and emits the events (§8.5). |

`port.GroupMappingClient`, implemented by `adapter/outbound/groupmappingclient/http_client.go`. I-10 fires on a group-assertion login, **not** on every authenticated request; a cache miss adds one intra-mesh round trip on a path with two orders of magnitude more latency budget than I-8 (login SLO 600–800 ms vs I-8's 15/30 ms, ADR-0007 §6.2). On a Group-Mapping outage with a cold cache, that single login's JIT provisioning is deferred (`503 group_mapping_unavailable`); the user still authenticates with the memberships they already hold.

### 18.9 Integration with `iam-delegation` (new, ADR-0008)

Two directions — Core calls Delegation on the removal path, and Core **exposes** the membership-existence endpoint Delegation (and Tender-ACL) depend on.

| Direction | Mechanism | Description |
|---|---|---|
| This (§8.8.4) → Delegation | HTTP `GET /internal/delegations/dept-delegate?tenant_id=&user_id=&dept_id=` | Dept-scoped delegate pre-filter on a dept demotion/removal — replaces the local `delegations` read Core lost when the table moved out. On a Delegation outage the gate degrades to tenant-wide impact (still correct, less precise). Admin removal path only. |
| Delegation → This | HTTP `GET /api/v1/internal/tenants/:id/members/:user_id/exists` (**I-15**) | Grant-time membership-existence check for **both** delegation parties (ADR-0008 §6.3) — replaces the two lost composite membership FKs |
| Tender-ACL → This | HTTP I-15 (same endpoint) | Grant-time membership-existence check for the grantee (ADR-0007 §6.5) — replaces the lost `fk_tae_tenant_membership` |
| This → (events) → Delegation, Tender-ACL, Group-Mapping | `MembershipRevoked` (per-user) / `TenantMembershipsPurged` (tenant-level) | Drives the extracted services' asynchronous cascade-deletes on user removal / tenant offboarding (§15.2.2, §15.5) |

`port.DelegationCheckClient`, implemented by `adapter/outbound/delegationcheck/http_client.go`. I-15 is served by Core's internal handler over the mesh (mTLS, NetworkPolicy — IAPI-1), returning `{active, tenant_membership_id}`.

### 18.10 Core cross-service dependency table

Every synchronous edge Core participates in post-decomposition, with its budget and failure posture (mirrors ADR-0007 §9 / ADR-0008 §9):

| Contract | Caller → Callee | Path | Latency budget (p99) | Posture on failure | Ref |
|---|---|---|---|---|---|
| `GET /internal/plans` | This → Catalog | §18.7 | ≤30 ms | Cache-miss only; warm cache → zero impact; cold + Catalog down → last-known-good `planDefaults` | §6.3, ADR-0007 §9 |
| `GET /internal/departments` | This → Catalog | §18.7 | ≤30 ms | Cache-miss only; gates admin/JIT writes, never I-8 reads | ADR-0007 §9 |
| `POST /internal/tenants/:id/group-resolution` | This (I-10) → Group Mapping | §18.8 | ≤50 ms | Cache-miss only; a single login's JIT deferred, never steady-state authz | ADR-0007 §9 |
| `GET /internal/delegations/dept-delegate` | This (§8.8.4) → Delegation | §18.9 | ≤50 ms | Admin removal path; degrades to tenant-wide impact (still correct) | ADR-0008 §9 |
| `GET /internal/tenants/:id/members/:user_id/exists` (I-15) | Tender-ACL / Delegation → This | §18.9 | ≤50 ms (as served) | Core down blocks **new grants** only; existing authorization (I-8, I-12) unaffected | ADR-0007 §6.5, ADR-0008 §6.3 |
| `GET /internal/subscription-lapses` (I-16) | Realm Provisioner (RP-C3) → This | §18.3 | periodic sweep, not latency-sensitive | Core down means RP's sweep sees a stale/empty list this cycle — no lapsed tenant gets suspended late by more than one sweep interval; no incorrect suspend | §16 OQ-9 |
| `GET /service-accounts?principal_sub=` (TS-5, `IsServiceAccount`) | This (P-6/I-3, P-10/P-28) → Token Service | — | `TOKEN_SERVICE_TIMEOUT_MS` (1000 ms) | Fail-open: an unreachable or empty answer allows the operation; the composite-FK bar (TR-8/DM-4) is the primary guarantee (AUTH-9/IB-3) | §20.5 |
| `GetDelegateImpact` / `ReassignDelegate` / `CancelByDelegate` | This → Workflow | §18.5 | 200–350 ms (in the enclosing op's SLO) | Fail-closed on removal/resolution; fail-open on P-7 suspend advisory | §8.8 |
| `CreateInvitedUser` / `DeleteUser` / `PatchRealmConfig` / `RevokeUserSessions` / `ResetMFA` | This → Realm Provisioner | §18.3 | 100 ms (invite/MFA-reset) / async | Fail-closed on invite and MFA-reset; fail-open + durable reconcile on config/session | §8.10, §16 A34/A46/A58/OQ-8 |

**No new synchronous dependency touches I-8** — the platform's tightest read (ADR-0007 §14, ADR-0008 §14). Every edge above is on an admin, login, removal, or grant-time path.

---

## 19. Migration Strategy

**Dev-stage note — not a production expand/contract plan.** The IAM subsystem is in development; **nothing is deployed to any environment and there is no live data or traffic to preserve** (ADR-0008 §11). The decomposition therefore reached Core's end-state by **outright removal on a coordinated development branch**, not the expand/contract waves a live system would need. There is no `410 Gone` deprecation window, no dual-write soak, and no backup/replay rollback posture — **rollback is reverting the branch.**

### 19.1 What the decomposition did to Core (already in the code)

The four concerns' tables, columns, handlers, crons, and events were removed outright. **The physical migration history no longer contains separate table-drop files.** At the time the decomposition landed, the drops were four incremental migrations (`000013_drop_catalog_tables`, `000014_drop_group_mapping_tables`, `000015_drop_tender_acl_table`, `000016_drop_delegation_tables`); because this service has never been deployed to any environment and there is no live data to preserve (§19 dev-stage note), the entire incremental history — `000000_bootstrap` through `000016_drop_delegation_tables` (17 files: base schema, indexes, triggers, RLS, roles/grants, five hotfixes, and the four table-group extractions) — has since been **squashed into one consolidated migration**, `internal/adapter/outbound/postgres/migrations/000000_initial_schema.{up,down}.sql`. The pre-squash incremental path (including the four drop migrations above) is preserved only in git history, not as files in the repo. Schema changes since then append new numbered migrations after `000000_initial_schema`, following MIG-1's additive-then-destructive discipline — so far `000001_check_constraints` and `000002_pub1_pending_invitations_email_idx` (§4.4).

What the (now-squashed) drops removed: `departments`/`plans` (→ Catalog Service), `group_dept_role_mappings`/`group_tenant_role_mappings`/`group_dept_mappings` (→ Group-Mapping Service), `tender_acl_entries` (→ Tender-ACL Service), `delegations` and the two `tenants.delegation_*_days` policy columns (→ Delegation Service). Alongside the drops: the delegation/tender-acl/group-mapping/catalog handlers, domain types, and the `delegation-expiry`/`delegation-review`/`delegation-cleanup`/`acl-cleanup` CronJobs were removed; the three `Delegation*` event schemas were removed from the outbound set; and the new outbound clients (`catalogadmin`, `groupmappingclient`, `delegationcheck`) and the new I-15 inbound endpoint were added. I-8 dropped its `LEFT JOIN delegations`/`active_delegations[]`.

### 19.2 FK replacements

The DB foreign keys the physical split severed are replaced by application-level or synchronous checks, not by cross-database FKs (impossible across service databases):

| Lost FK | Replacement |
|---|---|
| `tenants.fk_tenants_plan → plans.code` | `tenant_plan` ENUM bound + app-level check against `om:plans` (§4, §18.7) |
| `tenant_departments.fk_td_department → departments` | app-level check against `om:departments` (§4, §18.7) |
| `dept_memberships.fk_dm_department → departments` | same `om:departments` check (§4; §16 OQ-4 — ADR-0007 §9 under-listed this one) |
| `tender_acl_entries.fk_tae_tenant_membership` | synchronous I-15 membership-existence check, Tender-ACL → Core (§18.9) |
| `delegations` two composite membership FKs | synchronous I-15 check ×2 (both parties), Delegation → Core (§18.9) |

### 19.3 Initial deployment & rolling upgrades (retained)

The `cmd/migrate` Helm hook Job (pre-install/pre-upgrade, over `MIGRATION_DATABASE_URL`) runs before the new pods start, every release; it applies `outbox.ApplySchema` and then the business migrations (MIG-2). Department seeding (`001_seed_departments.sql`) is now a Catalog-seed concern — Core seeds only its own reference data. Rolling upgrades keep the zero-downtime contract (§13.3): additive changes only; constant-`DEFAULT` columns are single-step catalog-metadata adds; `NOT NULL` without a constant default is add-nullable → backfill → constrain; `UNIQUE`/FK additions use `NOT VALID` → `VALIDATE` (MIG-9b). These mechanics apply to **future** Core changes; the decomposition itself, being dev-stage, used none of them.

### 19.3a Go-live dependency — Audit Log admission (rev 2.51)

Audit Log's owners must admit `iam-org-membership` as an AL-5 producer in **each** target environment (dev, test, staging, production): its principal in Audit Log's `internalCallerPrincipals`, its namespace and pod label in `networkPolicy.internalCallers`, with this chart's `serviceAccount.name: iam-org-membership`. This is an Audit Log operational change; neither platform-audit nor this service can make it. **Rollout to an environment is blocked** until its admission is applied and verified from a pod (`audit.Client.Probe` returns `ProbeAdmitted`, not `ProbeAdmittedUnverified`). Without it every delivery is answered 401/403, `PlatformAuditNotAdmitted` fires, and entries queue in `pending_audit_entries` without reaching Audit Log.

### 19.4 Schema governance

Glue Schema Registry / `platform-schemagov`: the three `Delegation*` subjects were **removed** from Core's `iam-membership-events` registry (they now live on the Delegation Service's `iam-delegation-events`); **`MembershipRevoked`** and **`TenantMembershipsPurged`** subjects were **added** (§7.3, OQ-1 naming resolved). No other subject changed — every retained event keeps its schema.

### 19.5 Rollback

Revert the branch. Because nothing is deployed, there is no snapshot/replay concern; a dev environment holding throwaway data would re-seed from a one-time export if needed. This is the entire simplification the dev-stage free hand buys (ADR-0008 §11).

---

## 20. Operational Considerations

### 20.1 Outbox health

The `outbox-prune` CronJob (§13.1) calls platform-events' `outbox.Runner.PrunePublished` at 8-day retention, batch by batch until a short batch (rev 2.16 — it is not hand-rolled SQL). Records that exhaust `OUTBOX_MAX_ATTEMPTS` move to `outbox_dead_letters` and page (`IAMOrgMembershipOutboxDeadLetters`); replay is `outbox.Runner.ReprocessDeadLetters` or, selectively, `ReprocessDeadLettersWith` a `DLQFilter` (`docs/runbook-outbox-dead-letter.md`) — never hand-written SQL. A stuck ordered key (`IAMOrgMembershipOutboxOrderingBlocked`) and a growing backlog (`IAMOrgMembershipOutboxBacklog`, oldest pending > 5 min) alert separately (§9.2, §11.2). The DLQ↔recency-guard interaction (§16 A40/EVT-14) is unchanged: a redriven **lifecycle** event carries its original `time` and is correctly skipped as stale if a newer event advanced `last_event_at` — a post-redrive spike in `iam_org_membership_lifecycle_event_skipped_total` is expected, not an incident. Membership/outbox DLQ redrives are unaffected; only the two lifecycle-projection queues are subject to EVT-14.

### 20.2 RLS violation monitoring

`IAMCrossTenantRLSViolation` (`rate(iam_rls_violations_total{violation_type="cross_tenant_access"}[5m]) > 0` for 1m; Helm: `IAMOrgMembershipRLSCrossTenantAccess`, plus `IAMOrgMembershipRLSMissingGUC`) pages on-call. The counter is fed from `rls_violation_log` every 5 minutes by the exporter goroutine, so an alert can lag the violation by up to one tick. Normal operations produce zero violations; runbook `docs/runbook-rls-cross-tenant.md`. *(The monolith's §20.2 "Delegation expiry reliability" moved to the Delegation Service with the expiry CronJob.)*

### 20.3 Workflow Service dependency health (§8.8/§8.8.4)

Every user-removal, dept-demotion/removal, and resolution call blocks synchronously on `WorkflowClient` (WFI-7). A Workflow outage doesn't corrupt state (`503 workflow_service_unavailable`, no DB write, WFI-8) but stops admin-initiated removals/demotions from completing until it recovers — no cached fallback, no defer-and-retry; the caller retries. Watch `iam_org_membership_delegate_removal_blocked_total` (normal blocks) versus a spike in `503 workflow_service_unavailable` (a Workflow dependency issue, not an O&M fault).

### 20.4 Seat-limit signal, not an incident (§16 A10)

`409 seat_limit_reached` and a sustained `iam_org_membership_seat_limit_reached_total` rate are expected product behaviour, routed to the account's CSM/Billing contact, not on-call. The one page-worthy pattern: `seat_limit_reached` for a tenant whose `licensed_seats` should have just increased via a recent `TenantSeatsChanged` — check `billing-orgm-q` consumer lag and `processed_events` for the expected event ID.

### 20.5 Cross-service dependency & degradation matrix (§16 A35, extended by the decomposition)

Reads (I-8 hot path, list endpoints, I-15) have **no** synchronous cross-service dependency — Postgres + Valkey only — so authorization enrichment stays available even when every downstream dependency is down. The write/admin/login paths and their postures:

| Operation | Sync dependency | Posture | On dependency failure | Ref |
|---|---|---|---|---|
| Invite (P-6) | Realm Provisioner (`CreateInvitedUser`) | fail-closed | `503 realm_provisioner_unavailable`, no invite written | §8.10 |
| User removal / dept demotion·removal (P-8/P-10/P-11; I-5 makes no Workflow call, DEC-1) | Workflow (`GetDelegateImpact`) | fail-closed | `503 workflow_service_unavailable`, no change (WFI-8) | §8.8, §20.3 |
| — dept-scope precision leg (P-10/P-11) | Delegation (`dept-delegate`) | **degrade** | falls back to tenant-wide impact (correct, less precise) | §8.8.4, ADR-0008 §6.4 |
| Removal resolution (P-26) | Workflow (`ReassignDelegate`/`CancelByDelegate`, one call, no re-check) | fail-closed | `503`, aborted, no DB write | §8.8.3 |
| Suspension (P-7) | Workflow (`GetDelegateImpact`, advisory) | fail-open | suspend commits; advisory omitted (WFI-13) | §8.8.5 |
| `local_accounts_enabled` change (P-2) | Realm Provisioner (`PatchRealmConfig`) | fail-open + durable reconcile | commits; `realm_sync_pending`, `202`, reconciler converges | §16 A7/A58 |
| Invite compensation / revoke / expiry KC-cleanup | Realm Provisioner (`DeleteUser`) | async + durable reconcile | `kc_cleanup_pending`; `invitation-kc-cleanup` converges (PI-9) | §13.1, A34 |
| MFA reset (P-34) | Realm Provisioner (`ResetMFA`, RP-9) | fail-closed | `503 realm_provisioner_unavailable`, no `MFAReset` emitted — no reconciler for "eventually reset MFA" | §16 OQ-8/F6 |
| Effective-flags `planDefaults` (I-8 read-side) | Catalog (`GET /internal/plans`) | **cache + last-known-good** | warm cache → zero impact; cold + down → stale-if-error snapshot; **never blocks I-8** | §6.3, §18.7 |
| Department validity (admin/JIT writes) | Catalog (`GET /internal/departments`) | cache + last-known-good | admin/JIT write degrades; off I-8 | §18.7 |
| JIT resolution (I-10, login) | Group Mapping (`group-resolution`) | cache + **fail-open** | cold + down → empty resolution, `200` — that login gets no new JIT grants but never fails; existing memberships kept (`group_mapping_unavailable` is never returned, §17) | §8.5, §18.8 |
| Membership-create / role-grant service-account check (P-6/I-3, P-10/P-28) | Token Service (`IsServiceAccount`, TS-5) | **fail-open** | operation proceeds; the structural composite-FK bar (TR-8/DM-4) is the primary guarantee (AUTH-9) | §18.10 |
| Grant-time membership check (inbound I-15) | *(Core is the callee)* | — | Core down blocks new Tender-ACL/Delegation grants only; existing authz unaffected | §18.9 |

The decomposition's additions (the Catalog, Group Mapping and I-15 rows, plus the Token Service row added with AUTH-9) are all **cache-fronted, fail-open or degrade-gracefully** and **none is on I-8's read path** — the deliberate property of both ADRs (§14 in each). The fail-closed set is unchanged from the monolith (invite, removal/resolution).

### 20.6 Tenant-purge fan-out health (new)

`MembershipRevoked` (per-user removal) and `TenantMembershipsPurged` (tenant offboarding) drive asynchronous cascades in the Delegation, Tender-ACL, and Group-Mapping services (§15.2.2/§15.5). Core's obligation ends at emitting them to the outbox (at-least-once, EVT-10); each consumer runs its own `processed_events`-deduped cascade with its own DLQ. A consumer falling behind strands only **inert** rows for an already-removed user / offboarded tenant (ADR-0008 §6.5) — not a Core incident, but worth a cross-service dashboard so a wedged cascade consumer is visible.

### 20.7 Parked and waiting audit rows (rev 2.56)

platform-audit's runner parks a `pending_audit_entries` row (`failed`) when Audit Log permanently rejects it, the stored entry no longer validates, or the retry budget is spent (`PlatformAuditEntriesParked`); a row answered `422 UNKNOWN_ENTRY_TYPE` (`skew`) or `401`/`403` (`not_admitted`) waits and is retried, never parked (`PlatformAuditUnknownEntryType`, `PlatformAuditNotAdmitted`). The iam-org-membership on-call owns both. They are handled with the server binary's operator tool, run in a pod: `/iam-org-membership audit-admin list | list-waiting | requeue | discard | resolve` (`-waiting` selects waiting rows for `discard`/`resolve`). It wraps platform-audit's `ListFailed`/`ListWaiting`/`Requeue`/`Discard`/`Resolve`, which are strict and transactional: each change writes its own `config.audit_delivery.requeued`/`.discarded`/`.resolved` entry attributed to `-operator`, so `-operator`, `-reason` (1..512 bytes, no personal data — the entry is never redacted) and at least one selector are required. The tool uses the runner's pool (`SYSTEM_DATABASE_URL`, `org_membership_migrator`, BYPASSRLS, PgBouncer mode) and refuses to run without it; it registers no metrics and starts no runner. Exit codes: 0 done, 1 operation failed, 2 usage. Procedure: `docs/observability/runbooks.md` (*Parked and waiting audit rows*). Rows are never edited by hand.

---

## 21. Performance Considerations

### 21.1 Hot path (AuthZ Enrichment)

Cache hit < 1 ms (Valkey GET + deserialize). Cache miss < 30 ms: a single **four-table** join (`tenant_memberships ⋈ tenants ⋈ tenant_roles ⋈ dept_memberships`) covered by partial indexes on `tenant_memberships`, `dept_memberships`, `tenant_roles`, and `tenants`. Dropping the `delegations` join (ADR-0008 §14) removed a table, a `LEFT JOIN`, and an `array_agg` from the query — the plan is strictly smaller than the monolith's, so p99 can only improve, and the `om:memberships` cache no longer needs invalidation on delegation writes (a whole eviction class disappears). PgBouncer transaction pooling: 4 replicas × 15 conns = 60 concurrent DB slots → ~4000 RPS at 15 ms avg, well above the 500 RPS SLO.

### 21.2 List endpoints

Unchanged. `GET /api/v1/tenants/:id/members` (P-4, keyset-paginated, §16 A4) served from Postgres on every call (the CACHE-10 page-1 cache was never built); `ORDER BY created_at, id LIMIT $limit+1` index-covered by `idx_tm_tenant_created (tenant_id, created_at, id) WHERE deleted_at IS NULL`, so any page costs the same as page 1.

### 21.3 Group-mapping JIT resolution

The resolution itself now happens in the Group-Mapping Service; Core's cost is one intra-mesh `POST /internal/tenants/:id/group-resolution` on a cache miss, then the local UPSERT of the resolved set. The result is cached in `om:grm`/`om:gdm`/`om:gtrm` (TTL 600 s), so repeat logins for the same tenant pay only Valkey cost — the mappings change at admin cadence (rare), so the 600 s TTL absorbs the overwhelming majority of logins (ADR-0007 §6.2). A genuine miss adds one round trip budgeted ≤50 ms p99 on the 600–800 ms login flow — two orders of magnitude of headroom versus I-8.

### 21.4 Delegation index design — relocated

The delegation request-path and expiry indexes (`idx_delegations_delegator`, `idx_delegations_ends_at`, `idx_delegations_review_due`) moved to the **Delegation Service LLD** with the `delegations` table (§4 relocation note). Core no longer indexes or joins delegation data on any path — the single most consequential performance effect of the decomposition on Core, since it shrank the I-8 hot-path join (§21.1).

### 21.5 Seat-cap count query (§16 A10)

Unchanged. SEAT-1's active-member count (`SELECT count(*) FROM tenant_memberships WHERE tenant_id=$1 AND deleted_at IS NULL AND status='active'`) is covered by the pre-existing `idx_tm_status (tenant_id, status) WHERE deleted_at IS NULL` — no new index needed.

---

---

## Appendix — Compatibility Gap Fixes (2026-09-15)

Cross-service compatibility audit of `iam-org-membership` against all four dependency services identified 18 gaps. The following fixes were applied directly to this service.

### Fix 1 — TenantRealmReady Consumer Reads Correct Fields (Gap 1)

**Problem:** org_membership's `TenantRealmReady` consumer was reading `"realm_id"` and `"realm_type"` fields that did not exist in Realm Provisioner's frozen `TenantRealmReadyPayload`. Every delivery silently blanked `tenants.realm_id` and `tenants.realm_type`.

**Fix (this service):** Consumer now reads `"realm_id"` and `"realm_type"` directly after Realm Provisioner added these fields to its payload.

**Corresponding fix in Realm Provisioner:** `TenantRealmReadyPayload` now includes `realm_id` and `realm_type`.

**Files changed:**
- `internal/adapter/inbound/consumer/membership_event_consumer.go` — `TenantRealmReady` case updated to read `realm_id` and `realm_type` from payload

---

### Fix 2 — DirectPaidSignup Consumer Reads plan (Gap 2)

**Problem:** `DirectPaidSignup` handler read `plan` from a payload that never had that field. Result was always a silent fallback to `prevPlan` (trial plan).

**Fix (this service):** Consumer reads `plan` directly now that Realm Provisioner adds it to `DirectPaidSignupPayload`.

**Files changed:**
- `internal/adapter/inbound/consumer/membership_event_consumer.go` — `DirectPaidSignup` case updated with Gap-2 fix comment

---

### Fix 3 — Delegation Check Timeout Raised + Startup Warning (Gap 8)

**Problem:** `DELEGATION_BASE_URL` was missing from some environments; default timeout of 300ms was too tight for the DLG-I3 dept-scope lookup during member removal. Under load, org_membership fell back to tenant-wide impact scoping more often than intended.

**Fix:**
- Default timeout raised from 300ms to 1000ms
- Startup `WarnContext` log added when `DELEGATION_BASE_URL` is not set

**Files changed:**
- `internal/adapter/outbound/delegationcheck/http_client.go` — timeout `300ms` → `1000ms`; startup warn added in `New()`

---

### Fix 4 — x-tenant-id Comment for CAT-I1/CAT-I2 (Gap 11)

**Problem:** Outbound calls to Catalog Service sent `x-tenant-id: uuid.Nil` as a placeholder because the service has no tenant concept but the middleware requires the header. This was a workaround with no documentation.

**Fix:** Added a detailed comment explaining the workaround, the risk, and a TODO.

**Files changed:**
- `internal/adapter/outbound/catalogadmin/http_client.go` — `setInternalHeaders` comment updated

---

### Fix 5 — DepartmentCatalogChanged Full Event Architecture (Gap 12)

> **Status update (rev 2.39).** The history below is kept as written. Since then iam-catalog-admin built the publisher side (`DepartmentCatalogChanged` and `PlanCatalogChanged` on `iam-catalog-events`), and rev 2.39 made `catalog-orgm-q` the one catalog queue (§7.1), required in staging and production. What is still open is infrastructure only: SRE/platform Terraform creates `catalog-orgm-q` with the filter `[DepartmentCatalogChanged, PlanCatalogChanged]` (Catalog's example lists only the first).

**Problem:** Catalog writes took up to 11 minutes to propagate to org_membership's `om:departments` cache (60s cat:departments + 600s om:departments TTL chain). TL Decision: Option C — add a `DepartmentCatalogChanged` event.

**This service — consumer side (done and tested, but still inert):**
- Added `internal/adapter/inbound/consumer/catalog_consumer.go` — clears `om:departments` + `om:departments:stale` on every `DepartmentCatalogChanged` event
- Wired in `cmd/server/main.go` on `SQS_CATALOG_ORGM_QUEUE_URL`
- **Corrected 2026-09-20**: now has real test coverage (`catalog_consumer_test.go`, 5 tests covering dedup/unknown-type/invalid-id/cache-error paths) — the earlier "no test coverage" claim is stale. Still inert until `SQS_CATALOG_ORGM_QUEUE_URL` is set and something upstream actually publishes `DepartmentCatalogChanged` — neither is true today
- **Also added 2026-09-20**: the `catalog-orgm-q`/`DepartmentCatalogChanged` channel was missing from `api/asyncapi.yaml` entirely despite the consumer code existing — added (`sqsCatalogOrgm` server, `catalogOrgmQueue` channel, `consumeCatalogOrgm` operation, `DepartmentCatalogChanged` message + envelope/payload schemas, plus the matching `internal/adapter/outbound/eventbus/schemas/department_catalog_changed.json`). The payload schema is deliberately a minimal open placeholder (`additionalProperties: true`, no fields) — `catalog_consumer.go` doesn't decode any field, and iam-catalog-admin has not defined a real contract (see below), so inventing field names would be fabrication, not documentation. Verified against a real `schema-gov` validation run (locally-cached image, not the CI-pinned one — see the two caveats after the status table below) — passes every applicable pass.

**Catalog Admin — publisher side (corrected 2026-09-17: nothing exists yet):**

This section previously claimed the publisher side's architecture was done
(`port.EventNotifier`, `NoopEventNotifier`, `notify()` call sites, Terraform
IaC). Verified against `iam-catalog-admin`'s actual source: none of it
exists — zero matches for `EventNotifier`/`DepartmentCatalogChanged`/
`notify()` anywhere in that repo, and no `deploy/messaging/` Terraform in
either repo. See `gap_doc/pending_gap_sep15.md` Gap 12 for the corrected
status table and the full remaining scope (infra Terraform + `port.EventNotifier`
+ `NoopEventNotifier` + `DepartmentService` call sites + `main.go` wiring +
`SNSEventNotifier`, all still to be built in `iam-catalog-admin`).

**Remaining — full publisher side, infra, and this service's test coverage:**

| What | Who | Status |
|------|-----|--------|
| `port.EventNotifier` interface + `NoopEventNotifier` in catalog-admin | Catalog developer | ⏳ Not started |
| `DepartmentService` calls `notify()` after every write | Catalog developer | ⏳ Not started |
| `main.go` wired with `NoopEventNotifier` | Catalog developer | ⏳ Not started |
| Apply `deploy/messaging/sns_infrastructure.tf.example` | Infra team | ⏳ Not started (file does not exist yet) |
| `SNSEventNotifier` impl in catalog-admin | Catalog developer | ⏳ After SNS_TOPIC_ARN |
| Set `SNS_TOPIC_ARN` in catalog-admin Helm | DevOps | ⏳ After infra |
| Set `SQS_CATALOG_ORGM_QUEUE_URL` in this service Helm | DevOps | ⏳ After infra |
| Test coverage for `catalog_consumer.go` | This service's developer | ✅ Done 2026-09-20 (`catalog_consumer_test.go`) |

**Two schema-governance caveats found while adding the AsyncAPI declaration (2026-09-20), confirmed real by a real CI run against the pinned `platform-schemagov:0.4` image (2026-09-21 rev 2.8), one fixed cleanly, one over-corrected then fixed properly (rev 2.9):**
1. Pass 5's "Open-schema guard" rejects `additionalProperties: false` on any event schema — **but only 14 of the 28 events (the *consumed*, other-service-owned ones) are supposed to be open**; the other 14 (this service's own *produced* events) were at this point deliberately CLOSED per §16 OQ-6 ("Resolved") and `asyncapi.yaml`'s own `x-forward-compatibility` block, which explicitly forbade flipping them without an org-wide decision. Rev 2.8 missed this distinction and flipped all 28 to `true`. Rev 2.9 reverted the 14 produced schemas back to `false` and, at the actual root cause, added an explicit `additionalProperties: true` to the 14 consumed schemas' `asyncapi.yaml` components (previously left implicitly unset, which `schema-gov extract` was defaulting to `false` on regeneration). **Superseded 2026-09-21 (rev 2.11)**: the org-wide decision this section says Pass 5 was blocked on was made — the CLOSED-schema architecture is reversed to OPEN, all 14 produced schemas now correctly declare `additionalProperties: true`, and Pass 5 passes clean for the first time. See rev 2.11's changelog entry and OQ-6 for the current, final state; this note is kept for the historical record of how the conflict was discovered.
2. `api/asyncapi.yaml` references `mfa_reset.json` (via schema-gov's own snake_case derivation from `MFAReset`/`MFAResetPayload`, not a literal filename string anywhere in the spec), but the committed schema file was named `mfareset.json` (no underscore) — traced to a real prior commit (`0f74f29 fix: sync event schemas with schema-gov extract 0.4`). Renamed the file to `mfa_reset.json`; updated `glue_codec.go`'s `schemaFileNames` map (production event-type lookup) and every other reference (`scripts/init-floci.sh`, `.github/scripts/stage-produced-event-schemas.sh`, `glue_codec_fs_test.go`, `glue_codec_test.go`, `test/unit/domain_test.go`) to match. This part of rev 2.8 was correct and needed no follow-up.

---

### Summary of All 18 Gaps

| Gap | Description | Status |
|-----|-------------|--------|
| 1 | TenantRealmReady field names | ✅ Fixed (both services) |
| 2 | DirectPaidSignup missing plan | ✅ Fixed (both services) |
| 3 | trial_ends_at type mismatch | ✅ Fixed in Realm Provisioner |
| 4 | x-tenant-id workaround I-16 | ✅ Documented |
| 5 | Suspend phase silent skip | ✅ Fixed in Realm Provisioner |
| 6 | SNS subscription delegation-cascade-q | ✅ Terraform IaC added in Delegation |
| 7 | ScrubTenant doc mismatch | ✅ Fixed in Delegation docs |
| 8 | Delegation timeout 300ms | ✅ Fixed in this service |
| 9 | Metrics caller = unknown | ✅ Fixed in Delegation |
| 10 | DepartmentResponse.ID type | ✅ Fixed in Catalog Admin |
| 11 | x-tenant-id workaround CAT | ✅ Documented in this service |
| 12 | DepartmentCatalogChanged event | ✅ Both catalog events are published by iam-catalog-admin and consumed on `catalog-orgm-q` (rev 2.39: `PlanCatalogChanged` handled there too, `SQS_CATALOG_ORGM_QUEUE_URL` required in staging/prod). Remaining: SRE provisions the queue; Catalog's Terraform example must widen the filter to `PlanCatalogChanged` |
| 13 | Tracing broken | ✅ Verified working (no code change) |
| 14 | SNS subscription groupmap-q | ✅ Terraform IaC added in Group Mapping |
| 15 | Glue header decode | ✅ Fixed in Group Mapping; this service's own consumers likewise strip the header now (platform-events' `events.GlueDecodeCodec` via `WithConsumerCodec`, rev 2.12) |
| 16 | gm:departments stale cache | ✅ Fixed in Group Mapping |
| 17 | Module name wrong | ✅ Fixed in Group Mapping |
| 18 | Cache propagation comment | ✅ Fixed in Group Mapping |
