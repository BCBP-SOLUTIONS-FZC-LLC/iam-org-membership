// Package catalogadmin is the outbound HTTP client for the Catalog /
// Admin Config Service (catalog-admin-config), which owns the global
// departments/plans catalogs as of ADR-0007 Wave 1. Two read-only,
// mesh-only bulk methods:
//
//   - Departments — GET /api/v1/internal/departments (CAT-I1)
//   - Plans       — GET /api/v1/internal/plans        (CAT-I2)
//
// Timeout via CATALOG_ADMIN_TIMEOUT_MS (default 3000).
//
// Unlike the sibling outbound clients in this package family
// (realmprovisioner, userprofile, workflow), an unconfigured base URL is
// NOT a fail-open condition here — fabricating department/plan data would
// be a worse failure mode than erroring. Both methods return a plain
// error when CATALOG_ADMIN_BASE_URL is unset; resilience comes from
// service.CatalogService's cache + stale-if-error layer, not from this
// client inventing a safe default.
package catalogadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/httpx"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
)

// xsvcService is this client's platform_dependency_* target_service
// label value (LLD §11.2) — the downstream peer being called, distinct
// from the metric's "service" const label (this service's own identity).
const xsvcService = "catalog"

type HTTPClient struct {
	baseURL string
	client  *http.Client
	logger  port.Logger
}

var _ port.CatalogAdminClient = (*HTTPClient)(nil)

func NewHTTPClient(baseURL string, timeout time.Duration, logger port.Logger) *HTTPClient {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &HTTPClient{
		baseURL: baseURL,
		client:  httpx.NewClient(timeout),
		logger:  logger,
	}
}

// New preserves the sibling clients' factory-name convention so main.go's
// wiring reads the same way for every outbound client. log is the shared
// gincommon Zap logger (may be nil — warn() is then a no-op).
func New(log port.Logger) *HTTPClient {
	baseURL := envOr("CATALOG_ADMIN_BASE_URL", "")
	timeout := envDurationMs("CATALOG_ADMIN_TIMEOUT_MS", 3*time.Second)
	return NewHTTPClient(baseURL, timeout, log)
}

func (c *HTTPClient) warn(msg string, kv ...any) {
	if c.logger != nil {
		c.logger.Warn(msg, port.Fields(kv...))
	}
}

// catalogDepartmentsResponse mirrors catalog-admin-config's
// InternalDepartmentsResponse DTO (CAT-I1).
type catalogDepartmentsResponse struct {
	Departments []struct {
		ID            uuid.UUID `json:"id"`
		Code          string    `json:"code"`
		Name          string    `json:"name"`
		IsSystem      bool      `json:"is_system"`
		IsActive      bool      `json:"is_active"`
		RecordVersion int64     `json:"record_version"`
	} `json:"departments"`
	AsOf string `json:"as_of"`
}

// catalogPlansResponse mirrors catalog-admin-config's
// InternalPlansResponse DTO (CAT-I2). All 14 published fields are decoded
// so callers can access them without a re-fetch; Core only acts on a subset.
type catalogPlansResponse struct {
	Plans []struct {
		Code                    string         `json:"code"`
		DisplayName             string         `json:"display_name"`
		WorkflowTemplateLimit   *int           `json:"workflow_template_limit"`
		TenderLimit             *int           `json:"tender_limit"`
		TrialDurationDays       int            `json:"trial_duration_days"`
		SSOEnabled              bool           `json:"sso_enabled"`
		CustomBranding          string         `json:"custom_branding"`
		FeatureSet              map[string]any `json:"feature_set"`
		RecordVersion           int64          `json:"record_version"`
		LLMTokenQuotaMonthly    int64          `json:"llm_token_quota_monthly"`
		APIRequestBudgetMonthly int64          `json:"api_request_budget_monthly"`
		APIRateLimitRPS         int            `json:"api_rate_limit_rps"`
		AuditQueryWindowDays    int            `json:"audit_query_window_days"`
		ModelTier               string         `json:"model_tier"`
		TrialProfiles           []string       `json:"trial_profiles"`
	} `json:"plans"`
	RecordVersions map[string]int64 `json:"record_versions"`
}

func (c *HTTPClient) Departments(ctx context.Context) ([]port.CatalogDepartment, error) {
	const endpoint = "departments"
	if c.baseURL == "" {
		return nil, errors.New("catalogadmin: baseURL not configured — CATALOG_ADMIN_BASE_URL must be set")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/api/v1/internal/departments", nil)
	if err != nil {
		return nil, err
	}
	c.setInternalHeaders(req)

	start := time.Now()
	resp, err := c.client.Do(req)
	metrics.ObserveDependencyCall(xsvcService, endpoint, time.Since(start).Seconds(), resp, err)
	if err != nil {
		metrics.IncDependencyError(xsvcService, endpoint, metrics.DependencyErrorReason(err))
		c.warn("catalogadmin: Departments transport error", "error", err.Error())
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 500 {
			metrics.IncDependencyError(xsvcService, endpoint, metrics.HTTPStatusReason(resp.StatusCode))
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("catalogadmin: Departments returned %d: %s", resp.StatusCode, string(msg))
	}
	var out catalogDepartmentsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	depts := make([]port.CatalogDepartment, len(out.Departments))
	for i, d := range out.Departments {
		depts[i] = port.CatalogDepartment{
			ID: d.ID, Code: d.Code, Name: d.Name,
			IsSystem: d.IsSystem, IsActive: d.IsActive, RecordVersion: d.RecordVersion,
		}
	}
	return depts, nil
}

func (c *HTTPClient) Plans(ctx context.Context) ([]port.CatalogPlan, error) {
	const endpoint = "plans"
	if c.baseURL == "" {
		return nil, errors.New("catalogadmin: baseURL not configured — CATALOG_ADMIN_BASE_URL must be set")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/api/v1/internal/plans", nil)
	if err != nil {
		return nil, err
	}
	c.setInternalHeaders(req)

	start := time.Now()
	resp, err := c.client.Do(req)
	metrics.ObserveDependencyCall(xsvcService, endpoint, time.Since(start).Seconds(), resp, err)
	if err != nil {
		metrics.IncDependencyError(xsvcService, endpoint, metrics.DependencyErrorReason(err))
		c.warn("catalogadmin: Plans transport error", "error", err.Error())
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 500 {
			metrics.IncDependencyError(xsvcService, endpoint, metrics.HTTPStatusReason(resp.StatusCode))
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("catalogadmin: Plans returned %d: %s", resp.StatusCode, string(msg))
	}
	var out catalogPlansResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	plans := make([]port.CatalogPlan, len(out.Plans))
	for i, p := range out.Plans {
		plans[i] = port.CatalogPlan{
			Code: domain.TenantPlan(p.Code), DisplayName: p.DisplayName,
			WorkflowTemplateLimit: p.WorkflowTemplateLimit, TenderLimit: p.TenderLimit,
			TrialDurationDays: p.TrialDurationDays, SSOEnabled: p.SSOEnabled,
			CustomBranding: p.CustomBranding, FeatureSet: p.FeatureSet,
			RecordVersion:           p.RecordVersion,
			LLMTokenQuotaMonthly:    p.LLMTokenQuotaMonthly,
			APIRequestBudgetMonthly: p.APIRequestBudgetMonthly,
			APIRateLimitRPS:         p.APIRateLimitRPS,
			AuditQueryWindowDays:    p.AuditQueryWindowDays,
			ModelTier:               p.ModelTier,
			TrialProfiles:           p.TrialProfiles,
		}
	}
	return plans, nil
}

// catalogRolesResponse mirrors catalog-admin-config's InternalRolesResponse DTO (CAT-I3).
type catalogRolesResponse struct {
	Roles []struct {
		ID           string  `json:"id"`
		TenantID     *string `json:"tenant_id,omitempty"`
		Name         string  `json:"name"`
		DisplayName  string  `json:"display_name"`
		RequiresMFA  bool    `json:"requires_mfa"`
		IsActive     bool    `json:"is_active"`
		IsAssignable bool    `json:"is_assignable"`
	} `json:"roles"`
}

func (c *HTTPClient) Roles(ctx context.Context, tenantID uuid.UUID) ([]port.CatalogRole, error) {
	const endpoint = "roles"
	if c.baseURL == "" {
		return nil, errors.New("catalogadmin: baseURL not configured — CATALOG_ADMIN_BASE_URL must be set")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/api/v1/internal/roles?tenant_id="+tenantID.String(), nil)
	if err != nil {
		return nil, err
	}
	c.setInternalHeaders(req)

	start := time.Now()
	resp, err := c.client.Do(req)
	metrics.ObserveDependencyCall(xsvcService, endpoint, time.Since(start).Seconds(), resp, err)
	if err != nil {
		metrics.IncDependencyError(xsvcService, endpoint, metrics.DependencyErrorReason(err))
		c.warn("catalogadmin: Roles transport error", "error", err.Error())
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 500 {
			metrics.IncDependencyError(xsvcService, endpoint, metrics.HTTPStatusReason(resp.StatusCode))
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("catalogadmin: Roles returned %d: %s", resp.StatusCode, string(msg))
	}
	var out catalogRolesResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	roles := make([]port.CatalogRole, len(out.Roles))
	for i, r := range out.Roles {
		roleID, _ := uuid.Parse(r.ID)
		var tid *uuid.UUID
		if r.TenantID != nil {
			parsed, _ := uuid.Parse(*r.TenantID)
			tid = &parsed
		}
		roles[i] = port.CatalogRole{
			ID: roleID, TenantID: tid, Name: r.Name,
			DisplayName: r.DisplayName, RequiresMFA: r.RequiresMFA,
			IsActive: r.IsActive, IsAssignable: r.IsAssignable,
		}
	}
	return roles, nil
}

// setInternalHeaders authenticates as the reserved iam-system principal
// (RLS-5/IAPI-2-equivalent on the catalog-admin-config side). That
// service has no tenant concept, but its identity-bridge middleware still
// requires a well-formed UUID in x-tenant-id.
//
// Gap-11 workaround: uuid.Nil ("00000000-0000-0000-0000-000000000000") is
// sent as a placeholder because CAT-I1/CAT-I2 are cross-tenant calls with
// no real tenant to scope to. The Catalog Service's IdentityBridgeMiddleware
// accepts uuid.Nil (it is a valid UUID format) and never reads the value.
// Risk: if platform-gincommon is ever updated to reject uuid.Nil as invalid,
// these calls will start returning 401.
// TODO: Add a platform-level escape hatch in platform-gincommon for
// truly cross-tenant internal routes so this workaround is no longer needed.
func (c *HTTPClient) setInternalHeaders(req *http.Request) {
	req.Header.Set("x-user-id", "iam-system")
	req.Header.Set("x-tenant-id", uuid.Nil.String())
	req.Header.Set("x-tenant-roles", "iam-system")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDurationMs(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Millisecond
		}
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}
