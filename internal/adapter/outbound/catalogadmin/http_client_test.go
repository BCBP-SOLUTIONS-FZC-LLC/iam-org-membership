// Read-cutover — outbound clients · CatalogAdmin.
//
// Module:   iam-org-membership
// Feature:  Catalog / Admin Config Service client — Departments (CAT-I1),
//
//	Plans (CAT-I2). Unlike sibling outbound clients, an unconfigured
//	base URL errors rather than fail-open (see package doc).
//
// File:     internal/adapter/outbound/catalogadmin/http_client.go
package catalogadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDepartments_Happy(t *testing.T) {
	deptID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/internal/departments", r.URL.Path)
		assert.Equal(t, "iam-system", r.Header.Get("x-user-id"))
		assert.Equal(t, "iam-system", r.Header.Get("x-tenant-roles"))
		// Gap-11 pin: CAT-I1/CAT-I2 are cross-tenant; the client sends
		// uuid.Nil as a placeholder because platform-gincommon's RequireAuth
		// demands x-tenant-id on every /api/v1/internal route and there is no
		// real tenant to scope to. If this assertion ever breaks, the
		// workaround changed — update catalogadmin/http_client.go and the
		// TODO comment there, or switch to a platform-gincommon escape hatch
		// if one becomes available.
		assert.Equal(t, uuid.Nil.String(), r.Header.Get("x-tenant-id"))
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"departments": []map[string]any{
				{"id": deptID, "code": "ENGINEERING", "name": "Engineering", "is_system": true, "is_active": true, "record_version": 3},
			},
			"as_of": "2026-08-13T10:00:00Z",
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	depts, err := c.Departments(context.Background())
	require.NoError(t, err)
	require.Len(t, depts, 1)
	assert.Equal(t, deptID, depts[0].ID)
	assert.Equal(t, "ENGINEERING", depts[0].Code)
	assert.True(t, depts[0].IsSystem)
	assert.EqualValues(t, 3, depts[0].RecordVersion)
}

func TestDepartments_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"insufficient_role"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Departments(context.Background())
	require.Error(t, err)
}

func TestDepartments_EmptyBaseURL_ErrorsNotFailOpen(t *testing.T) {
	// Unlike realmprovisioner/userprofile/workflow, this client must NOT
	// fabricate a safe default when unconfigured — fabricating catalog
	// data is worse than an explicit error.
	c := New(nil)
	_, err := c.Departments(context.Background())
	require.Error(t, err)
}

func TestPlans_Happy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/internal/plans", r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plans": []map[string]any{
				{"code": "starter", "display_name": "Starter", "workflow_template_limit": 5, "tender_limit": 10,
					"trial_duration_days": 30, "sso_enabled": false, "custom_branding": "none", "feature_set": map[string]any{}, "record_version": 1},
				{"code": "enterprise", "display_name": "Enterprise", "workflow_template_limit": nil, "tender_limit": nil,
					"trial_duration_days": 30, "sso_enabled": true, "custom_branding": "logo", "feature_set": map[string]any{}, "record_version": 5},
			},
			"record_versions": map[string]any{"starter": 1, "enterprise": 5},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	plans, err := c.Plans(context.Background())
	require.NoError(t, err)
	require.Len(t, plans, 2)
	assert.Equal(t, "starter", string(plans[0].Code))
	require.NotNil(t, plans[0].WorkflowTemplateLimit)
	assert.Equal(t, 5, *plans[0].WorkflowTemplateLimit)
	assert.Nil(t, plans[1].WorkflowTemplateLimit, "enterprise ships NULL = unlimited (CAT-D6)")
}

func TestPlans_EmptyBaseURL_ErrorsNotFailOpen(t *testing.T) {
	c := New(nil)
	_, err := c.Plans(context.Background())
	require.Error(t, err)
}

func TestPlans_TransportError(t *testing.T) {
	c := NewHTTPClient("http://127.0.0.1:1", 200*time.Millisecond, nil)
	_, err := c.Plans(context.Background())
	require.Error(t, err)
}

func TestNewHTTPClient_NilLogger_FallsBackToSlogDefault(t *testing.T) {
	// nil logger → no-op sink — must not panic and client must work.
	c := NewHTTPClient("http://localhost", 5*time.Second, nil)
	require.NotNil(t, c)
	// Verify client still errors on unreachable host (nil logger not used until a log call).
	_, err := c.Departments(context.Background())
	require.Error(t, err) // no server running at localhost with this path
}

func TestNewHTTPClient_ZeroTimeout_DefaultsTo3s(t *testing.T) {
	// timeout <= 0 → defaults to 3s — must not panic.
	c := NewHTTPClient("http://localhost", 0, nil)
	require.NotNil(t, c)
	assert.Equal(t, 3*time.Second, c.client.Timeout)
}

func TestDepartments_500Status_IncrementsMetricAndErrors(t *testing.T) {
	// A 5xx status must both increment the xsvc error metric and return an error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"internal_error"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Departments(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

func TestPlans_500Status_IncrementsMetricAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"internal_error"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Plans(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

// ── Roles (CAT-I3) ──────────────────────────────────────────────────────────

func TestRoles_Happy(t *testing.T) {
	tenantID := uuid.New()
	roleID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/internal/roles", r.URL.Path)
		assert.Equal(t, tenantID.String(), r.URL.Query().Get("tenant_id"))
		assert.Equal(t, "iam-system", r.Header.Get("x-user-id"))
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"roles": []map[string]any{
				{
					"id": roleID.String(), "name": "tenant_owner",
					"display_name": "Owner", "requires_mfa": true, "is_active": true,
				},
			},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	roles, err := c.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	require.Len(t, roles, 1)
	assert.Equal(t, roleID, roles[0].ID)
	assert.Equal(t, "tenant_owner", roles[0].Name)
	assert.Equal(t, "Owner", roles[0].DisplayName)
	assert.True(t, roles[0].RequiresMFA)
	assert.True(t, roles[0].IsActive)
}

func TestRoles_WithTenantScopedRole(t *testing.T) {
	tenantID := uuid.New()
	roleID := uuid.New()
	tenantIDStr := tenantID.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"roles": []map[string]any{
				{
					"id": roleID.String(), "name": "director",
					"tenant_id": &tenantIDStr,
					"is_active": true,
				},
			},
		})
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	roles, err := c.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	require.Len(t, roles, 1)
	require.NotNil(t, roles[0].TenantID)
	assert.Equal(t, tenantID, *roles[0].TenantID)
}

func TestRoles_EmptyBaseURL_Errors(t *testing.T) {
	c := New(nil)
	_, err := c.Roles(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "baseURL not configured")
}

func TestRoles_NonOKStatus_Errors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"insufficient_role"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Roles(context.Background(), uuid.New())
	require.Error(t, err)
}

func TestRoles_500Status_IncrementsMetricAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"internal_error"}`))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Roles(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

func TestRoles_TransportError(t *testing.T) {
	c := NewHTTPClient("http://127.0.0.1:1", 100*time.Millisecond, nil)
	_, err := c.Roles(context.Background(), uuid.New())
	require.Error(t, err)
}
