// Package apierrors holds the complete wire-level error code catalogue for the
// iam-org-membership HTTP surface. Each constant is the exact string that
// appears in the RFC 9457 errorCode field returned to callers.
//
// Domain-sourced codes match strings.ToUpper(sentinel.Error()) for the
// corresponding sentinel in internal/core/domain/errors.go. HTTP-layer codes
// (marked below) have no domain sentinel; they are introduced by middleware or
// route handlers.
//
// Type URIs are built by platform-gincommon's problem.Type.URI with
// DefaultTypeBase = "https://errors.company.com". Platform cross-cutting
// types use the "platform" domain; service-specific types use "org-membership".
// See docs/errors.md for the full code ↔ status ↔ type URI table.
package apierrors

const (
	// ── 400 Bad Request ───────────────────────────────────────────────────

	CodeValidationError   = "VALIDATION_ERROR"
	CodeNoMutableField    = "NO_MUTABLE_FIELD"
	CodeInvalidRole       = "INVALID_ROLE"
	CodeInvalidRoleLevel  = "INVALID_ROLE_LEVEL"  // HTTP-layer: level not in preparator/reviewer/approver
	CodeInvalidTargetPlan = "INVALID_TARGET_PLAN" // I-18 plan-change-check

	// ── 401 Unauthorized ──────────────────────────────────────────────────

	CodeMissingIdentityHeaders   = "MISSING_IDENTITY_HEADERS"
	CodeAmbiguousIdentityHeaders = "AMBIGUOUS_IDENTITY_HEADERS" // HTTP-layer: header sent >1 time

	// ── 403 Forbidden ─────────────────────────────────────────────────────

	CodeInsufficientRole           = "INSUFFICIENT_ROLE"
	CodeCannotRemoveOwner          = "CANNOT_REMOVE_OWNER"
	CodeTenantTrialExpired         = "TENANT_TRIAL_EXPIRED"
	CodeTenantSuspended            = "TENANT_SUSPENDED"
	CodeTenantReadOnly             = "TENANT_READ_ONLY"
	CodeMemberSuspended            = "MEMBER_SUSPENDED"
	CodeServiceAccountNotGrantable = "SERVICE_ACCOUNT_NOT_GRANTABLE"

	// ── 404 Not Found ─────────────────────────────────────────────────────

	CodeTenantNotFound     = "TENANT_NOT_FOUND"
	CodeMemberNotFound     = "MEMBER_NOT_FOUND"
	CodeDepartmentNotFound = "DEPARTMENT_NOT_FOUND"
	CodeInvitationNotFound = "INVITATION_NOT_FOUND"
	CodePlanNotFound       = "PLAN_NOT_FOUND"
	CodeRouteNotFound      = "ROUTE_NOT_FOUND" // HTTP-layer: unregistered route (NoRoute handler)

	// ── 405 Method Not Allowed ────────────────────────────────────────────

	CodeMethodNotAllowed = "METHOD_NOT_ALLOWED" // HTTP-layer: registered path, wrong method

	// ── 409 Conflict ──────────────────────────────────────────────────────

	CodeConflict                    = "CONFLICT"
	CodeOptimisticLockConflict      = "OPTIMISTIC_LOCK_CONFLICT"
	CodeSlugAlreadyTaken            = "SLUG_ALREADY_TAKEN"
	CodeMemberAlreadyExists         = "MEMBER_ALREADY_EXISTS"
	CodeDeptMembershipAlreadyExists = "DEPT_MEMBERSHIP_ALREADY_EXISTS"
	CodeWorkflowResolutionRequired  = "WORKFLOW_RESOLUTION_REQUIRED"
	CodeSeatLimitReached            = "SEAT_LIMIT_REACHED"
	CodeInvitationAlreadyExists     = "INVITATION_ALREADY_EXISTS"
	CodeTenantOffboarded            = "TENANT_OFFBOARDED"
	CodeDepartmentAlreadyActivated  = "DEPARTMENT_ALREADY_ACTIVATED"
	CodeRoleAlreadyGranted          = "ROLE_ALREADY_GRANTED"
	CodeMemberNotActive             = "MEMBER_NOT_ACTIVE"
	CodeTrialAlreadyUsed            = "TRIAL_ALREADY_USED"

	// ── 422 Business Rule Violation ───────────────────────────────────────

	CodeCannotDeleteSystemDepartment    = "CANNOT_DELETE_SYSTEM_DEPARTMENT"
	CodeDepartmentNotActiveForTenant    = "DEPARTMENT_NOT_ACTIVE_FOR_TENANT"
	CodeDepartmentRetired               = "DEPARTMENT_RETIRED"
	CodeDepartmentDeactivated           = "DEPARTMENT_DEACTIVATED"
	CodeInvalidAction                   = "INVALID_ACTION"
	CodeInvalidReplacement              = "INVALID_REPLACEMENT"
	CodeInvalidOwnerCandidate           = "INVALID_OWNER_CANDIDATE"
	CodeInvalidPlan                     = "INVALID_PLAN"
	CodeInvalidRealmType                = "INVALID_REALM_TYPE"
	CodeAssigneeIneligible              = "ASSIGNEE_INELIGIBLE"
	CodeFieldImmutable                  = "FIELD_IMMUTABLE"
	CodeSystemNameImmutable             = "SYSTEM_NAME_IMMUTABLE"
	CodeSystemDepartmentCannotBeRetired = "SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED"
	CodeLastOwnerRemoval                = "LAST_OWNER_REMOVAL"

	// ── 429 Rate Limit ────────────────────────────────────────────────────

	CodeReinviteTooSoon   = "REINVITE_TOO_SOON"
	CodeInviteRateLimited = "INVITE_RATE_LIMITED"

	// ── 501 Not Implemented ───────────────────────────────────────────────

	// CodeDepartmentServiceUnavailable is returned by I-20 when the
	// DepartmentService port was not wired (optional in some deployments).
	CodeDepartmentServiceUnavailable = "DEPARTMENT_SERVICE_UNAVAILABLE"

	// ── 503 Service Unavailable ───────────────────────────────────────────

	CodeDBUnavailable               = "DB_UNAVAILABLE"
	CodeCacheUnavailable            = "CACHE_UNAVAILABLE"
	CodeWorkflowServiceUnavailable  = "WORKFLOW_SERVICE_UNAVAILABLE"
	CodeRealmProvisionerUnavailable = "REALM_PROVISIONER_UNAVAILABLE"
	CodeRequestTimeout              = "REQUEST_TIMEOUT"
	CodeCatalogUnavailable          = "CATALOG_UNAVAILABLE"
	CodeGroupMappingUnavailable     = "GROUP_MAPPING_UNAVAILABLE"
	CodeDependencyUnavailable       = "DEPENDENCY_UNAVAILABLE"
)
