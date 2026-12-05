// Router-level tests for the operator console reads O-8, O-9 and O-10. They
// drive the real NewRouter so the gate chain (gateway headers, AUTH-5/AUTH-6)
// is exercised with the header shape AuthZ Enrichment sends: O-8 carries the
// nil-UUID x-tenant-id (no path tenant), O-9/O-10 the path tenant.
package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type oqhReader struct {
	f      domain.OperatorTenantListFilter
	cursor *domain.OperatorTenantListCursor
	limit  int
	page   *domain.OperatorTenantListPage
	err    error
}

func (r *oqhReader) ListTenantsForOperator(_ context.Context, f domain.OperatorTenantListFilter, c *domain.OperatorTenantListCursor, limit int) (*domain.OperatorTenantListPage, error) {
	r.f, r.cursor, r.limit = f, c, limit
	return r.page, r.err
}

type oqhTenants struct {
	port.TenantRepositoryNoop
	tenant *domain.Tenant
	err    error
}

func (r *oqhTenants) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	return r.tenant, r.err
}

type oqhMembers struct {
	port.MembershipRepository
	page *domain.MembershipListPage
	cur  *domain.MembershipListCursor
}

func (m *oqhMembers) List(_ context.Context, _ uuid.UUID, c *domain.MembershipListCursor, _ int) (*domain.MembershipListPage, error) {
	m.cur = c
	return m.page, nil
}

type oqhRoles struct {
	port.TenantRoleRepository
	granted []domain.TenantRole
}

func (r *oqhRoles) ListByUsers(context.Context, uuid.UUID, []uuid.UUID) ([]domain.TenantRole, error) {
	return r.granted, nil
}

func oqhRouter(reader *oqhReader, tenants *oqhTenants, mem *oqhMembers, roles *oqhRoles) http.Handler {
	svc := service.NewOperatorQueryService(reader, tenants, mem, roles)
	return NewRouter(RouterConfig{
		GinConfig:            gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		OperatorQueryHandler: NewOperatorQueryHandler(svc),
	}).Handler()
}

func oqhGet(h http.Handler, path, user, roles, tenantHdr string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
	if user != "" {
		req.Header.Set("x-user-id", user)
	}
	if roles != "" {
		req.Header.Set("x-tenant-roles", roles)
	}
	if tenantHdr != "" {
		req.Header.Set("x-tenant-id", tenantHdr)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func oqhOp(h http.Handler, path string) *httptest.ResponseRecorder {
	return oqhGet(h, path, uuid.NewString(), "platform_operator", uuid.Nil.String())
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) any {
	t.Helper()
	var b map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &b))
	return b["errorCode"]
}

func TestOperatorQuery_Gate_AllThreeRoutes(t *testing.T) {
	tid := uuid.NewString()
	h := oqhRouter(&oqhReader{page: &domain.OperatorTenantListPage{}}, &oqhTenants{tenant: &domain.Tenant{}},
		&oqhMembers{page: &domain.MembershipListPage{}}, &oqhRoles{})
	for _, p := range []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tid + "/feature-flags", "/api/v1/operator/tenants/" + tid + "/members"} {
		// A tenant owner is refused (RequireOperatorRole).
		w := oqhGet(h, p, uuid.NewString(), "tenant_owner", tid)
		assert.Equal(t, http.StatusForbidden, w.Code, p)
		// The reserved system principal is refused on operator routes (AUTH-5).
		w = oqhGet(h, p, "iam-system", "iam-system", uuid.Nil.String())
		assert.Equal(t, http.StatusForbidden, w.Code, p)
		// No gateway identity at all is 401.
		w = oqhGet(h, p, "", "", "")
		assert.Equal(t, http.StatusUnauthorized, w.Code, p)
	}
}

func TestOperatorQuery_Handlers_RequireOperatorDefenseInDepth(t *testing.T) {
	h := &OperatorQueryHandler{}
	nonOp := &requestctx.RequestContext{UserID: uuid.New(), Roles: []string{"tenant_owner"}}
	for name, fn := range map[string]func(*gin.Context){"O-8": h.ListTenants, "O-9": h.GetFeatureFlags, "O-10": h.ListMembers} {
		c, w := buildCtx(http.MethodGet, "/", "", nonOp)
		fn(c)
		assert.Equal(t, http.StatusForbidden, w.Code, name)
		c, w = buildCtx(http.MethodGet, "/", "", nil)
		fn(c)
		assert.Equal(t, http.StatusUnauthorized, w.Code, name+" without identity")
	}
}

func TestOperatorQuery_O8_ListShapeFiltersAndCursor(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	owned := domain.Tenant{ID: uuid.New(), Slug: "acme", Name: "Acme", Plan: domain.PlanPro, Status: domain.StatusActive, CreatedAt: now}
	orphan := domain.Tenant{ID: uuid.New(), Slug: "orphan", Name: "Orphan", Plan: domain.PlanStarter, Status: domain.StatusTrial, CreatedAt: now, OwnerlessSince: &now}
	next := &domain.OperatorTenantListCursor{CreatedAt: now, ID: orphan.ID}
	reader := &oqhReader{page: &domain.OperatorTenantListPage{Items: []domain.Tenant{owned, orphan}, NextCursor: next}}
	h := oqhRouter(reader, nil, nil, nil)

	w := oqhOp(h, "/api/v1/operator/tenants?status=trial&plan=starter&ownerless=true&q=orph&limit=2")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, domain.OperatorTenantListFilter{Status: domain.StatusTrial, Plan: domain.PlanStarter, OwnerlessOnly: true, Query: "orph"}, reader.f)
	assert.Equal(t, 2, reader.limit)

	var body struct {
		Items []map[string]any `json:"items"`
		Next  string           `json:"next_cursor"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Items, 2)
	assert.Equal(t, "acme", body.Items[0]["slug"])
	assert.Nil(t, body.Items[0]["ownerless_since"], "ownerless_since is always present, null when set nowhere")
	assert.Contains(t, body.Items[0], "ownerless_since")
	assert.NotNil(t, body.Items[1]["ownerless_since"])
	for _, k := range []string{"id", "slug", "name", "plan", "status", "created_at"} {
		assert.Contains(t, body.Items[0], k)
	}
	require.NotEmpty(t, body.Next)

	// The returned cursor round-trips to the reader.
	w = oqhOp(h, "/api/v1/operator/tenants?cursor="+body.Next)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, reader.cursor)
	assert.Equal(t, orphan.ID, reader.cursor.ID)
	assert.Equal(t, 50, reader.limit, "default page size")
}

func TestOperatorQuery_O8_QueryValidation(t *testing.T) {
	reader := &oqhReader{page: &domain.OperatorTenantListPage{}}
	h := oqhRouter(reader, nil, nil, nil)
	bad := base64.URLEncoding.EncodeToString([]byte("not json"))
	for q, code := range map[string]string{
		"limit=0": "invalid_limit", "limit=101": "invalid_limit", "limit=x": "invalid_limit",
		"cursor=!!": "invalid_cursor", "cursor=" + bad: "invalid_cursor",
		"status=gone": "invalid_status_filter", "plan=Bad%20Plan": "invalid_plan_filter", "ownerless=maybe": "invalid_ownerless_filter",
	} {
		w := oqhOp(h, "/api/v1/operator/tenants?"+q)
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
		assert.Equal(t, "VALIDATION_ERROR", errCode(t, w), q)
		var b map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &b))
		assert.Equal(t, code, b["code"], q)
	}
	// "false" is accepted and means no filter.
	w := oqhOp(h, "/api/v1/operator/tenants?ownerless=false")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.False(t, reader.f.OwnerlessOnly)
}

func TestOperatorQuery_O8_ReaderError(t *testing.T) {
	h := oqhRouter(&oqhReader{err: errors.New("boom")}, nil, nil, nil)
	w := oqhOp(h, "/api/v1/operator/tenants")
	assert.GreaterOrEqual(t, w.Code, 500)
}

func TestOperatorQuery_O9_FlagsAndVersion(t *testing.T) {
	tid := uuid.New()
	upd := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	tenants := &oqhTenants{tenant: &domain.Tenant{ID: tid, RecordVersion: 4, UpdatedAt: upd,
		FeatureFlags: map[string]any{"sso_enabled": true, "custom_branding": "logo"}}}
	h := oqhRouter(nil, tenants, nil, nil)

	w := oqhOp(h, "/api/v1/operator/tenants/"+tid.String()+"/feature-flags")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, tid.String(), body["tenant_id"])
	assert.EqualValues(t, 4, body["record_version"])
	assert.Equal(t, map[string]any{"sso_enabled": true, "custom_branding": "logo"}, body["feature_flags"])
	assert.Contains(t, body, "updated_at")

	// No overrides: an empty object, never null (O-4 replaces the whole delta).
	tenants.tenant = &domain.Tenant{ID: tid, RecordVersion: 1}
	w = oqhOp(h, "/api/v1/operator/tenants/"+tid.String()+"/feature-flags")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"feature_flags":{}`)
}

func TestOperatorQuery_O9_Errors(t *testing.T) {
	tid := uuid.NewString()
	h := oqhRouter(nil, &oqhTenants{err: domain.NewError(domain.ErrTenantNotFound, "tenant not found")}, nil, nil)
	w := oqhOp(h, "/api/v1/operator/tenants/"+tid+"/feature-flags")
	assert.Equal(t, http.StatusNotFound, w.Code)
	w = oqhOp(h, "/api/v1/operator/tenants/not-a-uuid/feature-flags")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestOperatorQuery_O10_ActiveMembersWithRoles(t *testing.T) {
	tid := uuid.New()
	a, b := uuid.New(), uuid.New()
	now := time.Now()
	mem := &oqhMembers{page: &domain.MembershipListPage{Items: []domain.MembershipListItem{
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: a, Status: domain.MembershipActive, CreatedAt: now}},
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: uuid.New(), Status: domain.MembershipSuspended, CreatedAt: now}},
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: b, Status: domain.MembershipActive, CreatedAt: now}},
	}}}
	roles := &oqhRoles{granted: []domain.TenantRole{{UserID: b, RoleCode: domain.RoleTenantOwner}}}
	h := oqhRouter(nil, &oqhTenants{tenant: &domain.Tenant{ID: tid}}, mem, roles)

	w := oqhOp(h, "/api/v1/operator/tenants/"+tid.String()+"/members?limit=10")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Items []struct {
			UserID string   `json:"user_id"`
			Roles  []string `json:"roles"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Items, 2, "suspended member is not listed")
	assert.Equal(t, a.String(), body.Items[0].UserID)
	assert.Equal(t, []string{"member"}, body.Items[0].Roles)
	assert.Equal(t, []string{"member", "tenant_owner"}, body.Items[1].Roles)
	assert.NotContains(t, w.Body.String(), "email")
	assert.NotContains(t, w.Body.String(), "display_name")

	// Cursor in, no cursor out when the end is reached.
	cur := encodeCursor(domain.MembershipListCursor{CreatedAt: now, ID: uuid.New()})
	w = oqhOp(h, "/api/v1/operator/tenants/"+tid.String()+"/members?cursor="+cur)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, mem.cur)
	assert.NotContains(t, w.Body.String(), "next_cursor")
}

func TestOperatorQuery_O10_PaginationWire(t *testing.T) {
	tid := uuid.New()
	now := time.Now()
	rows := []domain.MembershipListItem{
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: uuid.New(), Status: domain.MembershipActive, CreatedAt: now}},
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: uuid.New(), Status: domain.MembershipActive, CreatedAt: now}},
	}
	mem := &oqhMembers{page: &domain.MembershipListPage{Items: rows}}
	h := oqhRouter(nil, &oqhTenants{tenant: &domain.Tenant{ID: tid}}, mem, &oqhRoles{})
	// More actives than the page size: a next_cursor is returned.
	w := oqhOp(h, "/api/v1/operator/tenants/"+tid.String()+"/members?limit=1")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "next_cursor")
}

func TestOperatorQuery_O10_Errors(t *testing.T) {
	tid := uuid.NewString()
	h := oqhRouter(nil, &oqhTenants{err: domain.NewError(domain.ErrTenantNotFound, "tenant not found")}, &oqhMembers{}, &oqhRoles{})
	assert.Equal(t, http.StatusNotFound, oqhOp(h, "/api/v1/operator/tenants/"+tid+"/members").Code)
	assert.Equal(t, http.StatusBadRequest, oqhOp(h, "/api/v1/operator/tenants/"+tid+"/members?limit=0").Code)
	assert.Equal(t, http.StatusBadRequest, oqhOp(h, "/api/v1/operator/tenants/"+tid+"/members?cursor=%21%21").Code)
	assert.Equal(t, http.StatusBadRequest, oqhOp(h, "/api/v1/operator/tenants/zzz/members").Code)
}

// ── Authz matrix: platform_operator only ──────────────────────────────

func TestOperatorQuery_AuthzMatrix(t *testing.T) {
	tid := uuid.NewString()
	h := oqhRouter(&oqhReader{page: &domain.OperatorTenantListPage{}}, &oqhTenants{tenant: &domain.Tenant{}},
		&oqhMembers{page: &domain.MembershipListPage{}}, &oqhRoles{})
	paths := []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tid + "/feature-flags", "/api/v1/operator/tenants/" + tid + "/members"}
	user := uuid.NewString()
	cases := []struct {
		name, user, roles, tenant string
		want                      int
	}{
		{"iam-system", "iam-system", "iam-system", uuid.Nil.String(), 403},
		{"commercial-system", "commercial-system", "commercial-system", uuid.Nil.String(), 403},
		{"llm-system", "llm-system", "llm-system", uuid.Nil.String(), 403},
		{"notification-system", "notification-system", "notification-system", uuid.Nil.String(), 403},
		{"tenant_admin", user, "tenant_admin", tid, 403},
		{"tender_admin", user, "tender_admin", tid, 403},
		{"member", user, "member", tid, 403},
		{"no role header", user, "", tid, 403},
		{"operator-like prefix", user, "platform_operator_x", tid, 403},
		{"missing tenant id", user, "platform_operator", "", 401},
		{"invalid tenant id", user, "platform_operator", "not-a-uuid", 401},
		{"missing user id", "", "platform_operator", uuid.Nil.String(), 401},
		{"invalid user id", "nope", "platform_operator", uuid.Nil.String(), 401},
		{"operator, nil tenant", user, "platform_operator", uuid.Nil.String(), 200},
		{"operator, path tenant", user, "platform_operator", tid, 200},
	}
	for _, p := range paths {
		for _, tc := range cases {
			w := oqhGet(h, p, tc.user, tc.roles, tc.tenant)
			assert.Equal(t, tc.want, w.Code, "%s %s: %s", tc.name, p, w.Body.String())
		}
	}
}

func TestOperatorQuery_WritesAreNotRouted(t *testing.T) {
	h := oqhRouter(nil, nil, nil, nil)
	tid := uuid.NewString()
	for _, p := range []string{"/api/v1/operator/tenants", "/api/v1/operator/tenants/" + tid + "/members"} {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			req := httptest.NewRequestWithContext(context.Background(), m, p, http.NoBody)
			req.Header.Set("x-user-id", uuid.NewString())
			req.Header.Set("x-tenant-roles", "platform_operator")
			req.Header.Set("x-tenant-id", uuid.Nil.String())
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, w.Code, m+" "+p)
		}
	}
}

// ── Route table ───────────────────────────────────────────────────────

func TestOperatorRoutes_Table(t *testing.T) {
	svc := service.NewOperatorQueryService(&oqhReader{}, &oqhTenants{}, &oqhMembers{}, &oqhRoles{})
	r := NewRouter(RouterConfig{
		GinConfig:            gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		OperatorHandler:      NewOperatorHandler(nil),
		OperatorQueryHandler: NewOperatorQueryHandler(svc),
	})
	var got []string
	for _, rt := range r.engine.Routes() {
		if len(rt.Path) >= len("/api/v1/operator/") && rt.Path[:len("/api/v1/operator/")] == "/api/v1/operator/" {
			got = append(got, rt.Method+" "+rt.Path)
		}
	}
	assert.ElementsMatch(t, []string{
		"PATCH /api/v1/operator/tenants/:id/feature-flags", // O-4
		"POST /api/v1/operator/tenants/:id/reassign-owner", // O-7
		"GET /api/v1/operator/tenants",                     // O-8
		"GET /api/v1/operator/tenants/:id/feature-flags",   // O-9
		"GET /api/v1/operator/tenants/:id/members",         // O-10
	}, got, "the operator surface is exactly O-4, O-7, O-8, O-9, O-10")
}

func TestOperatorRoutes_NotRegisteredWithoutHandler(t *testing.T) {
	r := NewRouter(RouterConfig{GinConfig: gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"}})
	for _, rt := range r.engine.Routes() {
		assert.NotEqual(t, "GET /api/v1/operator/tenants", rt.Method+" "+rt.Path)
	}
}

// ── Read-only guarantee ───────────────────────────────────────────────

type oqhForbidPublisher struct{ t *testing.T }

func (p oqhForbidPublisher) Enqueue(context.Context, *domain.DomainEvent) error {
	p.t.Error("a read-only operator route enqueued an event")
	return nil
}

type oqhForbidAudit struct {
	port.AuditRecorder
	t *testing.T
}

func (a oqhForbidAudit) Record(context.Context, port.AuditEntry) error {
	a.t.Error("a read-only operator route recorded an audit entry")
	return nil
}
func (a oqhForbidAudit) RecordBatch(context.Context, []port.AuditEntry) error {
	a.t.Error("a read-only operator route recorded audit entries")
	return nil
}

func TestOperatorQuery_ReadOnly_NoEventsNoAudit(t *testing.T) {
	tid := uuid.New()
	now := time.Now()
	mem := &oqhMembers{page: &domain.MembershipListPage{Items: []domain.MembershipListItem{
		{Membership: domain.TenantMembership{ID: uuid.New(), UserID: uuid.New(), Status: domain.MembershipActive, CreatedAt: now}}}}}
	svc := service.NewOperatorQueryService(&oqhReader{page: &domain.OperatorTenantListPage{}},
		&oqhTenants{tenant: &domain.Tenant{ID: tid, RecordVersion: 2}}, mem, &oqhRoles{})
	// The service has no cache, publisher or recorder dependency at all; the
	// forbid-doubles in the context prove no code path reaches for them.
	ctx := port.WithEventPublisher(context.Background(), oqhForbidPublisher{t})
	ctx = port.WithAuditRecorder(ctx, oqhForbidAudit{t: t})
	_, err := svc.ListTenants(ctx, domain.OperatorTenantListFilter{}, nil, 10)
	require.NoError(t, err)
	_, err = svc.GetFeatureFlags(ctx, tid)
	require.NoError(t, err)
	_, err = svc.ListActiveMembers(ctx, tid, nil, 10)
	require.NoError(t, err)
}

// Contract: every operator route the router registers is documented in the
// generated swagger with the same method (swag-check keeps the file fresh).
func TestOperatorRoutes_MatchSwagger(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/swagger/swagger.json")
	require.NoError(t, err)
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))

	svc := service.NewOperatorQueryService(&oqhReader{}, &oqhTenants{}, &oqhMembers{}, &oqhRoles{})
	r := NewRouter(RouterConfig{
		GinConfig:            gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		OperatorHandler:      NewOperatorHandler(nil),
		OperatorQueryHandler: NewOperatorQueryHandler(svc),
	})
	const prefix = "/api/v1"
	n := 0
	for _, rt := range r.engine.Routes() {
		if !strings.HasPrefix(rt.Path, prefix+"/operator/") {
			continue
		}
		n++
		sp := strings.NewReplacer(":id", "{id}").Replace(strings.TrimPrefix(rt.Path, prefix))
		ops, ok := doc.Paths[sp]
		require.True(t, ok, "swagger lacks %s", sp)
		assert.Contains(t, ops, strings.ToLower(rt.Method), "swagger lacks %s %s", rt.Method, sp)
	}
	assert.Equal(t, 5, n)
}
