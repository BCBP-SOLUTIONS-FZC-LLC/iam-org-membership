package http

import (
	"net/http"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// BrandingHandler serves P-36 and P-37, the tenant logo upload (LLD rev 2.73).
type BrandingHandler struct {
	svc     *service.BrandingService
	tenants *service.TenantService
}

func NewBrandingHandler(svc *service.BrandingService, tenants *service.TenantService) *BrandingHandler {
	return &BrandingHandler{svc: svc, tenants: tenants}
}

// adminTenantID resolves the path tenant and enforces the route's rule: the
// caller must be in that tenant and hold tenant_owner or tenant_admin (AUTH-2).
func (h *BrandingHandler) adminTenantID(c *gin.Context) (uuid.UUID, bool) {
	tenantID, err := parseTenantIDParam(c)
	if err != nil {
		HandleError(c, err)
		return uuid.Nil, false
	}
	rc, ok := requestctx.FromContext(c.Request.Context())
	if !ok {
		HandleError(c, domain.NewError(domain.ErrMissingIdentity, "missing identity"))
		return uuid.Nil, false
	}
	if rc.TenantID != tenantID {
		HandleError(c, domain.NewError(domain.ErrInsufficientRole, "cannot change another tenant's branding"))
		return uuid.Nil, false
	}
	if !rc.IsAdmin() {
		HandleError(c, domain.NewError(domain.ErrInsufficientRole, "tenant_admin or tenant_owner required"))
		return uuid.Nil, false
	}
	return tenantID, true
}

// PresignLogo is P-36.
//
// @Summary      P-36 — Request a tenant logo upload URL
// @Description  AUTH-2: tenant_owner or tenant_admin. Returns a short-lived presigned S3 PUT URL for a fresh key tenants/{tenant_id}/branding/logo-{uuid}. Accepted content types: image/png, image/jpeg; byte_size 1..1048576 (1 MB). The URL is signed for that exact Content-Type and length: the PUT must send the same Content-Type header or S3 answers 403 SignatureDoesNotMatch. Refused with 403 feature_not_entitled when the effective custom_branding entitlement (plan default overridden by the tenant flag) is none; 503 catalog_unavailable when the plan cannot be resolved. Then call P-37 with object_key.
// @Tags         tenant
// @Accept       json
// @Produce      json
// @Param        id       path      string              true  "Tenant UUID"  format(uuid)
// @Param        request  body      LogoPresignRequest  true  "Content type and exact size of the logo file"
// @Success      200      {object}  LogoPresignResponse
// @Failure      400      {object}  ProblemResponse  "invalid_content_type, invalid_byte_size"
// @Failure      403      {object}  ProblemResponse  "insufficient_role; feature_not_entitled (custom_branding is none); tenant lifecycle gates (tenant_read_only, tenant_suspended, ...)"
// @Failure      503      {object}  ProblemResponse  "catalog_unavailable, dependency_unavailable (storage)"
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /tenants/{id}/branding/logo/presign [post]
func (h *BrandingHandler) PresignLogo(c *gin.Context) {
	tenantID, ok := h.adminTenantID(c)
	if !ok {
		return
	}
	var req LogoPresignRequest
	if err := gincommon.ShouldBindJSON(c, &req); err != nil {
		HandleError(c, err)
		return
	}
	res, err := h.svc.PresignLogo(c.Request.Context(), tenantID, req.ContentType, req.ByteSize)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, LogoPresignResponse{
		UploadURL: res.URL,
		ObjectKey: res.ObjectKey,
		ExpiresIn: int(res.ExpiresIn.Seconds()),
	})
}

// ConfirmLogo is P-37.
//
// @Summary      P-37 — Confirm a tenant logo upload
// @Description  AUTH-2: tenant_owner or tenant_admin. Verifies with a HEAD that the object P-36 issued exists, is image/png or image/jpeg and is at most 1 MB, then stores its key as the tenant's logo_key and returns the tenant (200; replaying a confirm for the current logo is a no-op). In the same transaction it emits TenantSettingChanged (setting=logo_key; Notification acts only on residency_mode, AuthZ Enrichment on residency_mode) and the config.tenant_setting.changed audit entry; it then evicts the tenant cache and deletes the replaced logo object (best effort). The plan check repeats here: 403 feature_not_entitled when custom_branding is none. A logo kept across a downgrade is still returned; readers hide it when branding_enabled is false.
// @Tags         tenant
// @Accept       json
// @Produce      json
// @Param        id       path      string              true  "Tenant UUID"  format(uuid)
// @Param        request  body      LogoConfirmRequest  true  "Object key returned by P-36"
// @Success      200      {object}  TenantResponse
// @Failure      400      {object}  ProblemResponse  "invalid_object_key (not a logo key of this tenant)"
// @Failure      403      {object}  ProblemResponse  "insufficient_role; feature_not_entitled; tenant lifecycle gates"
// @Failure      422      {object}  ProblemResponse  "logo_object_not_found (nothing uploaded at the key), invalid_logo_object (wrong type or size; the object is deleted)"
// @Failure      503      {object}  ProblemResponse  "catalog_unavailable, dependency_unavailable (storage)"
// @Security     UserID
// @Security     TenantID
// @Security     TenantRoles
// @Router       /tenants/{id}/branding/logo/confirm [post]
func (h *BrandingHandler) ConfirmLogo(c *gin.Context) {
	tenantID, ok := h.adminTenantID(c)
	if !ok {
		return
	}
	var req LogoConfirmRequest
	if err := gincommon.ShouldBindJSON(c, &req); err != nil {
		HandleError(c, err)
		return
	}
	t, err := h.svc.ConfirmLogo(c.Request.Context(), tenantID, req.ObjectKey)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := TenantToResponse(t)
	level, _ := h.tenants.EffectiveBranding(c.Request.Context(), t)
	enabled := domain.BrandingEnabled(level)
	resp.BrandingEnabled = &enabled
	c.JSON(http.StatusOK, resp)
}
