package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// logoStoreTimeout bounds each S3 call so a slow bucket cannot hold a request.
const logoStoreTimeout = 10 * time.Second

// BrandingService owns the tenant logo flow (LLD rev 2.73, P-36/P-37):
// presign-then-confirm, like User Profile's signature upload. Org & Membership
// owns the logo and display name (tenants.name); the bytes live in S3.
//
// Authorization (tenant_owner / tenant_admin) is the handler's job, as for
// every tenant-facing route; this service enforces the plan entitlement
// (custom_branding), the key layout and the object checks.
type BrandingService struct {
	tenants  *TenantService
	repo     port.TenantRepository
	store    port.TenantLogoStore
	txRunner port.TxRunner
}

// NewBrandingService wires the service. store may be nil (branding storage
// not configured): both operations then answer 503 dependency_unavailable.
func NewBrandingService(tenants *TenantService, repo port.TenantRepository, store port.TenantLogoStore, txRunner port.TxRunner) *BrandingService {
	return &BrandingService{tenants: tenants, repo: repo, store: store, txRunner: txRunner}
}

// requireBranding is the plan check: refuses with 403 feature_not_entitled
// when the effective custom_branding is none. Fail-closed: a Catalog outage
// with no override is the same 503 as the other plan-dependent writes.
func (s *BrandingService) requireBranding(ctx context.Context, tenantID uuid.UUID) error {
	if s.store == nil {
		return domain.NewError(domain.ErrDependencyUnavailable, "branding storage is not configured")
	}
	t, err := s.tenants.Get(ctx, tenantID)
	if err != nil {
		return err
	}
	level, planErr := s.tenants.EffectiveBranding(ctx, t)
	if domain.BrandingEnabled(level) {
		return nil
	}
	if planErr != nil {
		return planErr
	}
	return domain.NewError(domain.ErrFeatureNotEntitled, "the tenant's plan does not include custom branding").
		WithDetails(map[string]any{"feature": "custom_branding", "plan": string(t.Plan)})
}

// PresignLogo is P-36: validates the declared type and size, checks the plan,
// and returns a presigned PUT for a fresh tenants/<id>/branding/logo-<uuid>.
func (s *BrandingService) PresignLogo(ctx context.Context, tenantID uuid.UUID, contentType string, byteSize int64) (*port.LogoPresign, error) {
	if !domain.IsAllowedLogoContentType(contentType) {
		return nil, domain.NewError(domain.ErrValidation, "content_type must be image/png or image/jpeg").
			WithDetails(map[string]any{"code": "invalid_content_type", "received": contentType})
	}
	if byteSize <= 0 || byteSize > domain.MaxLogoSizeBytes {
		return nil, domain.NewError(domain.ErrValidation,
			fmt.Sprintf("byte_size must be between 1 and %d", domain.MaxLogoSizeBytes)).
			WithDetails(map[string]any{"code": "invalid_byte_size", "max_bytes": domain.MaxLogoSizeBytes})
	}
	if err := s.requireBranding(ctx, tenantID); err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, logoStoreTimeout)
	defer cancel()
	return s.store.PresignPut(sctx, domain.NewLogoKey(tenantID), contentType, byteSize)
}

// ConfirmLogo is P-37: verifies the uploaded object (HEAD: exists, allowed
// type, size within the cap), stores its key as the tenant's logo and, in the
// same transaction, enqueues TenantSettingChanged (setting=logo_key) and the
// config.tenant_setting.changed audit entry. The previous logo object is
// deleted after commit, best effort. Replaying a confirm for the current logo
// is a no-op returning the tenant unchanged.
func (s *BrandingService) ConfirmLogo(ctx context.Context, tenantID uuid.UUID, objectKey string) (*domain.Tenant, error) {
	if !domain.IsLogoKeyFor(tenantID, objectKey) {
		return nil, domain.NewError(domain.ErrValidation, "object_key is not a logo key issued for this tenant").
			WithDetails(map[string]any{"code": "invalid_object_key"})
	}
	if err := s.requireBranding(ctx, tenantID); err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, logoStoreTimeout)
	defer cancel()
	info, err := s.store.Head(hctx, objectKey)
	if err != nil {
		return nil, err
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(info.ContentType, ";", 2)[0]))
	if !domain.IsAllowedLogoContentType(ct) || info.Size <= 0 || info.Size > domain.MaxLogoSizeBytes {
		// Not a logo we accept: drop it so it cannot be confirmed later.
		_ = s.store.Delete(hctx, objectKey)
		return nil, domain.NewError(domain.ErrInvalidLogoObject,
			fmt.Sprintf("the uploaded object must be image/png or image/jpeg of at most %d bytes", domain.MaxLogoSizeBytes)).
			WithDetails(map[string]any{"content_type": info.ContentType, "byte_size": info.Size})
	}

	var updated *domain.Tenant
	var oldKey string
	run := func(txCtx context.Context) error {
		updated, oldKey = nil, ""
		if err := s.repo.LockByID(txCtx, tenantID); err != nil {
			return err
		}
		before, err := s.repo.FindByID(txCtx, tenantID)
		if err != nil {
			return err
		}
		if before.LogoKey != nil {
			oldKey = *before.LogoKey
		}
		if oldKey == objectKey {
			updated = before // replay: nothing changed, nothing emitted
			return nil
		}
		row, err := s.repo.SetLogoKey(txCtx, tenantID, objectKey)
		if err != nil {
			return err
		}
		updated = row
		if err := s.tenants.enqueueSettingChanged(txCtx, tenantID, "logo_key", oldKey, objectKey); err != nil {
			return err
		}
		if rec, ok := port.AuditRecorderFromContext(txCtx); ok {
			change := map[string]any{"new": objectKey}
			if oldKey != "" {
				change["old"] = oldKey
			}
			return recordTenantSettingAudit(txCtx, rec, row, map[string]any{"logo_key": change})
		}
		return nil
	}
	if s.txRunner != nil {
		err = s.txRunner.RunInTx(ctx, run)
	} else {
		err = run(ctx)
	}
	if err != nil {
		return nil, err
	}
	if oldKey == objectKey {
		return updated, nil
	}

	// CACHE-6: evict after commit — om:tenant feeds P-1, P-35 and I-17.
	s.tenants.invalidateCache(ctx, tenantID)
	if oldKey != "" {
		dctx, dcancel := context.WithTimeout(context.WithoutCancel(ctx), logoStoreTimeout)
		defer dcancel()
		// A failed delete leaves an orphaned object only; the bucket's
		// lifecycle rule sweeps it.
		_ = s.store.Delete(dctx, oldKey)
	}
	return updated, nil
}
