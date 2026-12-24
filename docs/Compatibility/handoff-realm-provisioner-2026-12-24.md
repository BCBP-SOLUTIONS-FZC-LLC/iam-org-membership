│ 4   │ iam-workflow          │ ❌ NOT YET │ —     │ Still pending                                                                              │ # Compatibility Hand-off: Org & Membership → Realm Provisioner
## ADR-0009 + Full Contract Audit

| Field | Value |
|---|---|
| **From** | IAM / Realm Provisioner team |
| **To** | IAM / Org & Membership team |
| **Date** | 24 December 2026 |
| **Priority** | 🟢 Informational — one RP bug fixed; no O&M code changes required |

---

## Compatibility Summary

| Area | Status | Detail |
|---|---|---|
| I-8 `GET /users/:id/memberships` — `roles`, `role_ids`, `departments[].role_level` | ✅ Compatible | RP reads all three fields correctly; `role_ids []uuid.UUID` ADR-0009 field decoded |
| I-16 `GET /subscription-lapses` — response shape + auth | ✅ Compatible | RP sends `x-tenant-id: uuid.Nil` (cross-tenant, no real scope); O&M ignores it |
| I-23 `PUT /tenants/:id/automation-principal` — body `{keycloak_sub}`, 204/404 | ✅ Compatible | RP sends `{"keycloak_sub": "<uuid>"}`, handles 404 silently (expected race) |
| PUB-1 `GET /public/tenants/resolve?identifier=` — `{found, realm}` | ✅ Compatible | RP reads `found` + `realm` only; no auth headers sent |
| `GET /internal/tenants/:id/roles/:role_id/members` (ADR-0009 §5) | ✅ Compatible | RP now calls the correct path (see Gap 1 below — fixed 2026-12-24) |
| `membership-realm-q` events consumed by RP | ✅ Compatible | All 4 event schemas match (TenantRoleGranted, TenantRoleRevoked, DepartmentMembershipGranted, DepartmentMembershipLevelChanged) |
| `tenant-realm-q` TrialStarted consumed by RP | ✅ Compatible | Schema matches; RP reads `tenant_id`, `plan`, `trial_ends_at` |
| All 9 RP events on `tenant-orgm-q` | ✅ Compatible | O&M's filter and projections confirmed; `TenantSuspended.source` always set |

---

## Gap Fixed in `iam-realm-provisioner` (2026-12-24)

### `ListRoleHolders` was calling the wrong URL

**Root cause:** RP's `ListRoleHolders` (ADR-0009 Option C, catalog fan-out) was calling:
```
GET /api/v1/internal/tenants/:id/members?role_id=<uuid>    ← I-21, notification-system only
```
As of O&M rev 2.74, I-21 is restricted to `notification-system`. RP sends `iam-system` → **403 on every fan-out call**. Every `RoleCatalogChanged` event that triggered a Keycloak MFA sync for role holders was silently failing.

**Correct ADR-0009 route** (`iam-system`, O&M rev 2.72+):
```
GET /api/v1/internal/tenants/:id/roles/:role_id/members    ← ListMembersByRoleID
```
Returns `{members:[{user_id, role_id, role_name, granted_at}]}` ✅

**Files changed in `iam-realm-provisioner`:**

| File | Change |
|---|---|
| `internal/adapter/outbound/orgmembership/client.go` | URL changed from `/members?role_id=` to `/roles/:role_id/members`; comment updated |
| `internal/core/port/org_membership_client.go` | Docstring updated with correct route |
| `internal/adapter/outbound/orgmembership/client_test.go` | Test assertions updated: path-segment URL, empty query string |

**All 21 unit-test packages pass after the fix.**

---

## No Action Required in `iam-org-membership`

All routes RP depends on are already implemented and tested in O&M:

| Route | O&M handler | Status |
|---|---|---|
| `GET /internal/tenants/:id/roles/:role_id/members` | `InternalHandler.ListMembersByRoleID` | ✅ Implemented (ADR-0009 hand-off §5) |
| `PUT /internal/tenants/:id/automation-principal` | `InternalHandler.SetAutomationPrincipal` | ✅ Implemented (I-23) |
| `GET /users/:id/memberships` with `role_ids` | `AuthZService.FindMembershipProjection` | ✅ Implemented (`RoleIDs []uuid.UUID` in `MembershipProjectionRow`) |
| `GET /subscription-lapses` | I-16 handler | ✅ Implemented |
| `GET /public/tenants/resolve` | PUB-1 handler | ✅ Implemented |

---

## For Reference — RP Event Contracts O&M Consumes (`tenant-orgm-q`)

| Event | RP always sends | O&M projection |
|---|---|---|
| `TenantSuspended` | `source ∈ {billing_lapse, operator}` | Sets `suspension_source`; on `billing_lapse` also sets `cancelled_at` |
| `TenantReactivated` | `source=operator` (from RP-10) | Clears `suspension_source`, sets `status=active` |
| `TenantIdentityProvisioned` | `tenant_id, owner_user_id, slug, name, plan` | Backstop I-1 if no row yet |
| `TenantRealmReady` | `tenant_id, realm, keycloak_shard` | Sets `realm_id`, `realm_type=dedicated`, `keycloak_shard` |
| All 9 RP events | — | Subscribed via `tenant-orgm-q` catch-all filter |

---

*Hand-off prepared by IAM / Realm Provisioner team — 24 December 2026*
