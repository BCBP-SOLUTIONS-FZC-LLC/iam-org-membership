# IAM Org & Membership — Error Code Catalogue

All error responses use `Content-Type: application/problem+json` (RFC 9457).
Every response body contains `type`, `title`, `status`, `detail`, `code` (the
value from this table), `traceId`, and `tenantId` (tenant-scoped routes only).

Error codes are defined as Go constants in
`internal/adapter/inbound/http/apierrors/codes.go`. Type URIs are assembled by
`platform-gincommon`'s `problem.Type.URI` with
`DefaultTypeBase = "https://errors.company.com"`.

---

## 400 Bad Request

| Code | Type URI | Meaning |
|---|---|---|
| `VALIDATION_ERROR` | `https://errors.company.com/platform/validation-failed` | Malformed or missing request field |
| `NO_MUTABLE_FIELD` | `https://errors.company.com/platform/bad-request` | PATCH body contained no recognised mutable field |
| `INVALID_ROLE` | `https://errors.company.com/platform/bad-request` | Unknown role code or `member` on a path that requires an explicit role |
| `INVALID_ROLE_LEVEL` | `https://errors.company.com/platform/bad-request` | Department role level not in `preparator`/`reviewer`/`approver` |
| `INVALID_TARGET_PLAN` | `https://errors.company.com/platform/bad-request` | I-18: `target_plan` absent or not a recognised plan code |
| `invalid_status_filter` | `https://errors.company.com/platform/bad-request` | O-8: `status` query param is not a recognised subscription status |
| `invalid_plan_filter` | `https://errors.company.com/platform/bad-request` | O-8: `plan` query param is not a lower-case token ≤ 32 chars |
| `invalid_ownerless_filter` | `https://errors.company.com/platform/bad-request` | O-8: `ownerless` query param is not `true` or `false` |
| `invalid_query` | `https://errors.company.com/platform/bad-request` | O-8: `q` query param exceeds 100 characters |

---

## 401 Unauthorized

| Code | Type URI | Meaning |
|---|---|---|
| `MISSING_IDENTITY_HEADERS` | `https://errors.company.com/platform/unauthorized` | Required `x-user-id` or `x-tenant-id` header absent |
| `AMBIGUOUS_IDENTITY_HEADERS` | `https://errors.company.com/platform/unauthorized` | An identity header was sent more than once (LLD §17) |

---

## 403 Forbidden

| Code | Type URI | Meaning |
|---|---|---|
| `INSUFFICIENT_ROLE` | `https://errors.company.com/platform/forbidden` | Caller role does not meet the route's requirement |
| `CANNOT_REMOVE_OWNER` | `https://errors.company.com/platform/forbidden` | Cannot remove the last owner via the members endpoint |
| `TENANT_TRIAL_EXPIRED` | `https://errors.company.com/platform/forbidden` | Trial period has ended; API access refused (TRIAL-4) |
| `TENANT_SUSPENDED` | `https://errors.company.com/platform/forbidden` | Tenant is suspended (billing lapse or operator action) |
| `TENANT_READ_ONLY` | `https://errors.company.com/platform/forbidden` | Tenant is in `cancelled` state; only reads allowed |
| `MEMBER_SUSPENDED` | `https://errors.company.com/platform/forbidden` | Caller's membership is suspended; access paused (OM-1) |
| `SERVICE_ACCOUNT_NOT_GRANTABLE` | `https://errors.company.com/platform/forbidden` | AUTH-9: target is an automation principal, cannot be enrolled or granted a role |

---

## 404 Not Found

| Code | Type URI | Meaning |
|---|---|---|
| `TENANT_NOT_FOUND` | `https://errors.company.com/platform/not-found` | Tenant does not exist or is offboarded |
| `MEMBER_NOT_FOUND` | `https://errors.company.com/platform/not-found` | User is not a member of the tenant |
| `DEPARTMENT_NOT_FOUND` | `https://errors.company.com/platform/not-found` | Department does not exist or is not activated for the tenant |
| `INVITATION_NOT_FOUND` | `https://errors.company.com/platform/not-found` | Pending invitation not found |
| `PLAN_NOT_FOUND` | `https://errors.company.com/platform/not-found` | Plan code not recognised (Catalog Service returned nothing) |
| `ROUTE_NOT_FOUND` | `https://errors.company.com/platform/not-found` | No route registered for this path |

---

## 405 Method Not Allowed

| Code | Type URI | Meaning |
|---|---|---|
| `METHOD_NOT_ALLOWED` | `https://errors.company.com/platform/method-not-allowed` | Route exists but the HTTP method is not registered |

---

## 409 Conflict

| Code | Type URI | Meaning |
|---|---|---|
| `CONFLICT` | `https://errors.company.com/platform/conflict` | Generic conflict (use specific codes below where available) |
| `OPTIMISTIC_LOCK_CONFLICT` | `https://errors.company.com/platform/conflict` | `record_version` mismatch — retry with the current version |
| `SLUG_ALREADY_TAKEN` | `https://errors.company.com/platform/conflict` | Workspace slug already in use |
| `MEMBER_ALREADY_EXISTS` | `https://errors.company.com/platform/conflict` | User is already a member of the tenant |
| `DEPT_MEMBERSHIP_ALREADY_EXISTS` | `https://errors.company.com/platform/conflict` | User is already in this department |
| `WORKFLOW_RESOLUTION_REQUIRED` | `https://errors.company.com/platform/conflict` | Active workflows must be resolved before the user can be removed; `active_workflows` extension field lists them |
| `SEAT_LIMIT_REACHED` | `https://errors.company.com/platform/conflict` | Plan's licensed seat count is exhausted; `licensed_seats` extension field gives the limit |
| `INVITATION_ALREADY_EXISTS` | `https://errors.company.com/platform/conflict` | A pending invitation for this email already exists |
| `TENANT_OFFBOARDED` | `https://errors.company.com/platform/conflict` | Tenant has been offboarded; no mutations allowed |
| `DEPARTMENT_ALREADY_ACTIVATED` | `https://errors.company.com/platform/conflict` | Department is already activated for the tenant |
| `ROLE_ALREADY_GRANTED` | `https://errors.company.com/platform/conflict` | Tenant-level role already held by the user |
| `MEMBER_NOT_ACTIVE` | `https://errors.company.com/platform/conflict` | Membership is not in `active` state |
| `TRIAL_ALREADY_USED` | `https://errors.company.com/platform/conflict` | CR-4: email address has already been used to start a trial |

---

## 422 Business Rule Violation

| Code | Type URI | Meaning |
|---|---|---|
| `CANNOT_DELETE_SYSTEM_DEPARTMENT` | `https://errors.company.com/platform/business-rule-violation` | System departments cannot be deleted |
| `DEPARTMENT_NOT_ACTIVE_FOR_TENANT` | `https://errors.company.com/platform/business-rule-violation` | Department is not activated for this tenant |
| `DEPARTMENT_RETIRED` | `https://errors.company.com/platform/business-rule-violation` | Department has been retired in the Catalog; new activations and assignments refused (TD-1/TD-2/TD-6) |
| `DEPARTMENT_DEACTIVATED` | `https://errors.company.com/platform/business-rule-violation` | Department has been deactivated for the tenant |
| `INVALID_ACTION` | `https://errors.company.com/platform/business-rule-violation` | Requested action is not valid in the current state |
| `INVALID_REPLACEMENT` | `https://errors.company.com/platform/business-rule-violation` | Replacement target is invalid for the requested operation |
| `INVALID_OWNER_CANDIDATE` | `https://errors.company.com/platform/business-rule-violation` | Proposed new owner does not meet ownership eligibility criteria |
| `INVALID_PLAN` | `https://errors.company.com/platform/business-rule-violation` | Plan code not valid for the requested operation |
| `INVALID_REALM_TYPE` | `https://errors.company.com/platform/business-rule-violation` | Realm type not valid for the requested operation |
| `ASSIGNEE_INELIGIBLE` | `https://errors.company.com/platform/business-rule-violation` | I-19: user does not meet the assignee eligibility criteria |
| `FIELD_IMMUTABLE` | `https://errors.company.com/platform/business-rule-violation` | Attempted mutation of a field that cannot be changed after creation |
| `SYSTEM_NAME_IMMUTABLE` | `https://errors.company.com/platform/business-rule-violation` | System department name cannot be changed |
| `SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED` | `https://errors.company.com/platform/business-rule-violation` | System departments cannot be retired |
| `LAST_OWNER_REMOVAL` | `https://errors.company.com/platform/business-rule-violation` | Cannot remove the last tenant owner; promote another member first |

---

## 429 Too Many Requests

Extension field `retry_after_seconds` is present on all 429 responses.

| Code | Type URI | Meaning |
|---|---|---|
| `REINVITE_TOO_SOON` | `https://errors.company.com/platform/rate-limit-exceeded` | Invitation resend requested before the cooldown window expired |
| `INVITE_RATE_LIMITED` | `https://errors.company.com/platform/rate-limit-exceeded` | Per-tenant invitation rate limit exceeded |

---

## 501 Not Implemented

| Code | Type URI | Meaning |
|---|---|---|
| `DEPARTMENT_SERVICE_UNAVAILABLE` | `https://errors.company.com/platform/not-implemented` | I-20: `DepartmentService` port was not wired in this deployment |

---

## 503 Service Unavailable

| Code | Type URI | Meaning |
|---|---|---|
| `DB_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Primary database unreachable or pool exhausted |
| `CACHE_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Valkey cache unreachable (advisory-only; most paths degrade gracefully) |
| `WORKFLOW_SERVICE_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Workflow Service unreachable during delegate-impact gate (§8.8) |
| `REALM_PROVISIONER_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Realm Provisioner unreachable |
| `REQUEST_TIMEOUT` | `https://errors.company.com/platform/service-unavailable` | Request deadline expired during a database or downstream call; retryable |
| `CATALOG_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Catalog Service unreachable with no cached fallback (not fail-open — §9.3) |
| `GROUP_MAPPING_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Group Mapping Service unreachable (I-10 JIT; fails open in practice) |
| `DEPENDENCY_UNAVAILABLE` | `https://errors.company.com/platform/service-unavailable` | Generic dependency unavailable |

---

## Unexpected errors (500)

Unexpected errors return `code: INTERNAL_ERROR` with no internal details in `detail`
(`https://errors.company.com/platform/internal-error`). Panics are caught by
`platform-gincommon`'s recovery middleware and also produce a 500 with no leak.

---

## Extension fields

Certain error codes carry additional RFC 9457 §3.2 extension members:

| Field | Present on |
|---|---|
| `active_workflows` | `WORKFLOW_RESOLUTION_REQUIRED` |
| `licensed_seats` | `SEAT_LIMIT_REACHED` |
| `record_version` | `OPTIMISTIC_LOCK_CONFLICT` |
| `retry_after_seconds` | `REINVITE_TOO_SOON`, `INVITE_RATE_LIMITED` |
