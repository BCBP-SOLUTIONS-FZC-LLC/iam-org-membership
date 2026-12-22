package domain

import "github.com/google/uuid"

// RosterMember is one active tenant member with the facts C-IAM-5 filters on:
// the elevated tenant roles (never the derived "member", TR-7) and the
// departments the user holds an active membership in. Serialised into the
// om:roster cache entry, hence the json tags.
type RosterMember struct {
	UserID        uuid.UUID   `json:"user_id"`
	Roles         []uuid.UUID `json:"roles"` // Catalog role UUIDs (ADR-0009)
	DepartmentIDs []uuid.UUID `json:"department_ids"`
}

// TenantMemberFilter is the C-IAM-5 filter. At most one of RoleID and
// DepartmentID may be set; neither means every active member (ADR-0009).
type TenantMemberFilter struct {
	RoleID       *uuid.UUID // Catalog role UUID filter (ADR-0009)
	DepartmentID *uuid.UUID
}

// TenantMemberCursor is the opaque C-IAM-5 keyset cursor: the last user_id of
// the previous page (the roster is ordered by user_id).
type TenantMemberCursor struct {
	UserID uuid.UUID `json:"u"`
}

// TenantMemberPage is one C-IAM-5 page; NextCursor is nil on the last one.
type TenantMemberPage struct {
	UserIDs    []uuid.UUID
	NextCursor *TenantMemberCursor
}
