package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCovBranding_PathAndIdentityAndBodyGuards(t *testing.T) {
	h, _, repo := newBrandingHandler(domain.BrandingLogo)
	id := repo.t.ID
	for name, call := range map[string]func(*gin.Context){"presign": h.PresignLogo, "confirm": h.ConfirmLogo} {
		t.Run(name, func(t *testing.T) {
			c, w := buildCtx(http.MethodPost, "/", `{}`, rcWith(id, "tenant_owner"))
			setParams(c, "id", "nope")
			call(c)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

			c, w = buildCtx(http.MethodPost, "/", `{}`, nil)
			setParams(c, "id", id.String())
			call(c)
			assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())

			c, w = buildCtx(http.MethodPost, "/", `{"broken":`, rcWith(id, "tenant_owner"))
			setParams(c, "id", id.String())
			call(c)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
	assert.Nil(t, repo.t.LogoKey, "rejected requests must not set a logo")
}

func TestCovInternal_BadTenantIDIsRejected(t *testing.T) {
	h := NewInternalHandler(nil, nil, nil, nil, nil, nil, nil, nil,
		service.NewDepartmentService(nil, nil, nil), service.NewTenantOwnerContactService(nil, nil))
	roster := NewTenantRosterHandler(nil)
	for name, call := range map[string]func(*gin.Context){
		"plan-context":         h.GetPlanContext,
		"plan-change-check":    h.PlanChangeCheck,
		"departments":          h.ListDepartments,
		"owner-contact":        h.GetOwnerContact,
		"automation-principal": h.SetAutomationPrincipal,
		"roster":               roster.ListMembers,
	} {
		t.Run(name, func(t *testing.T) {
			c, w := buildCtx(http.MethodGet, "/", ``, systemCtx())
			setParams(c, "id", "not-a-uuid")
			call(c)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
}

func TestCovInternal_UnconfiguredServicesAre501(t *testing.T) {
	h := &InternalHandler{}
	for name, call := range map[string]func(*gin.Context){"departments": h.ListDepartments, "owner": h.GetOwnerContact} {
		c, w := buildCtx(http.MethodGet, "/", ``, systemCtx())
		setParams(c, "id", uuid.NewString())
		call(c)
		assert.Equal(t, http.StatusNotImplemented, w.Code, name+": "+w.Body.String())
	}
}

func TestCovInternal_TrialEligibilityBadJSON(t *testing.T) {
	ledger := &stubLedger{}
	w := callTrialEligibility(newTrialEligibilityHandler(ledger), `{"email_hash":`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Empty(t, ledger.checked)
}

type covDeptRepo struct {
	port.TenantDepartmentRepository
	rows []domain.TenantDepartment
	err  error
}

func (r covDeptRepo) ListActive(context.Context, uuid.UUID) ([]domain.TenantDepartment, error) {
	return r.rows, r.err
}

type covDeptCatalog struct {
	port.DepartmentCatalogReader
	d domain.Department
}

func (c covDeptCatalog) DepartmentByID(context.Context, uuid.UUID) (*domain.Department, error) {
	d := c.d
	return &d, nil
}

func TestCovInternal_ListDepartments(t *testing.T) {
	deptID := uuid.New()
	cat := covDeptCatalog{d: domain.Department{ID: deptID, Code: "fin", Name: "Finance", IsSystem: true, IsActive: true}}
	run := func(repo covDeptRepo) *httptest.ResponseRecorder {
		h := &InternalHandler{departments: service.NewDepartmentService(cat, repo, happyCacheStub{})}
		c, w := buildCtx(http.MethodGet, "/", ``, systemCtx())
		setParams(c, "id", uuid.NewString())
		h.ListDepartments(c)
		return w
	}

	w := run(covDeptRepo{rows: []domain.TenantDepartment{{DepartmentID: deptID, IsActive: true, RecordVersion: 4}}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got DepartmentListResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, []DepartmentResponse{{DepartmentID: deptID, Code: "fin", Name: "Finance", IsSystem: true, IsActive: true, RecordVersion: 4}}, got.Items)

	w = run(covDeptRepo{err: domain.NewError(domain.ErrDBUnavailable, "down")})
	assertErrorCode(t, w, http.StatusServiceUnavailable, "DB_UNAVAILABLE")
}

type covOwnerRoles struct {
	port.TenantRoleRepository
	rows []domain.TenantRole
}

func (r covOwnerRoles) ListByRoleID(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return r.rows, nil
}

type covRoleCatalog struct{ port.RoleCatalogReader }

func (covRoleCatalog) FindRoleByName(context.Context, uuid.UUID, string) (*domain.CatalogRole, error) {
	return &domain.CatalogRole{ID: uuid.New()}, nil
}

func TestCovInternal_OwnerContact(t *testing.T) {
	owner := uuid.New()
	found := &happyTenantRepo{findByIDFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) { return &domain.Tenant{}, nil }}
	missing := &happyTenantRepo{findByIDFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) {
		return nil, domain.NewError(domain.ErrTenantNotFound, "gone")
	}}
	run := func(tenants port.TenantRepository) *httptest.ResponseRecorder {
		svc := service.NewTenantOwnerContactService(covOwnerRoles{rows: []domain.TenantRole{{UserID: owner}}}, tenants).WithCatalog(covRoleCatalog{})
		h := &InternalHandler{ownerContact: svc}
		c, w := buildCtx(http.MethodGet, "/", ``, systemCtx())
		setParams(c, "id", uuid.NewString())
		h.GetOwnerContact(c)
		return w
	}

	w := run(found)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"owner_user_ids":["`+owner.String()+`"]}`, w.Body.String())

	assertErrorCode(t, run(missing), http.StatusNotFound, "TENANT_NOT_FOUND")
}

type covPrincipalRepo struct {
	port.TenantRepositoryNoop
	got []uuid.UUID
	err error
}

func (r *covPrincipalRepo) SetAutomationPrincipalID(_ context.Context, _, sub uuid.UUID) error {
	r.got = append(r.got, sub)
	return r.err
}

func TestCovInternal_SetAutomationPrincipal(t *testing.T) {
	sub := uuid.New()
	run := func(repo *covPrincipalRepo, body string) (*gin.Context, *httptest.ResponseRecorder) {
		h := &InternalHandler{tenants: service.NewTenantService(repo, happyCacheStub{}, &happyRPClient{})}
		c, w := buildCtx(http.MethodPut, "/", body, systemCtx())
		setParams(c, "id", uuid.NewString())
		h.SetAutomationPrincipal(c)
		return c, w
	}

	repo := &covPrincipalRepo{}
	_, w := run(repo, `{"keycloak_sub":`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Empty(t, repo.got)

	c, _ := run(repo, `{"keycloak_sub":"`+sub.String()+`"}`)
	assert.Equal(t, http.StatusNoContent, c.Writer.Status())
	assert.Equal(t, []uuid.UUID{sub}, repo.got)

	_, w = run(&covPrincipalRepo{err: domain.NewError(domain.ErrTenantNotFound, "gone")}, `{"keycloak_sub":"`+sub.String()+`"}`)
	assertErrorCode(t, w, http.StatusNotFound, "TENANT_NOT_FOUND")
}

type covSSOPlans struct{ port.PlanCatalogReader }

func (covSSOPlans) PlanByCode(context.Context, domain.TenantPlan) (*domain.Plan, error) {
	return &domain.Plan{Code: domain.PlanEnterprise, SSOEnabled: true}, nil
}

func TestCovInternal_PlanChangeCheckAllowed(t *testing.T) {
	repo := &happyTenantRepo{findByIDFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) { return &domain.Tenant{}, nil }}
	h := &InternalHandler{tenants: service.NewTenantService(repo, happyCacheStub{}, &happyRPClient{}).WithPlanCatalog(covSSOPlans{})}
	c, w := buildCtx(http.MethodGet, "/?target_plan=enterprise", ``, systemCtx())
	setParams(c, "id", uuid.NewString())
	h.PlanChangeCheck(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"allowed":true,"blockers":[]}`, w.Body.String())
}

type covAcceptInvites struct {
	port.InvitationRepository
	pending  domain.PendingInvitation
	listed   string
	accepted domain.InvitationStatus
}

func (r *covAcceptInvites) FindPendingByKeycloakUser(context.Context, uuid.UUID, uuid.UUID) (*domain.PendingInvitation, error) {
	p := r.pending
	return &p, nil
}
func (r *covAcceptInvites) LockByID(context.Context, uuid.UUID) (*domain.PendingInvitation, error) {
	p := r.pending
	return &p, nil
}
func (r *covAcceptInvites) SetStatus(_ context.Context, _, _ uuid.UUID, s domain.InvitationStatus, _ int64) (*domain.PendingInvitation, error) {
	r.accepted = s
	return &r.pending, nil
}
func (r *covAcceptInvites) List(context.Context, uuid.UUID) ([]domain.PendingInvitation, error) {
	r.listed = "pending"
	return nil, nil
}
func (r *covAcceptInvites) ListAll(context.Context, uuid.UUID) ([]domain.PendingInvitation, error) {
	r.listed = "all"
	return []domain.PendingInvitation{r.pending}, nil
}

func (r *covAcceptInvites) ErasePII(context.Context, uuid.UUID, uuid.UUID) error { return nil }

type covInsertMembers struct{ *happyMembershipRepo }

func (covInsertMembers) Insert(_ context.Context, tm *domain.TenantMembership) (*domain.TenantMembership, error) {
	out := *tm
	out.ID, out.RecordVersion = uuid.New(), 1
	return &out, nil
}

func TestCovInternal_AddMemberReportsInviter(t *testing.T) {
	inviter := uuid.New()
	invites := &covAcceptInvites{pending: domain.PendingInvitation{
		ID: uuid.New(), InvitedBy: inviter, Status: domain.InvitePending, ExpiresAt: time.Now().Add(time.Hour),
	}}
	svc := service.NewInvitationService(invites, covInsertMembers{&happyMembershipRepo{}}, nil, nil,
		&happyTenantRepo{}, &happyRPClient{}, happyCacheStub{}, happyTxRunner{}, nil, 7)
	h := &InternalHandler{invitation: svc}
	c, w := buildCtx(http.MethodPost, "/", `{"user_id":"`+uuid.NewString()+`"}`, systemCtx())
	setParams(c, "id", uuid.NewString())
	h.AddMember(c)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, inviter.String(), got["invited_by"])
	assert.Equal(t, domain.InviteAccepted, invites.accepted)
}

func TestCovInvitationList_IncludeTerminalSelectsListAll(t *testing.T) {
	tenant := uuid.New()
	for query, want := range map[string]string{"/?include_terminal=true": "all", "/": "pending"} {
		repo := &covAcceptInvites{}
		h := NewInvitationHandler(service.NewInvitationService(repo, nil, nil, nil, nil, nil, happyCacheStub{}, happyTxRunner{}, nil, 7))
		c, w := buildCtx(http.MethodGet, query, ``, tenantAdminCtx(tenant))
		setParams(c, "id", tenant.String())
		h.List(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, want, repo.listed, query)
	}
}

type covCursorMembers struct {
	*happyMembershipRepo
	cursor *domain.MembershipListCursor
}

func (r *covCursorMembers) List(_ context.Context, _ uuid.UUID, cur *domain.MembershipListCursor, _ int) (*domain.MembershipListPage, error) {
	r.cursor = cur
	return &domain.MembershipListPage{}, nil
}

func TestCovMembershipList_PassesDecodedCursor(t *testing.T) {
	tenant := uuid.New()
	want := domain.MembershipListCursor{CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), ID: uuid.New()}
	repo := &covCursorMembers{}
	h := NewMembershipHandler(service.NewMembershipService(repo, nil, nil, nil, nil, happyCacheStub{}, nil, nil, happyTxRunner{}, nil))
	c, w := buildCtx(http.MethodGet, "/?cursor="+encodeCursor(want), ``, tenantAdminCtx(tenant))
	setParams(c, "id", tenant.String())
	h.List(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, repo.cursor)
	assert.Equal(t, want, *repo.cursor)
}

func TestCovTenantPatch_ResidencyModeMapped(t *testing.T) {
	mode := "strict"
	p := (&TenantPatchRequest{ResidencyMode: &mode, RecordVersion: 2}).ToDomain()
	require.NotNil(t, p.ResidencyMode)
	assert.Equal(t, domain.ResidencyMode("strict"), *p.ResidencyMode)
	assert.Nil(t, (&TenantPatchRequest{}).ToDomain().ResidencyMode)
}

func TestCovLeaveToRequestContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.False(t, leaveToRequestContext(c, context.Canceled), "no request")

	c, _ = buildCtx(http.MethodGet, "/", ``, nil)
	ctx, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	assert.False(t, leaveToRequestContext(c, errors.New("unrelated")), "unrelated errors still go to HandleError")
	assert.False(t, c.IsAborted())
}

func TestCovHealthzAndReadyz_NilAndFailingProbes(t *testing.T) {
	ok := pingFail(nil)
	serve := func(h *healthHandlers, path string) *httptest.ResponseRecorder {
		eng := setupHealthEngine(h)
		w := httptest.NewRecorder()
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		eng.ServeHTTP(w, req)
		return w
	}
	w := serve(&healthHandlers{liveness: []Pinger{nil, ok}}, "/healthz")
	assert.Equal(t, http.StatusOK, w.Code)

	w = serve(&healthHandlers{liveness: []Pinger{nil, pingFail(errors.New("audit runner stalled"))}}, "/healthz")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "audit runner stalled")

	w = serve(&healthHandlers{postgres: ok, cache: ok, outbox: ok, consumers: []Pinger{nil, ok}}, "/readyz")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "consumer_0")
	assert.Contains(t, w.Body.String(), `"consumer_1":"ok"`)
}
