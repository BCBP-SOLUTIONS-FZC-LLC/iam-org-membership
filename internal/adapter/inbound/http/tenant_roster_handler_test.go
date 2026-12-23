package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rosterFake struct {
	members []domain.RosterMember
	calls   int
}

func (r *rosterFake) ListRoster(context.Context, uuid.UUID) ([]domain.RosterMember, error) {
	r.calls++
	return r.members, nil
}

type rosterTenants struct {
	port.TenantRepositoryNoop
	err error
}

func (r *rosterTenants) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &domain.Tenant{}, nil
}

type rosterMapCache struct {
	data    map[string][]byte
	deleted []string
}

func (c *rosterMapCache) Get(_ context.Context, k string) ([]byte, error)  { return c.data[k], nil }
func (c *rosterMapCache) MGet(context.Context, []string) ([][]byte, error) { return nil, nil }
func (c *rosterMapCache) Set(_ context.Context, k string, v []byte, _ time.Duration) error {
	c.data[k] = v
	return nil
}
func (c *rosterMapCache) SetNX(context.Context, string, []byte, time.Duration) (bool, error) {
	return false, nil
}
func (c *rosterMapCache) Delete(_ context.Context, keys ...string) error {
	for _, k := range keys {
		delete(c.data, k)
		c.deleted = append(c.deleted, k)
	}
	return nil
}
func (c *rosterMapCache) Health(context.Context) error { return nil }
func (c *rosterMapCache) Close() error                 { return nil }

func rosterUUID(n byte) uuid.UUID { return uuid.UUID{15: n} }

func rosterRouter(r *rosterFake, tn *rosterTenants, cache port.Cache) http.Handler {
	svc := service.NewTenantRosterService(r, tn, cache)
	return NewRouter(RouterConfig{
		GinConfig:           gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		InternalHandler:     NewInternalHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
		TenantRosterHandler: NewTenantRosterHandler(svc),
	}).Handler()
}

func rosterGet(h http.Handler, tenant uuid.UUID, query, user, roles string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/internal/tenants/"+tenant.String()+"/members"+query, http.NoBody)
	req.Header.Set("x-user-id", user)
	req.Header.Set("x-tenant-roles", roles)
	req.Header.Set("x-tenant-id", tenant.String())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func rosterSystem(h http.Handler, tenant uuid.UUID, query string) *httptest.ResponseRecorder {
	return rosterGet(h, tenant, query, "iam-system", "iam-system")
}

type rosterBody struct {
	Items []struct {
		UserID uuid.UUID `json:"user_id"`
	} `json:"items"`
	NextCursor string `json:"next_cursor"`
}

func decodeRoster(t *testing.T, w *httptest.ResponseRecorder) rosterBody {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var b rosterBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &b))
	return b
}

// Well-known role UUIDs for roster tests (ADR-0009).
var (
	rosterOwnerRoleID  = uuid.MustParse("33330001-0000-0000-0000-000000000001")
	rosterAdminRoleID  = uuid.MustParse("33330001-0000-0000-0000-000000000002")
	rosterTenderRoleID = uuid.MustParse("33330001-0000-0000-0000-000000000003")
)

func rosterFixture() (*rosterFake, uuid.UUID) {
	dept := rosterUUID(0xd1)
	return &rosterFake{members: []domain.RosterMember{
		{UserID: rosterUUID(1), Roles: []uuid.UUID{rosterOwnerRoleID}, DepartmentIDs: []uuid.UUID{dept}},
		{UserID: rosterUUID(2), Roles: []uuid.UUID{rosterAdminRoleID, rosterTenderRoleID}},
		{UserID: rosterUUID(3), Roles: []uuid.UUID{}, DepartmentIDs: []uuid.UUID{dept}},
		{UserID: rosterUUID(4), Roles: []uuid.UUID{rosterTenderRoleID}},
	}}, dept
}

func TestTenantRoster_FilterByRole(t *testing.T) {
	fk, _ := rosterFixture()
	h := rosterRouter(fk, &rosterTenants{}, nil)
	tid := uuid.New()

	b := decodeRoster(t, rosterSystem(h, tid, "?role_id="+rosterTenderRoleID.String()+"&status=active"))
	require.Len(t, b.Items, 2)
	assert.Equal(t, rosterUUID(2), b.Items[0].UserID)
	assert.Equal(t, rosterUUID(4), b.Items[1].UserID)
	assert.Empty(t, b.NextCursor)

	b = decodeRoster(t, rosterSystem(h, tid, "?role_id="+rosterOwnerRoleID.String()))
	require.Len(t, b.Items, 1)
	assert.Equal(t, rosterUUID(1), b.Items[0].UserID)
}

func TestTenantRoster_FilterByDepartmentAndAll(t *testing.T) {
	fk, dept := rosterFixture()
	h := rosterRouter(fk, &rosterTenants{}, nil)
	tid := uuid.New()

	b := decodeRoster(t, rosterSystem(h, tid, "?department_id="+dept.String()))
	require.Len(t, b.Items, 2)
	assert.Equal(t, rosterUUID(1), b.Items[0].UserID)
	assert.Equal(t, rosterUUID(3), b.Items[1].UserID)

	b = decodeRoster(t, rosterSystem(h, tid, ""))
	assert.Len(t, b.Items, 4)

	b = decodeRoster(t, rosterSystem(h, tid, "?department_id="+uuid.NewString()))
	assert.Empty(t, b.Items)
}

func TestTenantRoster_Pagination(t *testing.T) {
	fk, _ := rosterFixture()
	h := rosterRouter(fk, &rosterTenants{}, nil)
	tid := uuid.New()

	p1 := decodeRoster(t, rosterSystem(h, tid, "?limit=3"))
	require.Len(t, p1.Items, 3)
	require.NotEmpty(t, p1.NextCursor)
	p2 := decodeRoster(t, rosterSystem(h, tid, "?limit=3&cursor="+p1.NextCursor))
	require.Len(t, p2.Items, 1)
	assert.Equal(t, rosterUUID(4), p2.Items[0].UserID)
	assert.Empty(t, p2.NextCursor)

	// An exactly-full last page has no next cursor.
	p := decodeRoster(t, rosterSystem(h, tid, "?limit=4"))
	assert.Len(t, p.Items, 4)
	assert.Empty(t, p.NextCursor)
}

func TestTenantRoster_BadRequests(t *testing.T) {
	fk, dept := rosterFixture()
	h := rosterRouter(fk, &rosterTenants{}, nil)
	tid := uuid.New()
	cases := map[string]string{
		"both filters":    "?role_id=" + rosterTenderRoleID.String() + "&department_id=" + dept.String(),
		"bad role id":     "?role_id=not-a-uuid",
		"bad department":  "?department_id=nope",
		"inactive status": "?status=suspended",
		"bad limit":       "?limit=0",
		"bad cursor":      "?cursor=!!!!",
		"too large limit": "?limit=101",
		"nil department":  "?department_id=" + uuid.Nil.String(),
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			w := rosterSystem(h, tid, q)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Header().Get("Content-Type"), "json")
		})
	}
	w := rosterSystem(h, tid, "?role_id=33330001-0000-0000-0000-000000000002&department_id="+dept.String())
	assert.Contains(t, w.Body.String(), "conflicting_member_filters")
}

func TestTenantRoster_UnknownTenant404NotCached(t *testing.T) {
	fk, _ := rosterFixture()
	cache := &rosterMapCache{data: map[string][]byte{}}
	h := rosterRouter(fk, &rosterTenants{err: domain.NewError(domain.ErrTenantNotFound, "tenant not found")}, cache)
	w := rosterSystem(h, uuid.New(), "")
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.Empty(t, cache.data)
	assert.Zero(t, fk.calls)
}

func TestTenantRoster_CachedAndEvicted(t *testing.T) {
	fk, _ := rosterFixture()
	cache := &rosterMapCache{data: map[string][]byte{}}
	h := rosterRouter(fk, &rosterTenants{}, cache)
	tid := uuid.New()

	decodeRoster(t, rosterSystem(h, tid, "?role_id=33330001-0000-0000-0000-000000000001"))
	decodeRoster(t, rosterSystem(h, tid, "?role_id=33330001-0000-0000-0000-000000000003"))
	assert.Equal(t, 1, fk.calls, "second call, even with another filter, is served from om:roster")
	require.Contains(t, cache.data, "om:roster:"+tid.String())

	// A write evicts the key (service.cacheKeyRoster); the next call re-reads.
	delete(cache.data, "om:roster:"+tid.String())
	decodeRoster(t, rosterSystem(h, tid, ""))
	assert.Equal(t, 2, fk.calls)
}

func TestTenantRoster_CallerGate(t *testing.T) {
	fk, _ := rosterFixture()
	h := rosterRouter(fk, &rosterTenants{}, nil)
	tid := uuid.New()
	// commercial-system is not on the allow-list for C-IAM-5.
	w := rosterGet(h, tid, "", "commercial-system", "commercial-system")
	assert.Equal(t, http.StatusForbidden, w.Code)
	// llm-system neither.
	w = rosterGet(h, tid, "", "llm-system", "llm-system")
	assert.Equal(t, http.StatusForbidden, w.Code)
	// notification-system is the one non-IAM principal that is admitted.
	w = rosterGet(h, tid, "", "notification-system", "notification-system")
	assert.Equal(t, http.StatusOK, w.Code)
	// A tenant owner cannot call an internal route.
	w = rosterGet(h, tid, "", uuid.NewString(), "tenant_owner")
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestTenantRoster_RouteBindsPathTenant(t *testing.T) {
	fk, _ := rosterFixture()
	r := NewRouter(RouterConfig{
		GinConfig:                  gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		InternalHandler:            NewInternalHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
		TenantRosterHandler:        NewTenantRosterHandler(service.NewTenantRosterService(fk, &rosterTenants{}, nil)),
		StrictTenantPathValidation: true,
	})
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, iamSystemRequest(http.MethodGet, "/api/v1/internal/tenants/"+uuid.NewString()+"/members", uuid.New()))
	assertErrorCode(t, w, http.StatusBadRequest, "TENANT_MISMATCH")
}
