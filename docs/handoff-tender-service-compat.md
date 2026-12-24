# Hand-off: tender-service — Compatibility Items from iam-org-membership Audit

**From:** iam-org-membership team  
**To:** tender-service team  
**Date:** 2026-12-24  
**Relates to:** Cross-service compatibility check (Core `main` @ `b4d9616` vs Tender `main` @ `1939888`)

---

## Summary

The Core ↔ Tender contract is structurally correct — route paths, auth headers, and event type strings all align. **ADR-0009 (Company Defined Roles) does not affect Tender** — all Tender↔Core interactions use department roles (`preparator`/`reviewer`/`approver`) which are an unchanged fixed enum.

Four gaps were found and fixed on Core's side. Two gaps remain on the Tender side.

---

## What Core Already Fixed

| Item | Fix applied in Core |
|---|---|
| `TenantStateChanged` missing from `membership-tender-q` SNS filter | Added to `sqsMembershipTender` server description and fan-out table in `api/asyncapi.yaml`. Tender departure state machine now has correct documentation. **Tender must update their deployed SQS filter policy** (see Gap 1 below). |
| `DepartmentMembership{Granted,Revoked}` in filter but no Tender handler | Removed from Core's asyncapi documentation. Tender team should remove from their deployed SQS filter policy (see Gap 1 below). |
| Tender not admitted to `GET */eligibility` (I-19) in Istio AuthorizationPolicy (B24) | Added `"*/eligibility"` to `tenderCaller` rule in `authorizationpolicy.yaml`. Access matrix test updated. |
| Tender not admitted to `GET */members` (C-IAM-5) in Istio AuthorizationPolicy (B25) | Added `"*/members"` to `tenderCaller` rule in `authorizationpolicy.yaml`. Access matrix test updated. |

---

## Gap 1 — Update SQS filter policy on `membership-tender-q` (ACTION REQUIRED)

**Severity:** High — data retention risk  
**Owner:** Tender team (Tender owns this queue)

### What happened

Tender's departure state machine (`departure.go:36`) handles `TenantStateChanged` to advance tenant departure states (`window_open` → `window_closed` → destruction). Without this event arriving on `membership-tender-q`, the departure flow never triggers and tenant data is never destroyed on cancellation.

Core's asyncapi has been corrected. The **actual SQS subscription filter policy** is owned and deployed by the Tender team and must be updated separately.

### Current filter (wrong)
```json
{"EventType": ["MembershipRevoked", "DepartmentMembershipGranted", "DepartmentMembershipRevoked", "TenantMembershipsPurged"]}
```

### Correct filter (update to this)
```json
{"EventType": ["MembershipRevoked", "TenantStateChanged", "TenantMembershipsPurged"]}
```

### Changes
- **Add:** `TenantStateChanged` — required for departure state machine
- **Remove:** `DepartmentMembershipGranted` — Tender has no consumer handler (Tender LLD §6.2.1.32)
- **Remove:** `DepartmentMembershipRevoked` — same reason; messages were silently dropped

### Where to update
Tender's SQS subscription Terraform/CloudFormation or messaging infra config — wherever `membership-tender-q`'s SNS subscription filter policy is defined.

---

## Gap 2 — Platform library version upgrades

**Severity:** Low  
**Owner:** Tender team

| Library | Tender | Core | Action |
|---|---|---|---|
| `platform-gincommon/v2` | `v2.12.0` | `v2.13.1` | Bump to `v2.13.1` |
| `platform-events/v2` | `v2.5.0` | `v2.7.0` | Bump to `v2.7.0` |
| `platform-pgcommon/v2` | `v2.2.1` | `v2.2.1` | ✓ Already aligned |

`platform-gincommon` governs header parsing (identity bridge, `x-tenant-id`, `x-tenant-roles`) on both sides of Tender's calls to Core. `platform-events` governs the `membership-tender-q` consumer envelope parsing and Glue codec — Core publishes at `v2.7.0` while Tender consumes at `v2.5.0`.

```bash
# In tender-service go.mod, update:
github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2  v2.12.0  →  v2.13.1
github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2     v2.5.0   →  v2.7.0

# Then run:
go mod tidy
go build ./...
make test-unit
```

---

## Gap 3 — asyncapi.yaml schema copies out of sync

**Severity:** Low — documentation only, no runtime impact  
**Owner:** Tender team

Tender's `asyncapi.yaml` contains consumed schema copies that differ from Core's authoritative schemas:

### `MembershipRevokedPayload`

| Field | Core's schema | Tender's asyncapi |
|---|---|---|
| `tenant_id` | `required` | `required` ✓ |
| `user_id` | `required` | **not in `required[]`** ← fix this |
| `actor_id` | optional | optional ✓ |

Tender's consumer code **correctly** treats missing `user_id` as a poison message (`ErrPoison`) — so there's no runtime breakage. But the asyncapi is misleading for anyone reading it.

**Fix:** Add `"user_id"` to `required` in Tender's `asyncapi.yaml` `MembershipRevokedPayload` schema.

### `TenantStateChangedPayload`

| Field | Core's schema | Tender's asyncapi |
|---|---|---|
| `previous_status` | `required` | missing |
| `plan` | `required` | missing |
| `previous_plan` | `required` | missing |
| `cause` | `required` | missing |
| `user_id` | not present | **spurious field** |

**Fix:** Sync Tender's `TenantStateChangedPayload` schema to Core's authoritative `tenant_state_changed.json`. Remove the spurious `user_id` field. Add the 4 missing required fields.

---

## For Reference — Core API contracts Tender calls

| Route | Method | Purpose | Admitted in AuthorizationPolicy? |
|---|---|---|---|
| `/api/v1/internal/tenants/:id/departments` (I-20) | GET | Active department list | ✅ Yes |
| `/api/v1/internal/tenants/:id/owner-contact` (I-22) | GET | Owner user IDs | ✅ Yes |
| `/api/v1/internal/tenants/:id/members/:user_id/eligibility` (I-19) | GET | Assignee eligibility check | ✅ Yes (fixed 2026-12-24, B24) |
| `/api/v1/internal/tenants/:id/members?role_id=<uuid>` (C-IAM-5) | GET | Role holder lookup | ✅ Yes (fixed 2026-12-24, B25) |

Auth headers required on all calls:
```
x-user-id:     iam-system   (UUID 00000000-0000-0000-0000-0000000000a1 for iam-system calls)
x-tenant-id:   <tenant UUID>
x-tenant-roles: iam-system
```

---

## Done When

- [ ] `membership-tender-q` SQS filter policy updated: add `TenantStateChanged`, remove `DepartmentMembership{Granted,Revoked}`
- [ ] `platform-gincommon/v2` bumped to `v2.13.1`
- [ ] `platform-events/v2` bumped to `v2.7.0`
- [ ] `go mod tidy` run, `go.sum` committed
- [ ] `asyncapi.yaml` `MembershipRevokedPayload.required` includes `user_id`
- [ ] `asyncapi.yaml` `TenantStateChangedPayload` synced to Core's schema

---

*Prepared by iam-org-membership team — 2026-12-24*
