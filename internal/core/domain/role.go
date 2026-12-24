package domain

import (
	"time"

	"github.com/google/uuid"
)

// TenantRoleCode is the wire name type for a tenant-level role (ADR-0009).
// Used in x-tenant-roles headers, event payloads, and admin-role guards.
// Platform-default role names are defined as untyped string constants below;
// custom roles have arbitrary names supplied by tenant admins.
type TenantRoleCode = string

const (
	RoleTenantOwner = "tenant_owner"
	RoleTenantAdmin = "tenant_admin"
	RoleTenderAdmin = "tender_admin"
	RoleMember      = "member" // derived-only (TR-7) — never stored in tenant_roles
)

// CatalogRole is a resolved role from the Catalog roles table (ADR-0009).
// Platform defaults have a nil TenantID; tenant custom roles have a non-nil one.
// RequiresMFA drives the CONFIGURE_TOTP decision on invitation and the
// MFA freshness gate in AuthZ Enrichment.
// IsAssignable is false for derived roles (e.g. "member") that Catalog marks
// non-assignable — ReconcileRoles rejects any desired role with IsAssignable=false.
type CatalogRole struct {
	ID           uuid.UUID
	TenantID     *uuid.UUID // nil for platform defaults
	Name         string
	DisplayName  string
	RequiresMFA  bool
	IsActive     bool
	IsAssignable bool
}

// TenantRoleView is the per-role element in the I-8 response (ADR-0009).
// RoleID + RoleName together replace the old role_code string field;
// RoleDisplayName and RequiresMFA are resolved from the om:roles cache at
// read time and never stored in the DB.
type TenantRoleView struct {
	RoleID          uuid.UUID `json:"role_id"`
	RoleName        string    `json:"role_name"`
	RoleDisplayName string    `json:"role_display_name"`
	RequiresMFA     bool      `json:"requires_mfa"`
}

// TenantRole is a single elevated role grant. One row per
// (tenant_id, user_id, role_id) — TR-1 (ADR-0009: role_code → role_id uuid).
// RoleName is populated from the om:roles cache at the service layer and is
// never stored in the database.
type TenantRole struct {
	ID                 uuid.UUID
	TenantID           uuid.UUID
	UserID             uuid.UUID
	TenantMembershipID uuid.UUID // composite FK anchor (§16 A31, TR-8)
	RoleID             uuid.UUID // FK to Catalog roles table (ADR-0009)
	RoleName           string    // resolved from om:roles cache; "" when not yet resolved
	GrantedBy          uuid.UUID // audit
	RecordVersion      int64
	CreatedAt          time.Time
	UpdatedAt          time.Time
	DeletedAt          *time.Time // soft-delete on revoke
}

// DeptRole mirrors the dept_role enum (§4.1).
type DeptRole string

const (
	DeptPreparator DeptRole = "preparator"
	DeptReviewer   DeptRole = "reviewer"
	DeptApprover   DeptRole = "approver"
)

// Rank orders the three dept role levels for privilege comparison.
// Higher rank = more privileged (preparator=1, reviewer=2, approver=3).
// Used by WFI-9/WFI-12 to detect level decreases in Assign.
func (r DeptRole) Rank() int {
	switch r {
	case DeptPreparator:
		return 1
	case DeptReviewer:
		return 2
	case DeptApprover:
		return 3
	}
	return -1
}

// Satisfies reports whether this role meets or exceeds the required minimum
// (LLD §5.4 I-13 step 2: assignee's role_level >= required_level).
func (r DeptRole) Satisfies(minimum DeptRole) bool {
	rr, mr := r.Rank(), minimum.Rank()
	if rr < 0 || mr < 0 {
		return false
	}
	return rr >= mr
}

// DeptMembership is a user × department × role_level assignment.
// tenant_membership_id composite-FKs to tenant_memberships (§16 A15/A28,
// DM-4).
type DeptMembership struct {
	ID                 uuid.UUID
	TenantID           uuid.UUID
	UserID             uuid.UUID
	TenantMembershipID uuid.UUID
	DepartmentID       uuid.UUID
	RoleLevel          DeptRole
	GrantedBy          uuid.UUID // 'iam-system' UUID for JIT (§16 A32(e), DM-5)
	RecordVersion      int64
	CreatedAt          time.Time
	UpdatedAt          time.Time
	DeletedAt          *time.Time
}

// DeptRoleLabel is a per-tenant customizable display label for one of the
// three DeptRole values (§4.2, DRL-1). Three rows per tenant, seeded at
// provisioning.
type DeptRoleLabel struct {
	ID            uuid.UUID
	TenantID      uuid.UUID
	RoleCode      DeptRole
	DisplayName   string
	RecordVersion int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}
