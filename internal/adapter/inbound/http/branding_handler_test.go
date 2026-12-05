package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type brandStore struct{ info *port.LogoObjectInfo }

func (brandStore) PresignPut(_ context.Context, key, _ string, _ int64) (*port.LogoPresign, error) {
	return &port.LogoPresign{URL: "https://s3.example/" + key, ObjectKey: key, ExpiresIn: 5 * time.Minute}, nil
}
func (s brandStore) Head(context.Context, string) (*port.LogoObjectInfo, error) { return s.info, nil }
func (brandStore) Delete(context.Context, string) error                         { return nil }

type brandPlans struct{ level domain.BrandingLevel }

func (brandPlans) Plans(context.Context) ([]domain.Plan, error) { return nil, nil }
func (p brandPlans) PlanByCode(context.Context, domain.TenantPlan) (*domain.Plan, error) {
	return &domain.Plan{Code: domain.PlanPro, CustomBranding: p.level}, nil
}

type brandRepo struct {
	port.TenantRepositoryNoop
	t *domain.Tenant
}

func (r *brandRepo) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	c := *r.t
	return &c, nil
}
func (r *brandRepo) SetLogoKey(_ context.Context, _ uuid.UUID, key string) (*domain.Tenant, error) {
	r.t.LogoKey = &key
	r.t.RecordVersion++
	r.t.UpdatedAt = time.Now()
	c := *r.t
	return &c, nil
}

func newBrandingHandler(level domain.BrandingLevel) (*BrandingHandler, *TenantHandler, *brandRepo) {
	repo := &brandRepo{t: &domain.Tenant{ID: uuid.New(), Slug: "acme", Name: "Acme Ltd", Plan: domain.PlanPro,
		Status: domain.StatusActive, RecordVersion: 1, UpdatedAt: time.Now(), FeatureFlags: map[string]any{}}}
	tenants := service.NewTenantService(repo, happyCacheStub{}, &happyRPClient{}).WithPlanCatalog(brandPlans{level})
	store := brandStore{info: &port.LogoObjectInfo{Size: 4096, ContentType: "image/png"}}
	svc := service.NewBrandingService(tenants, repo, store, nil)
	return NewBrandingHandler(svc, tenants), NewTenantHandler(tenants), repo
}

func rcWith(tenantID uuid.UUID, roles ...string) *requestctx.RequestContext {
	return &requestctx.RequestContext{UserID: uuid.New(), TenantID: tenantID, Roles: roles}
}

func TestBrandingHandler_RolesAndTenantScope(t *testing.T) {
	h, _, repo := newBrandingHandler(domain.BrandingLogo)
	id := repo.t.ID
	body := `{"content_type":"image/png","byte_size":1000}`

	for _, tc := range []struct {
		name string
		rc   *requestctx.RequestContext
		path string
		want int
	}{
		{"member refused", rcWith(id, "member"), id.String(), http.StatusForbidden},
		{"tender_admin refused", rcWith(id, "tender_admin"), id.String(), http.StatusForbidden},
		{"other tenant refused", rcWith(uuid.New(), "tenant_owner"), id.String(), http.StatusForbidden},
		{"tenant_admin allowed", rcWith(id, "tenant_admin"), id.String(), http.StatusOK},
		{"tenant_owner allowed", rcWith(id, "tenant_owner"), id.String(), http.StatusOK},
	} {
		c, w := buildCtx(http.MethodPost, "/", body, tc.rc)
		setParams(c, "id", tc.path)
		h.PresignLogo(c)
		assert.Equal(t, tc.want, w.Code, tc.name+": "+w.Body.String())
		if tc.want == http.StatusForbidden {
			assertErrorCode(t, w, http.StatusForbidden, "INSUFFICIENT_ROLE")
		}
	}

	c, w := buildCtx(http.MethodPost, "/", `{"object_key":"x"}`, rcWith(id, "member"))
	setParams(c, "id", id.String())
	h.ConfirmLogo(c)
	assertErrorCode(t, w, http.StatusForbidden, "INSUFFICIENT_ROLE")
}

func TestBrandingHandler_PlanNone_Is403FeatureNotEntitled(t *testing.T) {
	h, _, repo := newBrandingHandler(domain.BrandingNone)
	id := repo.t.ID
	c, w := buildCtx(http.MethodPost, "/", `{"content_type":"image/png","byte_size":1000}`, rcWith(id, "tenant_owner"))
	setParams(c, "id", id.String())
	h.PresignLogo(c)
	assertErrorCode(t, w, http.StatusForbidden, "FEATURE_NOT_ENTITLED")
}

func TestBrandingHandler_PresignThenConfirm_ThenP1ReadsLogo(t *testing.T) {
	h, th, repo := newBrandingHandler(domain.BrandingLogo)
	id := repo.t.ID
	rc := rcWith(id, "tenant_admin")

	c, w := buildCtx(http.MethodPost, "/", `{"content_type":"image/png","byte_size":5000}`, rc)
	setParams(c, "id", id.String())
	h.PresignLogo(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var pre LogoPresignResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &pre))
	assert.True(t, domain.IsLogoKeyFor(id, pre.ObjectKey))
	assert.Equal(t, 300, pre.ExpiresIn)

	c, w = buildCtx(http.MethodPost, "/", `{"object_key":"`+pre.ObjectKey+`"}`, rc)
	setParams(c, "id", id.String())
	h.ConfirmLogo(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, pre.ObjectKey, got["logo_key"])
	assert.Equal(t, true, got["branding_enabled"])

	// P-1 (app shell) now returns display_name, slug and the real logo_key.
	c, w = buildCtx(http.MethodGet, "/", ``, rcWith(id, "member"))
	setParams(c, "id", id.String())
	th.Get(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got = map[string]any{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "Acme Ltd", got["display_name"])
	assert.Equal(t, "acme", got["slug"])
	assert.Equal(t, pre.ObjectKey, got["logo_key"])
	assert.Equal(t, true, got["branding_enabled"])
}

func TestBrandingHandler_Confirm_BadBody_And_ForeignKey(t *testing.T) {
	h, _, repo := newBrandingHandler(domain.BrandingLogo)
	id := repo.t.ID
	c, w := buildCtx(http.MethodPost, "/", `{"object_key":"`+domain.NewLogoKey(uuid.New())+`"}`, rcWith(id, "tenant_owner"))
	setParams(c, "id", id.String())
	h.ConfirmLogo(c)
	assertErrorCode(t, w, http.StatusBadRequest, "VALIDATION_ERROR")
}

// I-17 returns the real logo_key and branding_enabled; a downgrade keeps the
// key but reports branding_enabled=false.
func TestGetPlanContext_RealLogoKey_AndDowngrade(t *testing.T) {
	for _, tc := range []struct {
		level   domain.BrandingLevel
		enabled bool
	}{{domain.BrandingLogo, true}, {domain.BrandingNone, false}} {
		_, _, repo := newBrandingHandler(tc.level)
		k := domain.NewLogoKey(repo.t.ID)
		repo.t.LogoKey = &k
		tenants := service.NewTenantService(repo, happyCacheStub{}, &happyRPClient{}).WithPlanCatalog(brandPlans{tc.level})
		ih := &InternalHandler{tenants: tenants}

		c, w := buildCtx(http.MethodGet, "/", ``, systemCtx())
		setParams(c, "id", repo.t.ID.String())
		ih.GetPlanContext(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, k, body["logo_key"], "the stored key is returned even when branding is off")
		assert.Equal(t, tc.enabled, body["branding_enabled"])
	}
}
