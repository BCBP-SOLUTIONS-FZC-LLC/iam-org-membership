// Tenant logo (P-36/P-37, LLD rev 2.73): plan check, key layout, object
// verification, event + audit + cache side effects.
package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLogoStore struct {
	info      *port.LogoObjectInfo
	headErr   error
	presigned []string
	deleted   []string
}

func (f *fakeLogoStore) PresignPut(_ context.Context, key, ct string, size int64) (*port.LogoPresign, error) {
	f.presigned = append(f.presigned, key+"|"+ct)
	return &port.LogoPresign{URL: "https://s3.example/" + key, ObjectKey: key, ExpiresIn: 5 * time.Minute}, nil
}
func (f *fakeLogoStore) Head(context.Context, string) (*port.LogoObjectInfo, error) {
	return f.info, f.headErr
}
func (f *fakeLogoStore) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

// logoRepo adds SetLogoKey to the shared evTenantRepo fake.
type logoRepo struct {
	evTenantRepo
	sets int
}

func (r *logoRepo) SetLogoKey(_ context.Context, _ uuid.UUID, key string) (*domain.Tenant, error) {
	r.sets++
	t := *r.tenant
	t.LogoKey = &key
	t.RecordVersion++
	t.UpdatedAt = time.Now()
	r.tenant = &t
	return &t, nil
}

type brandingFixture struct {
	svc    *service.BrandingService
	repo   *logoRepo
	store  *fakeLogoStore
	pub    *capturePublisher
	rec    *captureRecorder
	cache  *tsCache
	tenant *domain.Tenant
}

func newBranding(t *testing.T, plan *domain.Plan, planErr error, flags map[string]any) *brandingFixture {
	t.Helper()
	tenant := evTenant()
	if flags != nil {
		tenant.FeatureFlags = flags
	}
	repo := &logoRepo{evTenantRepo: evTenantRepo{tenant: tenant}}
	store := &fakeLogoStore{info: &port.LogoObjectInfo{Size: 2048, ContentType: "image/png"}}
	pub, rec, cache := &capturePublisher{}, &captureRecorder{}, newTSCache()
	tx := &auditTxRunner{pub: pub, rec: rec}
	tenants := service.NewTenantService(repo, cache, &evRP{}).
		WithPlanCatalog(&fakePlanReader{plan: plan, err: planErr})
	return &brandingFixture{
		svc:  service.NewBrandingService(tenants, repo, store, tx),
		repo: repo, store: store, pub: pub, rec: rec, cache: cache, tenant: tenant,
	}
}

var logoPlan = &domain.Plan{Code: domain.PlanPro, CustomBranding: domain.BrandingLogo}
var nonePlan = &domain.Plan{Code: domain.PlanPro, CustomBranding: domain.BrandingNone}

func TestBranding_Presign_KeyLayoutAndLimits(t *testing.T) {
	f := newBranding(t, logoPlan, nil, nil)
	res, err := f.svc.PresignLogo(context.Background(), f.tenant.ID, "image/jpeg", 1024)
	require.NoError(t, err)
	assert.True(t, domain.IsLogoKeyFor(f.tenant.ID, res.ObjectKey), "tenants/<id>/branding/logo-<uuid>: %s", res.ObjectKey)

	for _, tc := range []struct {
		name string
		ct   string
		size int64
		code string
	}{
		{"webp refused", "image/webp", 10, "invalid_content_type"},
		{"svg refused", "image/svg+xml", 10, "invalid_content_type"},
		{"gif refused", "image/gif", 10, "invalid_content_type"},
		{"zero size", "image/png", 0, "invalid_byte_size"},
		{"over 1MB", "image/png", domain.MaxLogoSizeBytes + 1, "invalid_byte_size"},
	} {
		_, err := f.svc.PresignLogo(context.Background(), f.tenant.ID, tc.ct, tc.size)
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, tc.name)
		assert.ErrorIs(t, err, domain.ErrValidation, tc.name)
		assert.Equal(t, tc.code, de.Details["code"], tc.name)
	}
	_, err = f.svc.PresignLogo(context.Background(), f.tenant.ID, "image/png", domain.MaxLogoSizeBytes)
	assert.NoError(t, err, "exactly 1 MB is allowed")
}

func TestBranding_PlanCheck_NoneIsRefused(t *testing.T) {
	f := newBranding(t, nonePlan, nil, nil)
	_, err := f.svc.PresignLogo(context.Background(), f.tenant.ID, "image/png", 10)
	assert.ErrorIs(t, err, domain.ErrFeatureNotEntitled)
	_, err = f.svc.ConfirmLogo(context.Background(), f.tenant.ID, domain.NewLogoKey(f.tenant.ID))
	assert.ErrorIs(t, err, domain.ErrFeatureNotEntitled)
	assert.Empty(t, f.store.presigned)
	assert.Zero(t, f.repo.sets)
}

func TestBranding_TenantFlagOverridesPlan(t *testing.T) {
	// Plan has none, operator override grants logo.
	f := newBranding(t, nonePlan, nil, map[string]any{"custom_branding": "logo"})
	_, err := f.svc.PresignLogo(context.Background(), f.tenant.ID, "image/png", 10)
	assert.NoError(t, err)
	// Plan has logo, operator override revokes it.
	g := newBranding(t, logoPlan, nil, map[string]any{"custom_branding": "none"})
	_, err = g.svc.PresignLogo(context.Background(), g.tenant.ID, "image/png", 10)
	assert.ErrorIs(t, err, domain.ErrFeatureNotEntitled)
}

func TestBranding_CatalogDown_FailsClosedUnlessOverridden(t *testing.T) {
	down := domain.NewError(domain.ErrCatalogUnavailable, "down")
	f := newBranding(t, nil, down, nil)
	_, err := f.svc.PresignLogo(context.Background(), f.tenant.ID, "image/png", 10)
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)

	g := newBranding(t, nil, down, map[string]any{"custom_branding": "logo"})
	_, err = g.svc.PresignLogo(context.Background(), g.tenant.ID, "image/png", 10)
	assert.NoError(t, err, "an explicit tenant override needs no plan row")
}

func TestBranding_Confirm_StoresKeyEmitsEventAuditAndEvicts(t *testing.T) {
	f := newBranding(t, logoPlan, nil, nil)
	key := domain.NewLogoKey(f.tenant.ID)
	got, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key)
	require.NoError(t, err)
	require.NotNil(t, got.LogoKey)
	assert.Equal(t, key, *got.LogoKey)

	require.Len(t, f.pub.events, 1)
	ev := f.pub.events[0]
	assert.Equal(t, domain.EventTenantSettingChanged, ev.Type)
	p, ok := ev.Data.(domain.TenantSettingChangedPayload)
	require.True(t, ok)
	assert.Equal(t, "logo_key", p.Setting)
	assert.Equal(t, "", p.OldValue)
	assert.Equal(t, key, p.NewValue)

	require.Len(t, f.rec.entries, 1)
	assert.Equal(t, port.AuditEntryTenantSettingChanged, f.rec.entries[0].EntryType)
	assert.Equal(t, map[string]any{"new": key}, f.rec.entries[0].Metadata["logo_key"])

	assert.Contains(t, f.cache.del, "om:tenant:"+f.tenant.ID.String(), "I-17/P-1 cache evicted")
	assert.Empty(t, f.store.deleted, "no previous logo to delete")
}

func TestBranding_Confirm_ReplaceDeletesOldObject_ReplayIsNoop(t *testing.T) {
	f := newBranding(t, logoPlan, nil, nil)
	oldKey := domain.NewLogoKey(f.tenant.ID)
	f.tenant.LogoKey = &oldKey
	newKey := domain.NewLogoKey(f.tenant.ID)

	_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, newKey)
	require.NoError(t, err)
	assert.Equal(t, []string{oldKey}, f.store.deleted)
	p := f.pub.events[0].Data.(domain.TenantSettingChangedPayload)
	assert.Equal(t, oldKey, p.OldValue)
	assert.Equal(t, map[string]any{"old": oldKey, "new": newKey}, f.rec.entries[0].Metadata["logo_key"])

	// Replay of the same confirm: no write, no event, no audit entry, no delete.
	_, err = f.svc.ConfirmLogo(context.Background(), f.tenant.ID, newKey)
	require.NoError(t, err)
	assert.Equal(t, 1, f.repo.sets)
	assert.Len(t, f.pub.events, 1)
	assert.Len(t, f.rec.entries, 1)
	assert.Len(t, f.store.deleted, 1)
}

func TestBranding_Confirm_RejectsForeignOrMalformedKey(t *testing.T) {
	f := newBranding(t, logoPlan, nil, nil)
	for _, key := range []string{
		"",
		domain.NewLogoKey(uuid.New()), // another tenant's prefix
		"tenants/" + f.tenant.ID.String() + "/branding/logo-../x",
		domain.LogoKeyPrefix(f.tenant.ID) + "not-a-uuid",
		"signatures/" + uuid.NewString(),
	} {
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key)
		var de *domain.DomainError
		require.ErrorAs(t, err, &de, key)
		assert.Equal(t, "invalid_object_key", de.Details["code"], key)
	}
	assert.Zero(t, f.repo.sets)
}

func TestBranding_Confirm_ObjectChecks(t *testing.T) {
	key := func(f *brandingFixture) string { return domain.NewLogoKey(f.tenant.ID) }

	t.Run("missing object", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.headErr = domain.NewError(domain.ErrLogoObjectNotFound, "nope")
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key(f))
		assert.ErrorIs(t, err, domain.ErrLogoObjectNotFound)
		assert.Zero(t, f.repo.sets)
	})
	t.Run("wrong type is rejected and deleted", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.info = &port.LogoObjectInfo{Size: 100, ContentType: "image/svg+xml"}
		k := key(f)
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, k)
		assert.ErrorIs(t, err, domain.ErrInvalidLogoObject)
		assert.Equal(t, []string{k}, f.store.deleted)
		assert.Zero(t, f.repo.sets)
	})
	t.Run("webp is rejected and deleted", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.info = &port.LogoObjectInfo{Size: 100, ContentType: "image/webp"}
		k := key(f)
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, k)
		assert.ErrorIs(t, err, domain.ErrInvalidLogoObject)
		assert.Equal(t, []string{k}, f.store.deleted)
		assert.Zero(t, f.repo.sets)
	})
	t.Run("oversize is rejected", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.info = &port.LogoObjectInfo{Size: domain.MaxLogoSizeBytes + 1, ContentType: "image/png"}
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key(f))
		assert.ErrorIs(t, err, domain.ErrInvalidLogoObject)
	})
	t.Run("content type parameters are tolerated", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.info = &port.LogoObjectInfo{Size: 100, ContentType: "Image/JPEG; charset=binary"}
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key(f))
		assert.NoError(t, err)
	})
	t.Run("storage error passes through", func(t *testing.T) {
		f := newBranding(t, logoPlan, nil, nil)
		f.store.headErr = domain.NewError(domain.ErrDependencyUnavailable, "s3 down")
		_, err := f.svc.ConfirmLogo(context.Background(), f.tenant.ID, key(f))
		assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
	})
}

func TestBranding_NoStoreConfigured_Is503(t *testing.T) {
	f := newBranding(t, logoPlan, nil, nil)
	tenants := service.NewTenantService(f.repo, f.cache, &evRP{}).WithPlanCatalog(&fakePlanReader{plan: logoPlan})
	svc := service.NewBrandingService(tenants, f.repo, nil, nil)
	_, err := svc.PresignLogo(context.Background(), f.tenant.ID, "image/png", 10)
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
	_, err = svc.ConfirmLogo(context.Background(), f.tenant.ID, domain.NewLogoKey(f.tenant.ID))
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestBranding_DowngradeKeepsLogoKey_EffectiveBrandingNone(t *testing.T) {
	f := newBranding(t, nonePlan, nil, nil)
	k := domain.NewLogoKey(f.tenant.ID)
	f.tenant.LogoKey = &k
	tenants := service.NewTenantService(f.repo, f.cache, &evRP{}).WithPlanCatalog(&fakePlanReader{plan: nonePlan})
	got, err := tenants.Get(context.Background(), f.tenant.ID)
	require.NoError(t, err)
	require.NotNil(t, got.LogoKey, "the stored logo survives the downgrade")
	level, err := tenants.EffectiveBranding(context.Background(), got)
	require.NoError(t, err)
	assert.False(t, domain.BrandingEnabled(level))
}

func TestDomain_EffectiveBranding(t *testing.T) {
	assert.Equal(t, domain.BrandingNone, domain.EffectiveBranding(nil, nil))
	assert.Equal(t, domain.BrandingLogo, domain.EffectiveBranding(logoPlan, map[string]any{}))
	assert.Equal(t, domain.BrandingLogo, domain.EffectiveBranding(nonePlan, map[string]any{"custom_branding": true}))
	assert.Equal(t, domain.BrandingNone, domain.EffectiveBranding(logoPlan, map[string]any{"custom_branding": false}))
	assert.Equal(t, domain.BrandingLogo, domain.EffectiveBranding(nil, map[string]any{"custom_branding": "logo"}))
}
