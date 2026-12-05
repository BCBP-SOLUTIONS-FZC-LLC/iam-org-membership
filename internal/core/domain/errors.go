// Package domain holds the core entity types, value objects, and error
// catalogue for the Org & Membership service. It imports nothing outside the
// standard library and third-party value libraries — no framework, no
// adapter, no infrastructure. See LLD §17 for the full error taxonomy.
package domain

import "errors"

// Sentinel error codes. String value = wire code returned in the response
// body. Kept as errors.New so callers can wrap+unwrap with errors.Is.
//
// Phase 0 declares only the codes required for infrastructure wiring
// (ErrDependencyUnavailable) and the shared shape (§17). Business-specific
// codes are added as their owning phase lands them:
//   - Phase 2: seat/removal/optimistic-lock/last-owner codes
//   - Phase 3: EVT-14/15 stale/poison event codes
//   - Phase 4: outbound-client 503 codes
var (
	// Common / cross-cutting
	ErrValidation       = errors.New("validation_error")
	ErrMissingIdentity  = errors.New("missing_identity_headers")
	ErrInsufficientRole = errors.New("insufficient_role")
	// ErrServiceAccountNotGrantable is AUTH-9's defense-in-depth reject on
	// the membership-create (P-6/I-3) and role-grant (P-10/P-28) paths: the
	// target subject resolves to a service_account-typed Keycloak principal
	// (the per-tenant `platform-automation` automation principal, HLD §5.8)
	// — non-members cannot be enrolled or granted a role. The primary
	// guarantee is structural (the automation principal never flows through
	// these paths and both role tables carry a composite FK to
	// tenant_memberships, TR-8/DM-4 — "grant cannot exist without
	// membership"); this error only fires if that's somehow bypassed.
	ErrServiceAccountNotGrantable = errors.New("service_account_not_grantable")
	ErrOptimisticLockConflict     = errors.New("optimistic_lock_conflict")
	ErrDependencyUnavailable      = errors.New("dependency_unavailable")
	ErrNoMutableField             = errors.New("no_mutable_field")
	// ErrFeatureNotEntitled is a 403: the tenant's effective entitlements do
	// not include the feature (e.g. custom_branding=none on a logo upload).
	ErrFeatureNotEntitled = errors.New("feature_not_entitled")

	// Not-found (§17 404 family)
	ErrTenantNotFound     = errors.New("tenant_not_found")
	ErrMemberNotFound     = errors.New("member_not_found")
	ErrDepartmentNotFound = errors.New("department_not_found")
	ErrInvitationNotFound = errors.New("invitation_not_found")
	ErrPlanNotFound       = errors.New("plan_not_found")

	// Conflict (§17 409 family)
	ErrConflict                    = errors.New("conflict")
	ErrSlugAlreadyTaken            = errors.New("slug_already_taken")
	ErrMemberAlreadyExists         = errors.New("member_already_exists")
	ErrDeptMembershipAlreadyExists = errors.New("dept_membership_already_exists")
	ErrWorkflowResolutionRequired  = errors.New("workflow_resolution_required")
	ErrSeatLimitReached            = errors.New("seat_limit_reached")
	ErrInvitationAlreadyExists     = errors.New("invitation_already_exists")
	ErrTenantOffboarded            = errors.New("tenant_offboarded")
	// Lifecycle gates (TRIAL-4, §16 A53). Surfaced by RequireActiveTenant
	// middleware as defense-in-depth for the upstream Keycloak session
	// disable — if RP's session-revoke fails or a long-lived JWT slips
	// through, the service still refuses API access on these states.
	ErrTenantTrialExpired = errors.New("tenant_trial_expired")
	ErrTenantSuspended    = errors.New("tenant_suspended")
	ErrTenantReadOnly     = errors.New("tenant_read_only")
	// ErrMemberSuspended is the caller-facing 403 for a member whose
	// tenant_memberships.status is suspended — distinct from
	// insufficient_role so the UI can show "access paused" (web-shell
	// OM-1). Returned by P-35 and RequireActiveMembership.
	ErrMemberSuspended            = errors.New("member_suspended")
	ErrDepartmentAlreadyActivated = errors.New("department_already_activated")
	ErrRoleAlreadyGranted         = errors.New("role_already_granted")
	ErrMemberNotActive            = errors.New("member_not_active")
	// ErrTrialAlreadyUsed is CR-4: the email hash is present in
	// trial_signup_ledger, meaning this address was already used for a trial.
	// Maps to 409 Conflict with errorCode TRIAL_ALREADY_USED.
	ErrTrialAlreadyUsed = errors.New("trial_already_used")

	// Domain-rule (§17 422 family)
	ErrCannotDeleteSystemDepartment = errors.New("cannot_delete_system_department")
	ErrDepartmentNotActiveForTenant = errors.New("department_not_active_for_tenant")
	ErrDepartmentRetired            = errors.New("department_retired")
	ErrDepartmentDeactivated        = errors.New("department_deactivated")
	ErrInvalidAction                = errors.New("invalid_action")
	ErrInvalidReplacement           = errors.New("invalid_replacement")
	ErrInvalidOwnerCandidate        = errors.New("invalid_owner_candidate")
	ErrInvalidRole                  = errors.New("invalid_role")
	ErrInvalidPlan                  = errors.New("invalid_plan")
	ErrInvalidRealmType             = errors.New("invalid_realm_type")
	// Logo confirm (P-37): the object is missing, or its type or size is not
	// what presign allowed.
	ErrLogoObjectNotFound = errors.New("logo_object_not_found")
	ErrInvalidLogoObject  = errors.New("invalid_logo_object")
	// ErrInvalidTargetPlan is returned by I-18 plan-change-check when the
	// target_plan query param is absent or not a recognised plan code
	// (starter | pro | enterprise). Maps to 400 Bad Request (CD-20).
	ErrInvalidTargetPlan               = errors.New("invalid_target_plan")
	ErrAssigneeIneligible              = errors.New("assignee_ineligible")
	ErrFieldImmutable                  = errors.New("field_immutable")
	ErrSystemNameImmutable             = errors.New("system_name_immutable")
	ErrSystemDepartmentCannotBeRetired = errors.New("system_department_cannot_be_retired")
	ErrLastOwnerRemoval                = errors.New("last_owner_removal")

	// Forbidden (§17 403 family — distinct from insufficient_role)
	ErrCannotRemoveOwner = errors.New("cannot_remove_owner")

	// Rate-limit (§17 429 family, §16 A41)
	ErrReinviteTooSoon   = errors.New("reinvite_too_soon")
	ErrInviteRateLimited = errors.New("invite_rate_limited")

	// Dependency (§17 503 family)
	ErrDBUnavailable               = errors.New("db_unavailable")
	ErrCacheUnavailable            = errors.New("cache_unavailable")
	ErrWorkflowServiceUnavailable  = errors.New("workflow_service_unavailable")
	ErrRealmProvisionerUnavailable = errors.New("realm_provisioner_unavailable")
	// ErrRequestTimeout: the request's deadline expired (or the caller went
	// away) while a database operation, including a deadlock/serialization
	// retry wait, was still in progress. Retryable by the client (503).
	ErrRequestTimeout = errors.New("request_timeout")
	// ErrCatalogUnavailable is returned by service.CatalogService when both
	// the om:plans/om:departments primary cache AND the stale-if-error
	// fallback are empty and the live call to catalog-admin-config also
	// failed — i.e. there is truly no data to serve, not merely stale data.
	// Never a silent wrong answer (LLD §9.3/§17).
	ErrCatalogUnavailable = errors.New("catalog_unavailable")
	// ErrGroupMappingUnavailable is declared per LLD §17 for I-10 JIT
	// resolution failures, but service.GroupMappingService.resolveMappings
	// deliberately fails OPEN on a cold cache + live-call failure (ADR-0007
	// Action Item 4 — a SAML login must never fail because this call
	// failed) and never actually returns it today. Kept in the taxonomy so
	// the wire contract matches the LLD; whether resolveMappings should
	// ever surface it instead of failing open is ADR-0007 Action Item 4's
	// call, not something changed here.
	ErrGroupMappingUnavailable = errors.New("group_mapping_unavailable")
)

// DomainError wraps a sentinel with a human-readable message and optional
// cause. Handlers translate DomainError.Code into an HTTP status via the
// mapping in the http adapter (§17).
type DomainError struct {
	Code    string
	Message string
	Cause   error
	// Details is a free-form map serialised into the response body. Used for
	// error-specific context — active_workflows on ErrWorkflowResolutionRequired,
	// licensed_seats on ErrSeatLimitReached, retry_after_seconds on 429, etc.
	Details map[string]any
}

func (e *DomainError) Error() string { return e.Code + ": " + e.Message }
func (e *DomainError) Unwrap() error { return e.Cause }

// NewError creates a DomainError whose Cause is the given sentinel and whose
// wire Code is the sentinel's string value.
func NewError(sentinel error, message string) *DomainError {
	return &DomainError{Code: sentinel.Error(), Message: message, Cause: sentinel}
}

// WithDetails attaches structured detail fields to the error body. Chainable.
func (e *DomainError) WithDetails(d map[string]any) *DomainError {
	e.Details = d
	return e
}
