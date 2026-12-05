package domain

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Tenant branding (LLD rev 2.73). Org & Membership owns the tenant's logo:
// the bytes live in S3, tenants.logo_key holds the bare object key, and the
// tenant's display name is tenants.name (served as display_name).

// MaxLogoSizeBytes is the upload size cap: 1 MB.
const MaxLogoSizeBytes int64 = 1 << 20

// Logo content types: png and jpeg only (rev 2.75). SVG is refused because it
// can carry script; WebP is refused because Outlook desktop cannot render it
// in email, and the logo is embedded in tenant emails.
const (
	LogoContentTypePNG  = "image/png"
	LogoContentTypeJPEG = "image/jpeg"
)

// IsAllowedLogoContentType reports whether ct is an accepted logo type.
func IsAllowedLogoContentType(ct string) bool {
	switch ct {
	case LogoContentTypePNG, LogoContentTypeJPEG:
		return true
	}
	return false
}

// LogoKeyPrefix is the S3 key prefix every logo of the tenant lives under.
func LogoKeyPrefix(tenantID uuid.UUID) string {
	return fmt.Sprintf("tenants/%s/branding/logo-", tenantID)
}

// NewLogoKey mints the object key of a new upload:
// tenants/<tenant_id>/branding/logo-<uuid>. Each upload gets its own key, so a
// replaced logo never changes what an already-issued reference resolves to.
func NewLogoKey(tenantID uuid.UUID) string {
	return LogoKeyPrefix(tenantID) + uuid.NewString()
}

// IsLogoKeyFor reports whether key is a well-formed logo key of tenantID: the
// tenant prefix followed by exactly one UUID. Confirm accepts nothing else, so
// a caller can neither point the tenant at another tenant's object nor at an
// arbitrary key in the bucket.
func IsLogoKeyFor(tenantID uuid.UUID, key string) bool {
	rest, ok := strings.CutPrefix(key, LogoKeyPrefix(tenantID))
	if !ok {
		return false
	}
	_, err := uuid.Parse(rest)
	return err == nil && len(rest) == 36
}

// EffectiveBranding resolves a tenant's custom_branding entitlement: the
// per-tenant feature_flags override (O-4) wins over the plan's custom_branding
// (PLAN-6, the same per-key replacement as every other flag). plan may be nil
// (catalog gave no row); the result is then BrandingNone unless overridden.
func EffectiveBranding(plan *Plan, tenantFlags map[string]any) BrandingLevel {
	level := BrandingNone
	if plan != nil && plan.CustomBranding != "" {
		level = plan.CustomBranding
	}
	if v, ok := tenantFlags["custom_branding"]; ok {
		switch o := v.(type) {
		case string:
			level = BrandingLevel(o)
		case bool:
			if o {
				level = BrandingLogo
			} else {
				level = BrandingNone
			}
		}
	}
	if level == "" {
		return BrandingNone
	}
	return level
}

// BrandingEnabled reports whether level allows a custom logo.
func BrandingEnabled(level BrandingLevel) bool { return level != BrandingNone && level != "" }
