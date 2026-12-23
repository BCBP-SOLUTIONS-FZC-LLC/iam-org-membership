package http

import (
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	"github.com/google/uuid"
)

// ── Tenant ──────────────────────────────────────────────────────────────

// TenantResponse is the P-1 response body and the shape mutations echo
// (P-2 with the updated record_version + updated_at for CONC-4).
type TenantResponse struct {
	ID   uuid.UUID `json:"id"`
	Slug string    `json:"slug"`
	Name string    `json:"name"`
	// DisplayName is the tenant's display name for the app shell and emails
	// (same value as name). LogoKey is the S3 object key of the tenant logo,
	// null when none is set; it is kept across a plan downgrade, so readers
	// show it only when branding_enabled is true.
	DisplayName string  `json:"display_name"`
	LogoKey     *string `json:"logo_key"`
	// BrandingEnabled is true when the effective custom_branding entitlement
	// (plan default overridden by the tenant flag) is not "none". Set on P-1,
	// P-2 and P-37; omitted elsewhere.
	BrandingEnabled       *bool                     `json:"branding_enabled,omitempty"`
	Plan                  domain.TenantPlan         `json:"plan"`
	Status                domain.SubscriptionStatus `json:"status"`
	TrialEndsAt           *time.Time                `json:"trial_ends_at,omitempty"`
	SubscriptionStartedAt *time.Time                `json:"subscription_started_at,omitempty"`
	RealmID               string                    `json:"realm_id"`
	RealmType             domain.RealmType          `json:"realm_type"`
	MFAFreshnessSeconds   int                       `json:"mfa_freshness_seconds"`
	LocalAccountsEnabled  bool                      `json:"local_accounts_enabled"`
	RealmSyncPending      bool                      `json:"realm_sync_pending"`
	DefaultLocale         string                    `json:"default_locale"`
	LicensedSeats         int                       `json:"licensed_seats"`
	OwnerlessSince        *time.Time                `json:"ownerless_since,omitempty"`
	// ReadOnlyUntil is set only on P-1 for a cancelled tenant: when its
	// read-only grace ends (cancelled_at + SUBSCRIPTION_GRACE_DAYS).
	ReadOnlyUntil *time.Time           `json:"read_only_until,omitempty"`
	ResidencyMode domain.ResidencyMode `json:"residency_mode"` // CD-37
	FeatureFlags  map[string]any       `json:"feature_flags"`
	RecordVersion int64                `json:"record_version"`
	UpdatedAt     time.Time            `json:"updated_at"`
}

func TenantToResponse(t *domain.Tenant) TenantResponse {
	return TenantResponse{
		ID:                    t.ID,
		Slug:                  t.Slug,
		Name:                  t.Name,
		DisplayName:           t.Name,
		LogoKey:               t.LogoKey,
		Plan:                  t.Plan,
		Status:                t.Status,
		TrialEndsAt:           t.TrialEndsAt,
		SubscriptionStartedAt: t.SubscriptionStartedAt,
		RealmID:               t.RealmID,
		RealmType:             t.RealmType,
		MFAFreshnessSeconds:   t.MFAFreshnessSeconds,
		LocalAccountsEnabled:  t.LocalAccountsEnabled,
		RealmSyncPending:      t.RealmSyncPending,
		DefaultLocale:         t.DefaultLocale,
		LicensedSeats:         t.LicensedSeats,
		OwnerlessSince:        t.OwnerlessSince,
		ResidencyMode:         t.ResidencyMode,
		FeatureFlags:          t.FeatureFlags,
		RecordVersion:         t.RecordVersion,
		UpdatedAt:             t.UpdatedAt,
	}
}

// TenantPatchRequest is P-2. All fields optional; record_version is required
// for CONC-1..4.
type TenantPatchRequest struct {
	Name                 *string `json:"name,omitempty"`
	DefaultLocale        *string `json:"default_locale,omitempty"`
	LocalAccountsEnabled *bool   `json:"local_accounts_enabled,omitempty"`
	MFAFreshnessSeconds  *int    `json:"mfa_freshness_seconds,omitempty"`
	ResidencyMode        *string `json:"residency_mode,omitempty"` // CD-37: "standard"|"strict"
	RecordVersion        int64   `json:"record_version"`
}

func (r *TenantPatchRequest) ToDomain() *domain.TenantPatch {
	p := &domain.TenantPatch{
		Name:                 r.Name,
		DefaultLocale:        r.DefaultLocale,
		LocalAccountsEnabled: r.LocalAccountsEnabled,
		MFAFreshnessSeconds:  r.MFAFreshnessSeconds,
		RecordVersion:        r.RecordVersion,
	}
	if r.ResidencyMode != nil {
		rm := domain.ResidencyMode(*r.ResidencyMode)
		p.ResidencyMode = &rm
	}
	return p
}

// ── Departments ─────────────────────────────────────────────────────────

// DepartmentResponse is one entry in the P-3 list.
type DepartmentResponse struct {
	DepartmentID  uuid.UUID `json:"department_id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	IsSystem      bool      `json:"is_system"`
	IsActive      bool      `json:"is_active"`
	RecordVersion int64     `json:"record_version"`
}

// TenantDepartmentPatchRequest is P-25 (toggle is_active).
type TenantDepartmentPatchRequest struct {
	IsActive      *bool `json:"is_active,omitempty"`
	RecordVersion int64 `json:"record_version"`
}

// ── Membership ──────────────────────────────────────────────────────────

type MemberItemResponse struct {
	UserID        uuid.UUID        `json:"user_id"`
	Status        string           `json:"status"`
	TenantRoles   []string         `json:"tenant_roles"`
	Departments   []DeptMemberView `json:"departments"`
	RecordVersion int64            `json:"record_version"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type DeptMemberView struct {
	DepartmentID uuid.UUID `json:"department_id"`
	Level        string    `json:"level"`
}

// MembershipPatchRequest is P-7 (suspend/reactivate).
type MembershipPatchRequest struct {
	Status        *string `json:"status,omitempty"`
	RecordVersion int64   `json:"record_version"`
}

// RolesPutRequest is P-28 (full-replacement multi-role reconcile).
type RolesPutRequest struct {
	Roles []string `json:"roles"`
}

// RemovalResolutionRequest is the body of P-26
// POST /tenants/:id/users/:user_id/removal-resolution (§8.8.3).
type RemovalResolutionRequest struct {
	// Action is "replace_delegate" or "stop_workflows".
	Action string `json:"action" binding:"required" example:"replace_delegate"`
	// ReplacementUserID is required when action=replace_delegate. Must be an
	// active member of the same tenant (WFI-5).
	ReplacementUserID *uuid.UUID `json:"replacement_user_id,omitempty" swaggertype:"string" format:"uuid"`
}

// ── Dept memberships ───────────────────────────────────────────────────

type DeptMembershipPutRequest struct {
	Level string `json:"level"`
}

// ── Role labels ────────────────────────────────────────────────────────

type RoleLabelResponse struct {
	RoleCode      string `json:"role_code"`
	DisplayName   string `json:"display_name"`
	RecordVersion int64  `json:"record_version"`
}

type RoleLabelPatchRequest struct {
	// New display label. A body without it is 400 no_mutable_field; an
	// empty one is 400 validation_error.
	DisplayName   *string `json:"display_name"`
	RecordVersion int64   `json:"record_version"`
}

// Group mapping DTOs (GroupDeptRoleMappingWire/GroupTenantRoleMappingWire/
// GroupDeptMappingWire and their *MappingsRequest/Response wrappers, P-14
// through P-17/P-29) retired ADR-0007 Wave 2 — moved to iam-group-mapping.
// IDs never reused.

// Delegation DTOs (DelegationCreateRequest/Response/ReassignRequest/
// ExtendRequest/ListResponse) retired ADR-0008 v2 — moved to iam-delegation
// (DLG-1..5). IDs never reused.

// Tender ACL DTOs (TenderACLGrantRequest/Response/List/Revoke,
// InternalTenderACLCheckResponse) retired ADR-0007 Wave 3 Phase 6 — moved
// to iam-tender-acl.

// ── Invitations ────────────────────────────────────────────────────────

type InvitationCreateRequest struct {
	Email               string                         `json:"email"`
	FullName            string                         `json:"full_name"`
	InitialTenantRoles  []string                       `json:"initial_tenant_roles,omitempty"`
	InitialDeptMappings []domain.InvitationDeptMapping `json:"initial_dept_mappings,omitempty"`
}

type InvitationResponse struct {
	// LLD §5.4 P-6 spec key is `invitation_id`. `id` is the legacy alias,
	// carried for one release so downstream clients can migrate; will be
	// removed once tooling ships the rev-1.51-compat build.
	ID            uuid.UUID `json:"id"`
	InvitationID  uuid.UUID `json:"invitation_id"`
	Email         string    `json:"email"`
	FullName      string    `json:"full_name"`
	Status        string    `json:"status"`
	ExpiresAt     time.Time `json:"expires_at"`
	RecordVersion int64     `json:"record_version"`
	// Tenant roles granted when the invitation is accepted.
	InitialTenantRoles []string  `json:"initial_tenant_roles"`
	InvitedBy          uuid.UUID `json:"invited_by"`
	CreatedAt          time.Time `json:"created_at"`
}

// InvitationRevokeRequest is the P-31 body. PI-8 optimistic-lock version.
type InvitationRevokeRequest struct {
	RecordVersion int64 `json:"record_version"`
}

// ── Operator ───────────────────────────────────────────────────────────
// O-1/O-2/O-3 (departments) and O-5/O-6 (plans) DTOs moved to the Catalog /
// Admin Config Service per migration-runbook Phase 4 (LLD §12 step 4).

type OperatorFeatureFlagsRequest struct {
	// RecordVersion is the current tenants.record_version obtained from
	// GET /api/v1/tenants/:id — required optimistic-lock contract per LLD
	// O-4 (§4.5, CONC-1). WHERE record_version = $N mismatch → 409.
	RecordVersion int64          `json:"record_version"`
	FeatureFlags  map[string]any `json:"feature_flags"`
}

// OperatorTenantListItem is one O-8 row.
type OperatorTenantListItem struct {
	ID             uuid.UUID                 `json:"id" format:"uuid"`
	Slug           string                    `json:"slug"`
	Name           string                    `json:"name"`
	Plan           domain.TenantPlan         `json:"plan"`
	Status         domain.SubscriptionStatus `json:"status"`
	OwnerlessSince *time.Time                `json:"ownerless_since"`
	CreatedAt      time.Time                 `json:"created_at"`
}

// OperatorTenantListResponse is the O-8 page.
type OperatorTenantListResponse struct {
	Items      []OperatorTenantListItem `json:"items"`
	NextCursor string                   `json:"next_cursor,omitempty"`
}

// OperatorFeatureFlagsResponse is the O-9 body: the override delta and the
// record_version O-4 must echo.
type OperatorFeatureFlagsResponse struct {
	TenantID      uuid.UUID      `json:"tenant_id" format:"uuid"`
	FeatureFlags  map[string]any `json:"feature_flags"`
	RecordVersion int64          `json:"record_version" example:"4"`
	UpdatedAt     time.Time      `json:"updated_at" format:"date-time"`
}

// TenantMemberIDItem is one C-IAM-5 row: the user id only.
type TenantMemberIDItem struct {
	UserID uuid.UUID `json:"user_id" format:"uuid"`
}

// TenantMemberIDListResponse is the C-IAM-5 page.
type TenantMemberIDListResponse struct {
	Items      []TenantMemberIDItem `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

// TenantOwnerContactResponse is the I-22 response body.
// Email is not included: User Profile owns it. Callers must resolve email
// from user_ids via the User Profile internal API.
type TenantOwnerContactResponse struct {
	OwnerUserIDs []uuid.UUID `json:"owner_user_ids"`
}

// SetAutomationPrincipalRequest is the I-23 body.
// keycloak_sub is the Keycloak service-account user UUID (sub) returned by
// CreateServiceAccountClient — the same UUID that appears as x-user-id on
// every automated call from the platform-automation principal.
type SetAutomationPrincipalRequest struct {
	KeycloakSub uuid.UUID `json:"keycloak_sub" binding:"required"`
}

// OperatorMemberItem is one O-10 row: id and tenant roles only.
type OperatorMemberItem struct {
	UserID uuid.UUID `json:"user_id" format:"uuid"`
	Roles  []string  `json:"roles" example:"member,tenant_admin"`
}

// OperatorMemberListResponse is the O-10 page.
type OperatorMemberListResponse struct {
	Items      []OperatorMemberItem `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

// OperatorReassignOwnerRequest is the O-7 body. LLD §5.4 O-7 spec key is
// `user_id`; `new_owner_user_id` is kept as a fallback alias for callers
// built against the pre-rev-1.51 shape. `user_id` wins if both are set.
type OperatorReassignOwnerRequest struct {
	UserID         uuid.UUID `json:"user_id"`
	NewOwnerUserID uuid.UUID `json:"new_owner_user_id,omitempty"` // deprecated alias
}

// EffectiveUserID returns the resolved new-owner user ID, preferring the
// LLD-canonical `user_id` and falling back to the legacy alias.
func (r OperatorReassignOwnerRequest) EffectiveUserID() uuid.UUID {
	if r.UserID != uuid.Nil {
		return r.UserID
	}
	return r.NewOwnerUserID
}

// ── Error envelope (RFC 9457) ─────────────────────────────────────────
//
// ProblemResponse is the RFC 9457 Problem Details type returned for all
// non-2xx responses (application/problem+json). It is the platform-gincommon
// canonical type; all @Failure Swagger annotations reference this alias so
// the generated spec reflects the standardized error contract.
type ProblemResponse = problem.Problem

// ── Swagger-only wrappers ──────────────────────────────────────────────
// These structs mirror the gin.H maps returned by list/collection handlers
// so the generated spec contains accurate JSON schemas.

// DepartmentListResponse wraps the P-3 department list payload.
type DepartmentListResponse struct {
	// Items is the collection of active departments for the tenant.
	Items []DepartmentResponse `json:"items"`
}

// TenantDepartmentActivatedResponse is the P-24 success shape.
type TenantDepartmentActivatedResponse struct {
	DepartmentID  uuid.UUID `json:"department_id" format:"uuid"`
	IsActive      bool      `json:"is_active"`
	RecordVersion int64     `json:"record_version" example:"1"`
}

// DeptMemberListItem is one row of the P-9 dept-member list.
type DeptMemberListItem struct {
	UserID uuid.UUID `json:"user_id" format:"uuid"`
	Level  string    `json:"level" enums:"preparator,reviewer,approver"`
}

// DeptMemberListResponse wraps the P-9 payload.
type DeptMemberListResponse struct {
	Items []DeptMemberListItem `json:"items"`
}

// DeptMembershipAssignResponse is the P-10 success shape.
type DeptMembershipAssignResponse struct {
	UserID        uuid.UUID `json:"user_id" format:"uuid"`
	DepartmentID  uuid.UUID `json:"department_id" format:"uuid"`
	Level         string    `json:"level" enums:"preparator,reviewer,approver"`
	RecordVersion int64     `json:"record_version" example:"1"`
}

// DeptMembershipRemoveResponse is the P-11 success shape.
type DeptMembershipRemoveResponse struct {
	UserID       uuid.UUID `json:"user_id" format:"uuid"`
	DepartmentID uuid.UUID `json:"department_id" format:"uuid"`
	Removed      bool      `json:"removed" example:"true"`
}

// MembershipListResponse wraps the P-4 payload.
type MembershipListResponse struct {
	Items      []MemberItemResponse `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

// MembershipPatchResponse is the P-7 success shape.
type MembershipPatchResponse struct {
	UserID        uuid.UUID `json:"user_id" format:"uuid"`
	Status        string    `json:"status" enums:"active,suspended"`
	RecordVersion int64     `json:"record_version" example:"2"`
	UpdatedAt     time.Time `json:"updated_at" format:"date-time"`
}

// RolesReconcileResponse is the P-28 success shape.
// RolesReconcileResponse is the P-28 success shape (LLD §5.4: corrected —
// previously the grant/revoke delta; P28-1 documents `roles` as the full
// post-reconcile elevated set, which — by the full-replacement contract —
// exactly matches the request body's `roles` array).
type RolesReconcileResponse struct {
	UserID uuid.UUID `json:"user_id" format:"uuid"`
	Roles  []string  `json:"roles" example:"tenant_admin,tender_admin"`
}

// SeatUsageResponse is the P-27 / I-11 payload.
type SeatUsageResponse struct {
	ActiveUsers        int `json:"active_users" example:"12"`
	PendingInvitations int `json:"pending_invitations" example:"3"`
	LicensedSeats      int `json:"licensed_seats" example:"25"`
}

// RoleLabelListResponse wraps the P-12 payload.
type RoleLabelListResponse struct {
	Items []RoleLabelResponse `json:"items"`
}

// MembersByRoleResponse is the new list-by-role endpoint response (ADR-0009 hand-off §5).
type MembersByRoleResponse struct {
	Members []service.RoleMemberEntry `json:"members"`
}

// InvitationListResponse wraps the P-30 payload.
type InvitationListResponse struct {
	Items []InvitationResponse `json:"items"`
}

// InternalProvisionRequest is the I-1 body.
type InternalProvisionRequest struct {
	// TenantID is the pre-allocated tenant UUID.
	TenantID uuid.UUID `json:"tenant_id" format:"uuid"`
	// Slug is the tenant slug (immutable once set).
	Slug string `json:"slug" example:"acme"`
	// Name is the display name.
	Name string `json:"name" example:"Acme Corp"`
	// Plan is the entitlement tier.
	Plan string `json:"plan" enums:"starter,pro,enterprise"`
	// OwnerUserID is the initial tenant_owner.
	OwnerUserID uuid.UUID `json:"owner_user_id" format:"uuid"`
	// DefaultLocale is an optional BCP-47 locale (e.g. "en-US").
	DefaultLocale string `json:"default_locale,omitempty" example:"en-US"`
}

// InternalRealmPatchRequest is the I-2 body (RP sets realm identity).
type InternalRealmPatchRequest struct {
	RealmID       string `json:"realm_id" example:"acme"`
	RealmType     string `json:"realm_type" enums:"shared,dedicated"`
	KeycloakShard string `json:"keycloak_shard" example:"shard-1"`
}

// InternalMembershipPatchRequest is the I-4 body.
type InternalMembershipPatchRequest struct {
	Status        string `json:"status" enums:"active,suspended"`
	RecordVersion int64  `json:"record_version" example:"1"`
}

// InternalTenantRealmResponse is the I-2 success shape.
type InternalTenantRealmResponse struct {
	TenantID      uuid.UUID `json:"tenant_id" format:"uuid"`
	RealmID       string    `json:"realm_id"`
	RealmType     string    `json:"realm_type" enums:"shared,dedicated"`
	RecordVersion int64     `json:"record_version" example:"2"`
}

// InternalMembershipPatchResponse is the I-4 success shape.
type InternalMembershipPatchResponse struct {
	UserID        uuid.UUID `json:"user_id" format:"uuid"`
	Status        string    `json:"status" enums:"active,suspended"`
	RecordVersion int64     `json:"record_version" example:"2"`
}

// InternalMemberDeleteResponse is the I-5 success shape.
type InternalMemberDeleteResponse struct {
	UserID  uuid.UUID `json:"user_id" format:"uuid"`
	Removed bool      `json:"removed" example:"true"`
}

// InternalLocaleResponse is the I-9 success shape.
type InternalLocaleResponse struct {
	TenantID      uuid.UUID `json:"tenant_id" format:"uuid"`
	DefaultLocale string    `json:"default_locale" example:"en-US"`
}

// InternalMFAFreshnessResponse is the I-14 success shape (§16 A72).
type InternalMFAFreshnessResponse struct {
	TenantID            uuid.UUID `json:"tenant_id" format:"uuid"`
	MFAFreshnessSeconds int       `json:"mfa_freshness_seconds" example:"300"`
}

// MemberExistsResponse is the success shape for GET
// /tenants/:id/members/:user_id/exists — added for iam-tender-acl's
// grant-time membership-existence check (ADR-0007 Wave 3, Phase 3; see
// iam-tender-acl/O_AND_M_DELTA.md §4). TenantMembershipID is populated
// only when Active is true — iam-tender-acl's tender_acl_entries.
// tenant_membership_id column is NOT NULL and has no other source now
// that the composite FK to tenant_memberships cannot cross the database
// split.
type MemberExistsResponse struct {
	Active             bool       `json:"active" example:"true"`
	TenantMembershipID *uuid.UUID `json:"tenant_membership_id,omitempty" format:"uuid"`
}

// AssigneeEligibilityResponse is the I-19 success shape. Reason is omitted
// when Eligible is true; RoleLevel is the user's current level in the
// department, omitted when they hold none.
type AssigneeEligibilityResponse struct {
	TenantID      uuid.UUID                `json:"tenant_id" format:"uuid"`
	UserID        uuid.UUID                `json:"user_id" format:"uuid"`
	DepartmentID  uuid.UUID                `json:"department_id" format:"uuid"`
	RequiredLevel domain.DeptRole          `json:"required_level" example:"reviewer"`
	Eligible      bool                     `json:"eligible" example:"true"`
	Reason        domain.EligibilityReason `json:"reason,omitempty" enums:"not_member,member_not_active,department_not_active,not_in_department,level_insufficient"`
	RoleLevel     domain.DeptRole          `json:"role_level,omitempty" example:"approver"`
}

// PublicTenantResolveResponse is PUB-1's 200 body (LLD §5.4). A no-match is
// exactly {"found":false}: every other field is omitempty, so the two
// shapes never differ by a null placeholder (PUBRES-2). tenant_id appears
// only for a shared-realm (trial) tenant (PUBRES-4).
type PublicTenantResolveResponse struct {
	Found    bool       `json:"found" example:"true"`
	Realm    string     `json:"realm,omitempty" example:"tenant-acme"`
	Strategy string     `json:"strategy,omitempty" enums:"shared,dedicated" example:"dedicated"`
	TenantID *uuid.UUID `json:"tenant_id,omitempty" format:"uuid"`
}

// SessionContextResponse is P-35's 200 body (GET /api/v1/me/session-context,
// LLD §5.4) — the signed-in user's own tenant context, so the UI can render
// roles, plan and flags without decoding gateway headers it never sees.
// roles, departments, plan and feature_flags carry exactly what AuthZ
// Enrichment injects as x-tenant-roles, x-departments, x-plan and
// x-feature-flags for the same caller (feature_flags includes "read_only"
// when read_only is true, as the header does). Lists are [] when empty,
// never null.
//
// roles is the tenant-level vocabulary only — exactly member (always
// present for an active member, TR-7), tenant_owner, tenant_admin and
// tender_admin. Department levels (preparator/reviewer/approver) are never
// in roles; they are in departments[].level (LLD §5.4 P-35, rev 2.47).
type SessionContextResponse struct {
	TenantID            uuid.UUID                  `json:"tenant_id" format:"uuid"`
	Roles               []string                   `json:"roles" enums:"member,tenant_owner,tenant_admin,tender_admin" example:"member,tenant_admin"`
	Departments         []SessionContextDepartment `json:"departments"`
	Plan                string                     `json:"plan" example:"starter"`
	FeatureFlags        []string                   `json:"feature_flags" example:"ai_drafting"`
	ReadOnly            bool                       `json:"read_only" example:"false"`
	MFAFreshnessSeconds int                        `json:"mfa_freshness_seconds" example:"300"`
	Locale              string                     `json:"locale" example:"en"`
	// Slug is the caller's tenant workspace slug, for /t/<slug>/ routing.
	Slug string `json:"slug" example:"acme"`
	// ReadOnlyUntil is when a cancelled tenant's read-only grace ends
	// (cancelled_at + SUBSCRIPTION_GRACE_DAYS). Omitted unless read_only, and
	// may briefly be omitted while read_only is true as caches converge.
	ReadOnlyUntil *time.Time `json:"read_only_until,omitempty" format:"date-time"`
}

// SessionContextDepartment is one x-departments entry ("<id>:<level>") as
// an object: the department UUID and the caller's level in it.
type SessionContextDepartment struct {
	ID    uuid.UUID `json:"id" format:"uuid"`
	Level string    `json:"level" enums:"preparator,reviewer,approver" example:"reviewer"`
}

// SubscriptionLapseItem is one row of the I-16 (§16 RP-C3) response —
// enough for RP to know which realm to suspend without a second lookup.
type SubscriptionLapseItem struct {
	TenantID    uuid.UUID `json:"tenant_id" format:"uuid"`
	RealmID     string    `json:"realm_id" example:"acme"`
	RealmType   string    `json:"realm_type" enums:"shared,dedicated"`
	CancelledAt time.Time `json:"cancelled_at"`
}

// SubscriptionLapseListResponse is the I-16 success shape — GET
// /api/v1/internal/subscription-lapses. Self-idempotent: once RP acts on
// an entry (emitting TenantSuspended), it drops off the next poll.
type SubscriptionLapseListResponse struct {
	Tenants []SubscriptionLapseItem `json:"tenants"`
}

// InternalAddMemberRequest is the I-3 body. Realm Provisioner passes the
// KC-fabricated user_id + email/keycloak_user_id (either resolves the
// candidate pending_invitations row; no explicit invitation_id per PI-4).
type InternalAddMemberRequest struct {
	UserID         uuid.UUID `json:"user_id" format:"uuid"`
	KeycloakUserID uuid.UUID `json:"keycloak_user_id,omitempty" format:"uuid"`
	Email          string    `json:"email,omitempty" example:"user@example.com"`
}

// MembershipItemResponse is the I-3 / I-4 success shape.
type MembershipItemResponse struct {
	TenantID      uuid.UUID `json:"tenant_id" format:"uuid"`
	UserID        uuid.UUID `json:"user_id" format:"uuid"`
	Status        string    `json:"status" enums:"active,suspended,left"`
	RecordVersion int64     `json:"record_version" example:"1"`
}

// InternalAddMemberResponse is the I-3 success shape: MembershipItemResponse
// plus the optional inviter (C-IAM-2). invited_by is present only when this
// call accepted a pending invitation (the inviting admin's Keycloak sub);
// omitted on plain add and on idempotent replay.
type InternalAddMemberResponse struct {
	TenantID      uuid.UUID  `json:"tenant_id" format:"uuid"`
	UserID        uuid.UUID  `json:"user_id" format:"uuid"`
	Status        string     `json:"status" enums:"active,suspended,left"`
	RecordVersion int64      `json:"record_version" example:"1"`
	InvitedBy     *uuid.UUID `json:"invited_by,omitempty" format:"uuid"`
}

// InternalJITRequest is the I-10 body.
type InternalJITRequest struct {
	UserID uuid.UUID `json:"user_id" format:"uuid"`
	Groups []string  `json:"groups" example:"engineering-team,platform-admins"`
}

// InternalJITResponse is the I-10 success shape — echoes what the JIT
// step actually applied (dept assignments + additive tenant-role grants).
type InternalJITResponse struct {
	// Departments assigned or level-changed by this call.
	AssignedDepts      []uuid.UUID `json:"assigned_depts" swaggertype:"array,string" format:"uuid"`
	GrantedTenantRoles []string    `json:"granted_tenant_roles" example:"tender_admin,tenant_admin"`
	// Mapped departments not assigned because they are not active for the tenant.
	SkippedDepts []uuid.UUID `json:"skipped_depts,omitempty" swaggertype:"array,string" format:"uuid"`
}

// AssigneeOverrideRequest is the I-13 body.
type AssigneeOverrideRequest struct {
	NewUserID     uuid.UUID `json:"new_user_id" format:"uuid"`
	DepartmentID  uuid.UUID `json:"department_id" format:"uuid"`
	RequiredLevel string    `json:"required_level" enums:"preparator,reviewer,approver"`
	ActorID       uuid.UUID `json:"actor_id" format:"uuid"`
}

// AssigneeOverrideResponse is the I-13 success shape (LLD §16 A55: "200
// {eligible:true}").
type AssigneeOverrideResponse struct {
	Eligible bool      `json:"eligible" example:"true"`
	TenderID uuid.UUID `json:"tender_id" format:"uuid"`
	TenantID uuid.UUID `json:"tenant_id" format:"uuid"`
	UserID   uuid.UUID `json:"user_id" format:"uuid"`
}

// OperatorReassignOwnerResponse is the O-7 success shape (LLD §5.4:
// corrected — `roles` is the full active elevated set for the promoted
// user, not just the newly-granted role_code, and `ownerless_since` is
// echoed back so the caller can confirm the escalation marker cleared).
type OperatorReassignOwnerResponse struct {
	TenantID       uuid.UUID  `json:"tenant_id" format:"uuid"`
	UserID         uuid.UUID  `json:"user_id" format:"uuid"`
	Roles          []string   `json:"roles" example:"tenant_owner"`
	OwnerlessSince *time.Time `json:"ownerless_since"`
}

// ── Tenant branding (P-36, P-37) ─────────────────────────────────────────

// LogoPresignRequest is P-36. Strict: both fields are required.
type LogoPresignRequest struct {
	// ContentType must be image/png or image/jpeg.
	ContentType string `json:"content_type" example:"image/png"`
	// ByteSize is the exact size of the file to upload, 1..1048576. It is
	// bound into the presigned URL, so S3 refuses any other length.
	ByteSize int64 `json:"byte_size" example:"20480"`
}

// LogoPresignResponse is P-36's result: PUT the file to upload_url with the
// same Content-Type, then call P-37 with object_key.
type LogoPresignResponse struct {
	UploadURL string `json:"upload_url"`
	ObjectKey string `json:"object_key" example:"tenants/0b1c2d3e-0000-4000-8000-000000000001/branding/logo-6f1c2d3e-0000-4000-8000-000000000002"`
	// ExpiresIn is the upload URL's lifetime in seconds.
	ExpiresIn int `json:"expires_in"`
}

// LogoConfirmRequest is P-37.
type LogoConfirmRequest struct {
	// ObjectKey is the key P-36 returned; it must sit under this tenant's
	// branding prefix.
	ObjectKey string `json:"object_key"`
}
