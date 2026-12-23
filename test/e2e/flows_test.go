//go:build e2e

// Phase 13 · realistic end-to-end flows via the running server.
//
//   - P13-FLOW-001: GET /api/v1/tenants/:id — happy path returns 200 with
//     the seeded tenant projection (JSON keys per swagger spec).
//   - P13-FLOW-002: invite → list-invitations two-hop flow (P-6, P-30).
//   - P13-FLOW-003: removed (ADR-0008 v2) — create → list → cancel delegation
//     (P-19, P-18, P-20) moved to the standalone Delegation Service; see the
//     stub below and retired_routes_test.go.
//   - P13-FLOW-004: seat-usage endpoint returns valid shape (P-27).
//   - P13-FLOW-005: internal GetMemberships hot path returns full projection.
//   - P13-FLOW-006: internal ProvisionTenant (I-1) creates tenant + 5 depts
//   - 3 role labels + owner + role grants — full trial-signup flow.
//   - P13-FLOW-007: PUT roles reconcile (P-28) applies exactly the target
//     set (add + remove semantics).
//   - P13-FLOW-008: P-35 session context returns the same roles / plan /
//     feature_flags / departments as I-8 for the same caller, identified
//     only by the gateway headers.
//
// These are the "does the whole thing actually work when you call it over
// HTTP" tests. Handler-layer validation tests live in Phase 3/9.
package e2e_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── P13-FLOW-001 ────────────────────────────────────────────────────────────

func TestGetTenantHappyPath(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-001")
	userID := e.seedOwner(t, tenantID)

	code, _, body := e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/tenants/" + tenantID.String(),
		headers: ownerHeaders(userID, tenantID),
	})
	require.Equal(t, http.StatusOK, code,
		"P13-FLOW-001: GET tenant must return 200 (got %d body=%s)", code, string(body))

	var resp map[string]any
	unmarshalBody(t, body, &resp)
	assert.Equal(t, tenantID.String(), resp["id"], "P13-FLOW-001: response id must match seeded tenant")
	assert.Equal(t, "flow-001", resp["slug"], "P13-FLOW-001: slug round-trips")
	assert.Equal(t, "starter", resp["plan"], "P13-FLOW-001: plan round-trips")
	assert.Equal(t, "trial", resp["status"], "P13-FLOW-001: status round-trips")
}

// ── P13-FLOW-002 ────────────────────────────────────────────────────────────

func TestInviteThenList(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-002")
	userID := e.seedOwner(t, tenantID)

	// Step 1 — P-6 invite.
	code, _, body := e.do(t, reqOpts{
		method:  http.MethodPost,
		path:    "/api/v1/tenants/" + tenantID.String() + "/members",
		headers: ownerHeaders(userID, tenantID),
		body: map[string]any{
			"email":     "flow-002@example.com",
			"full_name": "Flow Two Test",
		},
	})
	// P-6 returns 202 Accepted — the invite is queued (KC user creation is
	// async; the seat is held in `pending` state synchronously).
	require.Equal(t, http.StatusAccepted, code,
		"P13-FLOW-002: invite must return 202 (got %d body=%s)", code, string(body))
	var invite map[string]any
	unmarshalBody(t, body, &invite)
	inviteID, _ := invite["invitation_id"].(string)
	require.NotEmpty(t, inviteID, "invitation_id must be present in response")

	// Step 2 — P-30 list invitations.
	code, _, body = e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/tenants/" + tenantID.String() + "/invitations",
		headers: ownerHeaders(userID, tenantID),
	})
	require.Equal(t, http.StatusOK, code,
		"P13-FLOW-002: list invitations must return 200 (got %d)", code)
	var listResp map[string]any
	unmarshalBody(t, body, &listResp)
	items, _ := listResp["items"].([]any)
	require.Len(t, items, 1, "list must contain the one invitation just created")
	found, _ := items[0].(map[string]any)
	assert.Equal(t, inviteID, found["invitation_id"], "invitation_id round-trips through list")
	assert.Equal(t, "pending", found["status"], "newly invited status must be pending")
}

// ── P13-FLOW-003 ────────────────────────────────────────────────────────────
//
// TestDelegationCreateListCancel removed (ADR-0008 v2): P-18/P-19/P-20
// (list/create/cancel delegation) moved to the standalone Delegation
// Service's DLG-1..3; the routes this test called are retired here and
// return 404 (see retired_routes_test.go). ID never reused.

// ── P13-FLOW-004 ────────────────────────────────────────────────────────────

func TestSeatUsageShape(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-004")
	userID := e.seedOwner(t, tenantID)

	code, _, body := e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/tenants/" + tenantID.String() + "/seat-usage",
		headers: ownerHeaders(userID, tenantID),
	})
	require.Equal(t, http.StatusOK, code,
		"P13-FLOW-004: seat-usage must return 200 (got %d body=%s)", code, string(body))

	var resp map[string]any
	unmarshalBody(t, body, &resp)
	// Owner counts as 1 active user.
	assert.EqualValues(t, 50, resp["licensed_seats"], "P13-FLOW-004: licensed_seats round-trips")
	assert.NotNil(t, resp["active_users"], "P13-FLOW-004: active_users key present")
	assert.NotNil(t, resp["pending_invitations"], "P13-FLOW-004: pending_invitations key present")
}

// ── P13-FLOW-005 ────────────────────────────────────────────────────────────

// TestInternalGetMemberships — I-8 hot path returns full
// projection for a user, callable only with iam-system role.
func TestInternalGetMemberships(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-005")
	userID := e.seedOwner(t, tenantID)

	code, _, body := e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/internal/users/" + userID.String() + "/memberships?tenant_id=" + tenantID.String(),
		headers: systemHeaders(tenantID),
	})
	require.Equal(t, http.StatusOK, code,
		"P13-FLOW-005: I-8 hot path must return 200 (got %d body=%s)", code, string(body))

	var resp map[string]any
	unmarshalBody(t, body, &resp)
	assert.Equal(t, userID.String(), resp["user_id"], "user_id round-trips")
	assert.Equal(t, tenantID.String(), resp["tenant_id"], "tenant_id round-trips")
	assert.Equal(t, "active", resp["status"], "membership status projected")
	assert.Equal(t, "starter", resp["plan"], "plan projected from tenant")
}

// ── P13-FLOW-006 ────────────────────────────────────────────────────────────

// TestInternalProvisionTenant — full trial signup via I-1.
func TestInternalProvisionTenant(t *testing.T) {
	e := newE2EEnv(t)

	// The e2e harness's fakeCatalogDepartments/fakeCatalogPlans already seed
	// 3 plans + 5 system departments (§8.1) in place of the dropped
	// plans/departments tables (now owned by the Catalog Service). Nothing
	// to bootstrap here.

	tenantID := uuid.New()
	ownerID := uuid.New()

	code, _, body := e.do(t, reqOpts{
		method:  http.MethodPost,
		path:    "/api/v1/internal/tenants",
		headers: systemHeaders(tenantID),
		body: map[string]any{
			"tenant_id":     tenantID.String(),
			"slug":          "flow-006-corp",
			"name":          "Flow 006 Corp",
			"plan":          "starter",
			"owner_user_id": ownerID.String(),
		},
	})
	require.Equal(t, http.StatusCreated, code,
		"P13-FLOW-006: I-1 provision tenant must return 201 (got %d body=%s)", code, string(body))

	// Verify all §8.1 outputs materialised.
	var tCount, dmCount, trCount, tdCount, rlCount int
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM tenants WHERE id = $1`, tenantID).Scan(&tCount))
	assert.Equal(t, 1, tCount, "P13-FLOW-006: tenant row inserted")
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM tenant_departments WHERE tenant_id = $1`, tenantID).Scan(&tdCount))
	assert.Equal(t, 5, tdCount, "P13-FLOW-006: 5 default depts activated")
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM tenant_memberships WHERE tenant_id = $1 AND user_id = $2`,
		tenantID, ownerID).Scan(&dmCount))
	assert.Equal(t, 1, dmCount, "P13-FLOW-006: owner membership created")
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM tenant_roles WHERE tenant_id = $1 AND user_id = $2 AND role_id = $3`,
		tenantID, ownerID, e2eOwnerRoleID).Scan(&trCount))
	assert.Equal(t, 1, trCount, "P13-FLOW-006: tenant_owner role granted")
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM dept_role_labels WHERE tenant_id = $1`, tenantID).Scan(&rlCount))
	assert.Equal(t, 3, rlCount, "P13-FLOW-006: 3 default role labels seeded")

	// Verify events queued to outbox (TenantCreated + TrialStarted at minimum).
	var outboxCount int
	require.NoError(t, e.rawPool.QueryRow(e.ctx,
		`SELECT count(*) FROM outbox_events WHERE tenant_id = $1`, tenantID.String()).Scan(&outboxCount))
	assert.GreaterOrEqual(t, outboxCount, 2,
		"P13-FLOW-006: at least TenantCreated + TrialStarted must be queued")
}

// ── P13-FLOW-007 ────────────────────────────────────────────────────────────

// TestReconcileRoles — PUT roles is idempotent-declarative:
// send the desired set, get exactly that set (grants missing, revokes extras).
func TestReconcileRoles(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-007")
	owner := e.seedOwner(t, tenantID)
	target := e.seedActiveMember(t, tenantID)

	// Target starts with zero elevated roles. Reconcile → [tender_admin].
	code, _, body := e.do(t, reqOpts{
		method:  http.MethodPut,
		path:    "/api/v1/tenants/" + tenantID.String() + "/members/" + target.String() + "/roles",
		headers: ownerHeaders(owner, tenantID),
		body:    map[string]any{"roles": []string{e2eTenderRoleID.String()}},
	})
	require.Contains(t, []int{http.StatusOK, http.StatusNoContent}, code,
		"P13-FLOW-007: reconcile must succeed (got %d body=%s)", code, string(body))

	var got []uuid.UUID
	rows, err := e.rawPool.Query(e.ctx,
		`SELECT role_id FROM tenant_roles WHERE tenant_id = $1 AND user_id = $2 AND deleted_at IS NULL ORDER BY role_id`,
		tenantID, target)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var rid uuid.UUID
		require.NoError(t, rows.Scan(&rid))
		got = append(got, rid)
	}
	assert.Equal(t, []uuid.UUID{e2eTenderRoleID}, got,
		"P13-FLOW-007: tenant_roles must contain exactly the reconciled set")
}

// ── PUB-1 (LLD §5.4/§8.11, IAM HLD §8.2.7) ──────────────────────────────────

// TestPublicTenantResolve_RoundTrip provisions a tenant through the real
// I-1 flow (§8.1), then resolves it by slug the way the pre-login screen
// does: a bare request with no headers at all.
func TestPublicTenantResolve_RoundTrip(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := uuid.New()
	code, _, body := e.do(t, reqOpts{
		method:  http.MethodPost,
		path:    "/api/v1/internal/tenants",
		headers: systemHeaders(tenantID),
		body: map[string]any{
			"tenant_id": tenantID.String(), "slug": "pub1-roundtrip", "name": "PUB-1 Round Trip",
			"plan": "starter", "owner_user_id": uuid.New().String(),
		},
	})
	require.Equal(t, http.StatusCreated, code, string(body))

	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/public/tenants/resolve?identifier=pub1-roundtrip"})
	require.Equal(t, http.StatusOK, code, string(body))
	var got map[string]any
	unmarshalBody(t, body, &got)
	assert.Equal(t, map[string]any{
		"found": true, "realm": "trial", "strategy": "shared", "tenant_id": tenantID.String(),
	}, got, "a freshly provisioned tenant is trial-shaped (§8.1): shared realm, tenant_id hint (PUBRES-4)")

	code, _, body = e.do(t, reqOpts{method: http.MethodGet, path: "/api/v1/public/tenants/resolve?identifier=no-such-workspace"})
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"found":false}`, string(body))
}

// ── P13-FLOW-008 ────────────────────────────────────────────────────────────

// TestSessionContextMatchesI8 — P-35 over the real router and Postgres: the
// caller's roles/plan/feature_flags/departments equal I-8's projection for
// the same (tenant, user), which is what AuthZ Enrichment injects as
// headers; a user with no membership gets I-8's 404.
func TestSessionContextMatchesI8(t *testing.T) {
	e := newE2EEnv(t)
	tenantID := e.seedTenant(t, "flow-008")
	userID := e.seedOwner(t, tenantID)

	code, _, body := e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/internal/users/" + userID.String() + "/memberships?tenant_id=" + tenantID.String(),
		headers: systemHeaders(tenantID),
	})
	require.Equal(t, http.StatusOK, code, "I-8 (got %d body=%s)", code, string(body))
	var i8 map[string]any
	unmarshalBody(t, body, &i8)

	code, _, body = e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/me/session-context",
		headers: ownerHeaders(userID, tenantID),
	})
	require.Equal(t, http.StatusOK, code,
		"P13-FLOW-008: session-context must return 200 (got %d body=%s)", code, string(body))
	var sc map[string]any
	unmarshalBody(t, body, &sc)

	assert.Equal(t, tenantID.String(), sc["tenant_id"])
	// I-8 roles is now []TenantRoleView objects (ADR-0009); P-35 roles is []string
	// (role names). Use the backward-compat role_names field from I-8 to compare.
	assert.Equal(t, i8["role_names"], sc["roles"], "x-tenant-roles source")
	assert.Equal(t, i8["plan"], sc["plan"], "x-plan source")
	assert.Equal(t, i8["feature_flags"], sc["feature_flags"], "x-feature-flags source (tenant not read-only)")
	assert.Equal(t, i8["read_only"], sc["read_only"])
	assert.Contains(t, sc["roles"], "member", "derived member role (TR-7)")
	i8Depts, _ := i8["departments"].([]any)
	scDepts, _ := sc["departments"].([]any)
	require.Len(t, scDepts, len(i8Depts))
	for i := range i8Depts {
		d, _ := i8Depts[i].(map[string]any)
		got, _ := scDepts[i].(map[string]any)
		assert.Equal(t, d["department_id"], got["id"])
		assert.Equal(t, d["role_level"], got["level"])
	}
	assert.NotNil(t, sc["mfa_freshness_seconds"])
	assert.NotEmpty(t, sc["locale"])
	assert.Equal(t, "flow-008", sc["slug"], "the caller's own workspace slug")

	// A user with no membership in the tenant: I-8's answer, 404.
	code, _, body = e.do(t, reqOpts{
		method:  http.MethodGet,
		path:    "/api/v1/me/session-context",
		headers: ownerHeaders(uuid.New(), tenantID),
	})
	require.Equal(t, http.StatusNotFound, code, "P13-FLOW-008: no membership → 404 (body=%s)", string(body))
}
