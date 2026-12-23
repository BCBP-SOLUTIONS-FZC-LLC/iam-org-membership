package http

import (
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TenantRosterHandler serves C-IAM-5, the internal member list for the
// Notification router. Registered on the BindPathTenant group, so the path
// tenant is the RLS tenant.
type TenantRosterHandler struct {
	svc *service.TenantRosterService
}

func NewTenantRosterHandler(svc *service.TenantRosterService) *TenantRosterHandler {
	return &TenantRosterHandler{svc: svc}
}

// ListMembers is C-IAM-5 — recipients by tenant role or department.
//
// @Summary      C-IAM-5 — List a tenant's active members (Notification router)
// @Description  User ids of the tenant's ACTIVE members, ordered by user_id, cursor-paginated. At most one of `tenant_role` (tenant_owner | tenant_admin | tender_admin) and `department_id`; neither returns every active member; both is 400 conflicting_member_filters. `status` accepts only `active` (the default). Suspended and left members are never listed. No contact data: User Profile owns it. Served from a 60 s Valkey roster cache that every membership, role and department-membership write evicts. 400 conflicting_member_filters | invalid_tenant_role | invalid_status_filter | invalid_uuid | invalid_limit | invalid_cursor; 404 tenant_not_found. Callers: notification-router (iam-system principal behind the mesh allow-list).
// @Tags         internal
// @Produce      json
// @Param        id             path      string   true   "Tenant UUID"  format(uuid)
// @Param        tenant_role    query     string   false  "Elevated tenant role"  Enums(tenant_owner,tenant_admin,tender_admin)
// @Param        department_id  query     string   false  "Department UUID"  format(uuid)
// @Param        status         query     string   false  "Member status (only active)"  Enums(active)
// @Param        limit          query     integer  false  "Page size (1..100, default 50)"
// @Param        cursor         query     string   false  "Opaque cursor from the previous response"
// @Success      200            {object}  TenantMemberIDListResponse
// @Failure      400            {object}  ProblemResponse
// @Failure      403            {object}  ProblemResponse
// @Failure      404            {object}  ProblemResponse
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /internal/tenants/{id}/members [get]
func (h *TenantRosterHandler) ListMembers(c *gin.Context) {
	tenantID, err := parseTenantIDParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	if s := c.Query("status"); s != "" && s != "active" {
		HandleError(c, domain.NewError(domain.ErrValidation, "status must be active").
			WithDetails(map[string]any{"code": "invalid_status_filter"}))
		return
	}
	limit, err := parseLimitParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	var cursor *domain.TenantMemberCursor
	var cur domain.TenantMemberCursor
	if ok, err := decodeCursorParam(c, &cur); err != nil {
		HandleError(c, err)
		return
	} else if ok {
		cursor = &cur
	}
	filter := domain.TenantMemberFilter{}
	if roleIDStr := c.Query("role_id"); roleIDStr != "" {
		id, perr := uuid.Parse(roleIDStr)
		if perr != nil {
			HandleError(c, domain.NewError(domain.ErrValidation, "role_id is not a valid UUID").
				WithDetails(map[string]any{"code": "invalid_uuid"}))
			return
		}
		filter.RoleID = &id
	}
	if raw := c.Query("department_id"); raw != "" {
		id, perr := uuid.Parse(raw)
		if perr != nil {
			HandleError(c, domain.NewError(domain.ErrValidation, "department_id is not a valid UUID").
				WithDetails(map[string]any{"code": "invalid_uuid"}))
			return
		}
		filter.DepartmentID = &id
	}
	page, err := h.svc.ListMembers(c.Request.Context(), tenantID, filter, cursor, limit)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := TenantMemberIDListResponse{Items: make([]TenantMemberIDItem, len(page.UserIDs))}
	for i, id := range page.UserIDs {
		resp.Items[i] = TenantMemberIDItem{UserID: id}
	}
	if page.NextCursor != nil {
		resp.NextCursor = encodeCursor(page.NextCursor)
	}
	c.JSON(http.StatusOK, resp)
}
