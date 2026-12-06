package domain

import (
	"time"

	"github.com/google/uuid"
)

// OperatorTenantListFilter narrows O-8 (operator tenant list/search). Every
// field is optional; an empty filter lists every live tenant.
type OperatorTenantListFilter struct {
	// Status keeps tenants in one subscription state (never offboarded: an
	// offboarded tenant is soft-deleted and not listed).
	Status SubscriptionStatus
	// Plan keeps tenants on one plan tier.
	Plan TenantPlan
	// OwnerlessOnly keeps tenants with ownerless_since set (O4 screen).
	OwnerlessOnly bool
	// Query is a case-insensitive substring matched against slug and name.
	Query string
}

// OperatorTenantListCursor is the O-8 keyset cursor over (created_at, id),
// opaque base64 on the wire like the P-4 cursor.
type OperatorTenantListCursor struct {
	CreatedAt time.Time `json:"created_at"`
	ID        uuid.UUID `json:"id"`
}

// OperatorTenantListPage is one O-8 page; NextCursor is nil on the last one.
type OperatorTenantListPage struct {
	Items      []Tenant
	NextCursor *OperatorTenantListCursor
}

// OperatorMemberListItem is one O-10 row: an active member and the tenant
// roles they hold. Roles include the derived "member" (TR-7). No display
// data: names live in User Profile.
type OperatorMemberListItem struct {
	UserID uuid.UUID
	Roles  []TenantRoleCode
}

// OperatorMemberListPage is one O-10 page; the cursor is the P-4 one.
type OperatorMemberListPage struct {
	Items      []OperatorMemberListItem
	NextCursor *MembershipListCursor
}
