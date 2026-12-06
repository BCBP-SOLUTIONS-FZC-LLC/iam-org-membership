package http

import (
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/gin-gonic/gin"
)

// OperatorQueryHandler serves the operator console's read routes O-8, O-9 and
// O-10 under /api/v1/operator/*. Same gate as O-4/O-7: RequireOperatorRole on
// the group plus requireOperator in every handler (AUTH-6/AUTH-7).
type OperatorQueryHandler struct {
	svc *service.OperatorQueryService
}

func NewOperatorQueryHandler(svc *service.OperatorQueryService) *OperatorQueryHandler {
	return &OperatorQueryHandler{svc: svc}
}

// ── O-8 GET /operator/tenants ─────────────────────────────────────────

// ListTenants is O-8 — operator tenant list/search.
//
// @Summary      O-8 — List and search tenants (operator, cross-tenant, cursor-paginated)
// @Description  Live tenants only (offboarded tenants are soft-deleted and not listed), ordered by creation time. Filters: `status`, `plan`, `ownerless=true` (O4: tenants with `ownerless_since`), `q` (case-insensitive substring of slug or name). Reads through the BYPASSRLS pool, so it is cross-tenant by design and has no tenant in its path: the gateway must still send a syntactically valid `x-tenant-id` (use the nil UUID). 400 invalid_status_filter | invalid_plan_filter | invalid_ownerless_filter | invalid_query | invalid_limit | invalid_cursor.
// @Tags         operator
// @Produce      json
// @Param        status     query     string   false  "Subscription status"  Enums(trial,active,past_due,cancelled,suspended,trial_expired)
// @Param        plan       query     string   false  "Plan tier, e.g. starter | pro | enterprise"
// @Param        ownerless  query     boolean  false  "true = only tenants with ownerless_since set"
// @Param        q          query     string   false  "Case-insensitive substring of slug or name (max 100)"
// @Param        limit      query     integer  false  "Page size (1..100, default 50)"
// @Param        cursor     query     string   false  "Opaque cursor from the previous response"
// @Success      200        {object}  OperatorTenantListResponse
// @Failure      400        {object}  ProblemResponse
// @Failure      403        {object}  ProblemResponse
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /operator/tenants [get]
func (h *OperatorQueryHandler) ListTenants(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		HandleError(c, err)
		return
	}
	limit, err := parseLimitParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	var cursor *domain.OperatorTenantListCursor
	var cur domain.OperatorTenantListCursor
	if ok, err := decodeCursorParam(c, &cur); err != nil {
		HandleError(c, err)
		return
	} else if ok {
		cursor = &cur
	}
	filter := domain.OperatorTenantListFilter{
		Status: domain.SubscriptionStatus(c.Query("status")),
		Plan:   domain.TenantPlan(c.Query("plan")),
		Query:  c.Query("q"),
	}
	switch c.Query("ownerless") {
	case "", "false":
	case "true":
		filter.OwnerlessOnly = true
	default:
		HandleError(c, domain.NewError(domain.ErrValidation, "invalid ownerless").
			WithDetails(map[string]any{"code": "invalid_ownerless_filter"}))
		return
	}
	page, err := h.svc.ListTenants(c.Request.Context(), filter, cursor, limit)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := OperatorTenantListResponse{Items: make([]OperatorTenantListItem, len(page.Items))}
	for i, t := range page.Items {
		resp.Items[i] = OperatorTenantListItem{
			ID: t.ID, Slug: t.Slug, Name: t.Name, Plan: t.Plan, Status: t.Status,
			OwnerlessSince: t.OwnerlessSince, CreatedAt: t.CreatedAt,
		}
	}
	if page.NextCursor != nil {
		resp.NextCursor = encodeCursor(page.NextCursor)
	}
	c.JSON(http.StatusOK, resp)
}

// ── O-9 GET /operator/tenants/:id/feature-flags ───────────────────────

// GetFeatureFlags is O-9 — the read beside O-4.
//
// @Summary      O-9 — Read a tenant's current feature-flag overrides (operator)
// @Description  Returns the override delta O-4 replaces, with the `record_version` O-4 requires. Operators have no tenant token, so P-1 is not available to them. 404 tenant_not_found for an unknown or offboarded tenant.
// @Tags         operator
// @Produce      json
// @Param        id   path      string  true  "Tenant UUID"  format(uuid)
// @Success      200  {object}  OperatorFeatureFlagsResponse
// @Failure      400  {object}  ProblemResponse
// @Failure      403  {object}  ProblemResponse
// @Failure      404  {object}  ProblemResponse
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /operator/tenants/{id}/feature-flags [get]
func (h *OperatorQueryHandler) GetFeatureFlags(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		HandleError(c, err)
		return
	}
	tenantID, err := parseTenantIDParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	ctx := c.Request.Context()
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.TenantID = tenantID.String()
	ctx = pgcommon.WithGUCSet(ctx, g)
	t, err := h.svc.GetFeatureFlags(ctx, tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	flags := t.FeatureFlags
	if flags == nil {
		flags = map[string]any{}
	}
	c.JSON(http.StatusOK, OperatorFeatureFlagsResponse{
		TenantID: t.ID, FeatureFlags: flags, RecordVersion: t.RecordVersion, UpdatedAt: t.UpdatedAt,
	})
}

// ── O-10 GET /operator/tenants/:id/members ────────────────────────────

// ListMembers is O-10 — a tenant's active members for the O-7 picker.
//
// @Summary      O-10 — List a tenant's active members (operator, ids and roles only)
// @Description  Active members with their tenant roles (the derived `member` is always present). No display names or emails: those live in User Profile, whose batch lookup is tenant-scoped, so the console must resolve names itself or show ids. Suspended members are not listed. 404 tenant_not_found for an unknown or offboarded tenant.
// @Tags         operator
// @Produce      json
// @Param        id      path      string   true   "Tenant UUID"  format(uuid)
// @Param        limit   query     integer  false  "Page size (1..100, default 50)"
// @Param        cursor  query     string   false  "Opaque cursor from the previous response"
// @Success      200     {object}  OperatorMemberListResponse
// @Failure      400     {object}  ProblemResponse
// @Failure      403     {object}  ProblemResponse
// @Failure      404     {object}  ProblemResponse
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /operator/tenants/{id}/members [get]
func (h *OperatorQueryHandler) ListMembers(c *gin.Context) {
	if err := requireOperator(c); err != nil {
		HandleError(c, err)
		return
	}
	tenantID, err := parseTenantIDParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	limit, err := parseLimitParam(c)
	if err != nil {
		HandleError(c, err)
		return
	}
	var cursor *domain.MembershipListCursor
	var cur domain.MembershipListCursor
	if ok, err := decodeCursorParam(c, &cur); err != nil {
		HandleError(c, err)
		return
	} else if ok {
		cursor = &cur
	}
	ctx := c.Request.Context()
	g, _ := pgcommon.GUCSetFromContext(ctx)
	g.TenantID = tenantID.String()
	ctx = pgcommon.WithGUCSet(ctx, g)
	page, err := h.svc.ListActiveMembers(ctx, tenantID, cursor, limit)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := OperatorMemberListResponse{Items: make([]OperatorMemberItem, len(page.Items))}
	for i, it := range page.Items {
		roles := make([]string, len(it.Roles))
		for j, r := range it.Roles {
			roles[j] = string(r)
		}
		resp.Items[i] = OperatorMemberItem{UserID: it.UserID, Roles: roles}
	}
	if page.NextCursor != nil {
		resp.NextCursor = encodeCursor(page.NextCursor)
	}
	c.JSON(http.StatusOK, resp)
}
