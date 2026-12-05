//go:build integration

// Tenant logo (LLD rev 2.73) against real Postgres: logo_key column and its
// scope CHECK, SetLogoKey under RLS, the confirm flow's transactional outbox
// event + audit entry, and the plan check.
package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
)

type pgLogoStore struct {
	info    port.LogoObjectInfo
	deleted []string
}

func (s *pgLogoStore) PresignPut(_ context.Context, key, _ string, _ int64) (*port.LogoPresign, error) {
	return &port.LogoPresign{URL: "https://s3.example/" + key, ObjectKey: key}, nil
}
func (s *pgLogoStore) Head(context.Context, string) (*port.LogoObjectInfo, error) {
	i := s.info
	return &i, nil
}
func (s *pgLogoStore) Delete(_ context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	return nil
}

func TestTenantLogo_SetLogoKey_RoundTripsAndBumpsVersion(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantID := seedTenant(t, ctx, fx.rawPool, "logo-set")
	tctx := withTenant(ctx, tenantID)

	before, err := fx.Tenants.FindByID(tctx, tenantID)
	require.NoError(t, err)
	assert.Nil(t, before.LogoKey, "a new tenant has no logo")

	key := domain.NewLogoKey(tenantID)
	updated, err := fx.Tenants.SetLogoKey(tctx, tenantID, key)
	require.NoError(t, err)
	require.NotNil(t, updated.LogoKey)
	assert.Equal(t, key, *updated.LogoKey)
	assert.Equal(t, before.RecordVersion+1, updated.RecordVersion, "the touch trigger bumps record_version")

	again, err := fx.Tenants.FindByID(tctx, tenantID)
	require.NoError(t, err)
	require.NotNil(t, again.LogoKey)
	assert.Equal(t, key, *again.LogoKey)
}

func TestTenantLogo_ScopeCheck_RejectsOtherTenantsKeyAndJunk(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	a := seedTenant(t, ctx, fx.rawPool, "logo-chk-a")
	b := seedTenant(t, ctx, fx.rawPool, "logo-chk-b")

	for _, bad := range []string{
		domain.NewLogoKey(b),             // another tenant's prefix
		"signatures/" + uuid.NewString(), // outside the layout
		"",                               // empty is not NULL
	} {
		_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET logo_key = $2 WHERE id = $1`, a, bad)
		require.Error(t, err, "key %q must violate tenants_logo_key_scoped", bad)
		assert.Contains(t, err.Error(), "tenants_logo_key_scoped")
	}
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET logo_key = NULL WHERE id = $1`, a)
	require.NoError(t, err, "NULL stays valid")
}

func TestTenantLogo_SetLogoKey_RLSBlocksOtherTenant(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	a := seedTenant(t, ctx, fx.rawPool, "logo-rls-a")
	b := seedTenant(t, ctx, fx.rawPool, "logo-rls-b")

	// Caller bound to tenant A tries to write tenant B's logo.
	_, err := fx.Tenants.SetLogoKey(withTenant(ctx, a), b, domain.NewLogoKey(b))
	assert.ErrorIs(t, err, domain.ErrTenantNotFound)
	var got *string
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT logo_key FROM tenants WHERE id = $1`, b).Scan(&got))
	assert.Nil(t, got, "tenant B's logo is untouched")
}

func brandingSvc(fx *testFixtures, store port.TenantLogoStore) *service.BrandingService {
	tenants := service.NewTenantService(fx.Tenants, nil, fx.RP).
		WithPlanCatalog(fx.CatalogPlans).WithTxRunner(fx.txRunner)
	return service.NewBrandingService(tenants, fx.Tenants, store, fx.txRunner)
}

func TestTenantLogo_Confirm_WritesKeyEventAndAuditAtomically(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantID := seedTenant(t, ctx, fx.rawPool, "logo-confirm")
	_, err := fx.rawPool.Exec(ctx, `UPDATE tenants SET plan = 'pro' WHERE id = $1`, tenantID) // custom_branding=logo
	require.NoError(t, err)
	store := &pgLogoStore{info: port.LogoObjectInfo{Size: 1000, ContentType: "image/png"}}
	svc := brandingSvc(fx, store)
	tctx := withTenant(ctx, tenantID)

	k1 := domain.NewLogoKey(tenantID)
	got, err := svc.ConfirmLogo(tctx, tenantID, k1)
	require.NoError(t, err)
	assert.Equal(t, k1, *got.LogoKey)
	assert.Equal(t, 1, fx.countOutboxEvents(t, ctx, tenantID), "TenantSettingChanged queued in the same tx")
	entries := queuedAudit(t, fx, port.AuditEntryTenantSettingChanged)
	var mine int
	for _, e := range entries {
		if e.TenantID == tenantID {
			mine++
		}
	}
	assert.Equal(t, 1, mine, "one config.tenant_setting.changed entry")

	// Replace: new key stored, old object deleted, second event.
	k2 := domain.NewLogoKey(tenantID)
	_, err = svc.ConfirmLogo(tctx, tenantID, k2)
	require.NoError(t, err)
	assert.Equal(t, []string{k1}, store.deleted)
	assert.Equal(t, 2, fx.countOutboxEvents(t, ctx, tenantID))

	// Replay of the same confirm: nothing new.
	_, err = svc.ConfirmLogo(tctx, tenantID, k2)
	require.NoError(t, err)
	assert.Equal(t, 2, fx.countOutboxEvents(t, ctx, tenantID))

	// A wrong object never reaches the row.
	store.info = port.LogoObjectInfo{Size: 10, ContentType: "image/svg+xml"}
	_, err = svc.ConfirmLogo(tctx, tenantID, domain.NewLogoKey(tenantID))
	assert.ErrorIs(t, err, domain.ErrInvalidLogoObject)
	var stored string
	require.NoError(t, fx.rawPool.QueryRow(ctx, `SELECT logo_key FROM tenants WHERE id = $1`, tenantID).Scan(&stored))
	assert.Equal(t, k2, stored)
}

func TestTenantLogo_PlanNone_IsRefused_AndDowngradeKeepsLogo(t *testing.T) {
	t.Parallel()
	fx := buildTestFixtures(t)
	ctx := context.Background()
	tenantID := seedTenant(t, ctx, fx.rawPool, "logo-plan") // seedTenant: starter, custom_branding=none
	store := &pgLogoStore{info: port.LogoObjectInfo{Size: 1000, ContentType: "image/png"}}
	svc := brandingSvc(fx, store)
	tctx := withTenant(ctx, tenantID)

	_, err := svc.PresignLogo(tctx, tenantID, "image/png", 1000)
	assert.ErrorIs(t, err, domain.ErrFeatureNotEntitled)
	_, err = svc.ConfirmLogo(tctx, tenantID, domain.NewLogoKey(tenantID))
	assert.ErrorIs(t, err, domain.ErrFeatureNotEntitled)

	// Upgrade, upload, then downgrade: the stored logo stays and reads as disabled.
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET plan = 'pro' WHERE id = $1`, tenantID)
	require.NoError(t, err)
	k := domain.NewLogoKey(tenantID)
	_, err = svc.ConfirmLogo(tctx, tenantID, k)
	require.NoError(t, err)
	_, err = fx.rawPool.Exec(ctx, `UPDATE tenants SET plan = 'starter' WHERE id = $1`, tenantID)
	require.NoError(t, err)

	tenants := service.NewTenantService(fx.Tenants, nil, fx.RP).WithPlanCatalog(fx.CatalogPlans)
	row, err := tenants.Get(tctx, tenantID)
	require.NoError(t, err)
	require.NotNil(t, row.LogoKey)
	assert.Equal(t, k, *row.LogoKey, "downgrade keeps the stored logo")
	level, err := tenants.EffectiveBranding(tctx, row)
	require.NoError(t, err)
	assert.False(t, domain.BrandingEnabled(level))
}
