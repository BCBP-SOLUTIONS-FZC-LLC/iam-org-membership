// Package http's router.go is the single source of truth for this
// service's HTTP surface: every path, method, middleware, and route group.
// It mirrors group-mapping-jit-config's own router.go (ADR-0007 Wave 2) —
// main.go's job is to construct dependencies and call NewRouter, not to
// encode routing decisions itself. Before this file existed, main.go's
// inline route table had already drifted from test/e2e/harness_test.go's
// hand-copied duplicate (missing the activeTenantGate/activeMemberGate
// gates, missing I-... routes added later) — a single NewRouter used by
// both main.go and the e2e harness makes that drift impossible.
package http

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/inbound/http/apierrors"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
)

// Pinger is satisfied by any dependency /readyz must check. pgcommon.Pool,
// valkey.Cache, and the outbox runner are each wrapped to implement it by
// the composition root (cmd/server/main.go) — this package never imports
// those concrete outbound types directly.
type Pinger interface {
	Health(ctx context.Context) error
}

// DocsConfig controls whether — and how — the interactive docs surface
// (Swagger UI, AsyncAPI catalog) is exposed. Outside production (APP_ENV=prod) it's
// always on; in production it's opt-in via Enabled and, if AuthToken is
// set, gated behind a bearer token so the API surface isn't exposed to
// the open internet by default. Mirrors group-mapping-jit-config's
// DocsConfig exactly.
type DocsConfig struct {
	Environment string
	Enabled     bool
	AuthToken   string
}

func (d DocsConfig) active() bool {
	return d.Environment != "prod" || d.Enabled
}

// RouterConfig bundles every dependency NewRouter needs: the already-built
// handlers (composition root's job to construct), the two repositories
// used directly by gate middleware, the three readiness pingers, and the
// shared gincommon/docs configuration.
type RouterConfig struct {
	GinConfig gincommon.Config
	Docs      DocsConfig

	TenantRepo     port.TenantRepository
	MembershipRepo port.MembershipRepository

	TenantHandler         *TenantHandler
	DepartmentHandler     *DepartmentHandler
	MembershipHandler     *MembershipHandler
	DeptMembershipHandler *DeptMembershipHandler
	RoleLabelHandler      *RoleLabelHandler
	InvitationHandler     *InvitationHandler
	OperatorHandler       *OperatorHandler
	InternalHandler       *InternalHandler
	// MeHandler serves /api/v1/me/* (P-35, the caller's own session
	// context). Optional: left nil, no /me route is registered.
	MeHandler *MeHandler
	// BrandingHandler serves the tenant logo upload (P-36, P-37). Optional:
	// left nil, no branding route is registered.
	BrandingHandler *BrandingHandler
	// OperatorQueryHandler serves the operator console reads O-8..O-10.
	OperatorQueryHandler *OperatorQueryHandler
	// TenantRosterHandler serves C-IAM-5 (GET /internal/tenants/:id/members).
	TenantRosterHandler *TenantRosterHandler
	// PublicHandler serves /api/v1/public/* (PUB-1). Optional: left nil,
	// no public route is registered.
	PublicHandler *PublicHandler

	Postgres Pinger
	// SysPostgres is optional — the BYPASSRLS *pgcommon.Pool used by
	// cross-tenant reconciler/metric-exporter paths (LLD §4.4), deliberately
	// with no GUCProvider so it sees across every tenant. Same Pinger wiring
	// as Postgres above (via Ping/Health) — it's a separate physical
	// connection pool from the app pool, so a credential rotation or network
	// partition specific to that role would otherwise go unnoticed here.
	// Left nil, this check is skipped.
	SysPostgres Pinger
	Cache       Pinger
	Outbox      Pinger
	// Consumers are per-queue heartbeat pingers (OBS-1). Each entry
	// corresponds to one SQS consumer goroutine; /readyz returns 503 and
	// removes the pod from rotation when any consumer goroutine exits
	// (panicked or returned a terminal error). Nil entries are skipped.
	// Left empty, no consumer checks are performed (e.g. when all queue
	// URLs are unset in a dev environment).
	Consumers []Pinger

	// Liveness are background loops /healthz checks: a deadlocked or dead
	// loop fails liveness (and the pod restarts), a dependency outage never
	// does. The platform-audit runner's Alive() goes here, not in /readyz
	// (platform-audit §11.6). Nil entries are skipped.
	Liveness []Pinger

	// StrictTenantPathValidation makes BindPathTenant reject (400
	// TENANT_MISMATCH) an /internal/tenants/:id/* request whose x-tenant-id
	// differs from the path tenant, instead of overriding the header.
	// Default false (STRICT_TENANT_PATH_VALIDATION).
	StrictTenantPathValidation bool
}

// defaultRequestTimeout is the per-request deadline when RouterConfig's
// GinConfig leaves RequestTimeout unset.
const defaultRequestTimeout = 30 * time.Second

// Router owns the Gin engine for this service.
type Router struct {
	engine *gin.Engine
}

// Handler returns the http.Handler to serve.
func (r *Router) Handler() http.Handler { return r.engine }

// NewRouter builds and wires every route this service exposes: public
// /api/v1/*, operator /api/v1/operator/*, internal /api/v1/internal/*,
// the unauthenticated infra probes, and (when enabled) the docs surface.
func NewRouter(cfg RouterConfig) *Router {
	r := gin.New()
	// Return 405 Method Not Allowed (with Allow header) when a path exists
	// but the HTTP method is not registered, instead of the default 404.
	r.HandleMethodNotAllowed = true

	// RFC 9457 §4.2: unregistered routes and disallowed methods must return
	// application/problem+json, not Gin's default plain-text bodies.
	r.NoRoute(func(c *gin.Context) {
		gincommon.AbortWithProblem(c, problem.NewNotFoundError("the requested route does not exist").
			WithCode(apierrors.CodeRouteNotFound))
	})
	r.NoMethod(func(c *gin.Context) {
		gincommon.AbortWithProblem(c, problem.NewError(problem.TypeMethodNotAllowed,
			"HTTP method not allowed for this route"))
	})

	// 1 MB body cap to prevent memory exhaustion via oversized JSON payloads.
	r.Use(func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		c.Next()
	})
	// Panic recovery, request-ID, tracing, correlation, metrics, logging —
	// and, innermost, the request deadline (GinConfig.RequestTimeout,
	// defaulted to defaultRequestTimeout). Inside observability, a timeout is
	// recorded as the 503 the client gets; registered outside it (the old
	// r.Use(TimeoutMiddleware) first), metrics and logs recorded 200.
	ginCfg := cfg.GinConfig
	if ginCfg.RequestTimeout <= 0 {
		ginCfg.RequestTimeout = defaultRequestTimeout
	}
	r.Use(gincommon.ObservabilityMiddlewares(ginCfg)...)

	registerInfraRoutes(r, cfg)
	registerDocsRoutes(r, cfg)
	registerAPIRoutes(r, cfg)
	registerPublicRoutes(r, cfg)

	RegisterValidators()

	prewarmTenantPathMismatch(r)
	return &Router{engine: r}
}

// ── Infra routes (unauthenticated, registered before auth so LB probes
// with no headers still get 200) ────────────────────────────────────────

type healthHandlers struct {
	postgres    Pinger
	sysPostgres Pinger // optional — see RouterConfig.SysPostgres
	cache       Pinger
	outbox      Pinger
	consumers   []Pinger // per-queue heartbeats (OBS-1); nil entries skipped
	liveness    []Pinger // background-loop heartbeats for /healthz; nil entries skipped
}

func registerInfraRoutes(r *gin.Engine, cfg RouterConfig) {
	h := &healthHandlers{
		postgres:    cfg.Postgres,
		sysPostgres: cfg.SysPostgres,
		cache:       cfg.Cache,
		outbox:      cfg.Outbox,
		consumers:   cfg.Consumers,
		liveness:    cfg.Liveness,
	}
	r.GET("/healthz", h.healthz)
	r.GET("/readyz", h.readyz)
	// /metrics is served on its own dedicated port (METRICS_PORT, see
	// cmd/server/main.go's metricsServer) — not on this router — so
	// scraping never shares a listener with tenant-facing/gateway traffic.
	// Mirrors iam-tender-acl's identical split.
}

// healthz is a liveness check: ok while the process answers HTTP and its
// background loops (the platform-audit delivery runner) are not stalled. It
// never inspects dependencies — see /readyz for that.
//
// @Summary      Liveness probe
// @Description  Returns ok while the process answers HTTP and its background loops (the audit delivery runner) are not stalled; 503 when one is. Never inspects dependencies.
// @Tags         infra
// @Produce      json
// @Success      200  {object}  map[string]string
// @Failure      503  {object}  map[string]string
// @Router       /healthz [get]
func (h *healthHandlers) healthz(c *gin.Context) {
	for _, p := range h.liveness {
		if p == nil {
			continue
		}
		if err := p.Health(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy", "error": err.Error()})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// readyz checks Postgres, Valkey, the outbox runner, and SQS consumer
// goroutines (OBS-1), and reports 503 if any of them except Valkey is not
// ready. Valkey only degrades the response body (CACHE-9).
//
// @Summary      Readiness probe
// @Description  Checks Postgres, Valkey, the outbox runner, and SQS consumer goroutines. Returns 503 if any required dependency is not ready; Valkey is advisory (CACHE-9) and a failing cache is reported as "cache":"degraded" with 200.
// @Tags         infra
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Failure      503  {object}  map[string]interface{}
// @Router       /readyz [get]
func (h *healthHandlers) readyz(c *gin.Context) {
	ctx := c.Request.Context()
	healthy := true
	checks := gin.H{}

	if err := h.postgres.Health(ctx); err != nil {
		checks["database"] = "down"
		healthy = false
	} else {
		checks["database"] = "ok"
	}
	// sysPostgres (BYPASSRLS pool) is a separate physical connection pool
	// from the app pool above — a credential rotation or network partition
	// specific to that role would otherwise go unnoticed by /readyz until
	// the next cross-tenant sweep/reconciler run failed. Optional: skipped
	// when unset (e.g. single-role local dev).
	if h.sysPostgres != nil {
		if err := h.sysPostgres.Health(ctx); err != nil {
			checks["sys_database"] = "down"
			healthy = false
		} else {
			checks["sys_database"] = "ok"
		}
	}
	// Cache is advisory (CACHE-2/CACHE-9): every read falls through to
	// Postgres, so a Valkey outage is reported as "degraded" but does NOT
	// fail readiness — failing it would pull every pod out of rotation at
	// once while the API still answers from the database.
	if err := h.cache.Health(ctx); err != nil {
		checks["cache"] = "degraded"
	} else {
		checks["cache"] = "ok"
	}
	if err := h.outbox.Health(ctx); err != nil {
		checks["outbox"] = "initialising"
		healthy = false
	} else {
		checks["outbox"] = "ok"
	}
	// OBS-1: SQS consumer goroutine liveness. A dead consumer passes no
	// visible signal other than rising SQS ApproximateAgeOfOldestMessage —
	// failing /readyz here removes the pod from rotation immediately so the
	// operator alert fires and traffic is drained to healthy pods instead.
	// Each entry is one queue heartbeat; nil entries are skipped (e.g. when
	// a queue URL is unset in a dev environment).
	for i, cp := range h.consumers {
		if cp == nil {
			continue
		}
		key := fmt.Sprintf("consumer_%d", i)
		if err := cp.Health(ctx); err != nil {
			checks[key] = err.Error()
			healthy = false
		} else {
			checks[key] = "ok"
		}
	}

	status := http.StatusOK
	overall := "ready"
	if !healthy {
		status = http.StatusServiceUnavailable
		overall = "not ready"
	}
	c.JSON(status, gin.H{"status": overall, "checks": checks})
}

// ── Docs surface ─────────────────────────────────────────────────────────

// registerDocsRoutes mirrors sibling iam-user-profile2 exactly:
//
//	/swagger/*any    Swagger UI (REST APIs, custom BCBP theme, Try-it-out)
//	/asyncapi        Custom event catalog page
//	/asyncapi.yaml   Raw AsyncAPI 3.0 spec (embedded YAML)
func registerDocsRoutes(r *gin.Engine, cfg RouterConfig) {
	if !cfg.Docs.active() {
		return
	}

	secHeaders := func(c *gin.Context) {
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
				"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; "+
				"img-src 'self' data:; font-src 'self' data: https://fonts.gstatic.com; "+
				"connect-src 'self'")
		c.Next()
	}

	var authMiddleware gin.HandlerFunc = func(c *gin.Context) { c.Next() }
	if cfg.Docs.Environment == "prod" {
		if cfg.Docs.AuthToken != "" {
			// Constant-time compare (crypto/subtle) rather than != — a plain
			// string compare short-circuits on the first differing byte, a
			// timing side-channel an attacker could use to recover the
			// token one byte at a time.
			want := []byte("Bearer " + cfg.Docs.AuthToken)
			authMiddleware = func(c *gin.Context) {
				got := []byte(c.GetHeader("Authorization"))
				if len(got) != len(want) || subtle.ConstantTimeCompare(got, want) != 1 {
					gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("docs require Authorization: Bearer <DOCS_AUTH_TOKEN>"))
					return
				}
				c.Next()
			}
		} else if cfg.GinConfig.Logger != nil {
			cfg.GinConfig.Logger.Warn("DOCS_ENABLED in production without DOCS_AUTH_TOKEN — docs surface is unauthenticated", nil)
		}
	}

	stdSwagger := ginSwagger.WrapHandler(swaggerFiles.Handler)
	r.GET("/swagger/*any", secHeaders, authMiddleware, func(c *gin.Context) {
		switch {
		case strings.HasSuffix(c.Request.URL.Path, "/index.css"):
			SwaggerThemeHandler(c)
		case strings.HasSuffix(c.Request.URL.Path, "/swagger-initializer.js"):
			SwaggerInitializerHandler(c)
		default:
			stdSwagger(c)
		}
	})
	r.GET("/asyncapi", secHeaders, authMiddleware, AsyncAPIHandler)
	r.GET("/asyncapi.yaml", secHeaders, authMiddleware, AsyncAPIYAMLHandler)
}

// ── Business API routes ──────────────────────────────────────────────────

// ── Public, unauthenticated routes (/api/v1/public/*, PUB-1) ─────────────
//
// Registered directly on the engine, NOT under registerAPIRoutes' protected
// /api/v1 group: that group's gincommon.ProtectedMiddlewares 401s on a
// missing x-tenant-id/x-user-id, and PUB-1 serves an anonymous pre-login
// browser that has neither (PUBRES-1). These routes still get the
// engine-level stack (body cap, timeout, request-id/tracing/metrics/logging)
// but never GUCBridgeMiddleware, RequireAuth or any role gate. With no
// app.tenant_id GUC bound, the handler's repository runs on the BYPASSRLS
// sysPool (see port.TenantRepository.ResolveByIdentifier).
func registerPublicRoutes(r *gin.Engine, cfg RouterConfig) {
	if cfg.PublicHandler == nil {
		return
	}
	pub := r.Group("/api/v1/public")
	pub.GET("/tenants/resolve", cfg.PublicHandler.ResolveTenant) // PUB-1
}

func registerAPIRoutes(r *gin.Engine, cfg RouterConfig) {
	tenantH := cfg.TenantHandler
	deptH := cfg.DepartmentHandler
	membershipH := cfg.MembershipHandler
	deptMemH := cfg.DeptMembershipHandler
	roleLabelH := cfg.RoleLabelHandler
	invitationH := cfg.InvitationHandler
	operatorH := cfg.OperatorHandler
	internalH := cfg.InternalHandler

	// Protected API group — GUCBridge writes the tx-local RLS GUC on every
	// checkout (RLS-6). Order: ProtectedMiddlewares (auth + context) →
	// GUCBridge → RequireJSONContentType → handlers.
	protected := append(
		[]gin.HandlerFunc{RejectAmbiguousIdentityHeaders()},
		gincommon.ProtectedMiddlewares(cfg.GinConfig)...,
	)
	protected = append(protected,
		GUCBridgeMiddleware(),
		RequireJSONContentType(),
	)
	v1 := r.Group("/api/v1", protected...)

	// TRIAL-4 / §16 A53 defense-in-depth: block API access to tenants in
	// terminal-ish lifecycle states (trial_expired/suspended/offboarded)
	// and enforce read-only on cancelled. Applied ONLY to public routes;
	// operator + internal groups below bypass this by design so O-7
	// reassign, TrialReactivated consumer, etc. can restore a tenant.
	activeTenantGate := RequireActiveTenant(cfg.TenantRepo)
	activeMemberGate := RequireActiveMembership(cfg.MembershipRepo)

	// Every tenant-facing route lives under /tenants/:id. The x-tenant-id
	// header is authoritative here (API-2): RequirePathTenantMatch rejects a
	// path tenant that differs from it with 403 before the activity gates or
	// any query run — it never rebinds the tenant (that is the internal-route
	// rule, IAPI-6). TestPublicTenantRoutes_AllRequirePathTenantMatch fails
	// CI for a tenant-facing route registered outside this group.
	tenants := v1.Group("/tenants/:id", RejectSystemPrincipal(), RequirePathTenantMatch(), activeTenantGate, activeMemberGate)
	// Tenant — P-1, P-2
	tenants.GET("", tenantH.Get)
	tenants.PATCH("", tenantH.Patch)
	// Tenant logo — P-36 presign, P-37 confirm (tenant_owner/tenant_admin;
	// plan custom_branding). Optional so a router built without the
	// branding service simply omits the routes.
	if brandingH := cfg.BrandingHandler; brandingH != nil {
		tenants.POST("/branding/logo/presign", brandingH.PresignLogo) // P-36
		tenants.POST("/branding/logo/confirm", brandingH.ConfirmLogo) // P-37
	}

	// Departments (tenant-scoped) — P-3, P-24, P-25
	tenants.GET("/departments", deptH.List)
	tenants.POST("/departments", deptH.Activate)
	tenants.PATCH("/departments/:dept_id", deptH.Patch)

	// Members — P-4, P-5, P-6, P-7, P-8, P-26, P-27, P-28
	tenants.GET("/members", membershipH.List)
	tenants.GET("/members/:user_id", membershipH.Get)
	tenants.POST("/members", invitationH.Invite)                                      // P-6 (invite)
	tenants.PATCH("/members/:user_id", membershipH.Patch)                             // P-7
	tenants.DELETE("/members/:user_id", membershipH.Remove)                           // P-8 (§8.8)
	tenants.POST("/users/:user_id/removal-resolution", membershipH.RemovalResolution) // P-26 (§8.8.3)
	tenants.PUT("/members/:user_id/roles", membershipH.ReconcileRoles)
	tenants.POST("/members/:user_id/reset-mfa", membershipH.ResetMFA) // P-34 (§16 OQ-8/F6)
	tenants.GET("/seat-usage", membershipH.SeatUsage)

	// Dept memberships — P-9, P-10, P-11
	tenants.GET("/departments/:dept_id/members", deptMemH.List)
	tenants.PUT("/departments/:dept_id/members/:user_id", deptMemH.Assign)
	tenants.DELETE("/departments/:dept_id/members/:user_id", deptMemH.Remove)

	// Role labels — P-12, P-13
	tenants.GET("/roles", roleLabelH.List)
	tenants.PATCH("/roles/:role_code", roleLabelH.Patch)

	// Group mappings (P-14, P-15, P-16, P-17, P-29) — retired, moved to
	// Group Mapping Service (GM-1..GM-6, ADR-0007 Wave 2). IDs never reused.

	// Tender ACL (P-21, P-22, P-23) — retired, moved to iam-tender-acl's
	// TAC-1/2/3 (ADR-0007 Wave 3). IDs never reused.

	// Invitations — P-30, P-31
	tenants.GET("/invitations", invitationH.List)
	tenants.DELETE("/invitations/:invitation_id", invitationH.Revoke)

	// Delegations (P-18, P-19, P-20, P-32, P-33) — retired, moved to the
	// standalone Delegation Service's DLG-1..5 (ADR-0008 v2). IDs never
	// reused.

	// Caller-self reads — P-35. /me, not /tenants/:id: the route takes no
	// tenant or user parameter at all, so the caller is identified only by
	// the gateway-injected x-tenant-id/x-user-id and there is nothing for
	// RequirePathTenantMatch to compare (a browser that knew its tenant id
	// would not need this call). RequireActiveTenant applies as on every
	// tenant-facing route (TRIAL-4 / §16 A53). RequireActiveMembership does
	// not: SessionContextService reads the membership status from the
	// cached I-8 projection it already loads — answering "no membership" the
	// way I-8 does (404 member_not_found) and a suspended member with 403 —
	// instead of the gate's extra uncached lookup.
	if cfg.MeHandler != nil {
		me := v1.Group("/me", RejectSystemPrincipal(), activeTenantGate)
		me.GET("/session-context", cfg.MeHandler.SessionContext) // P-35
	}

	// Operator routes — AUTH-6 defense-in-depth (RequireOperatorRole
	// middleware + handler re-check inside each operator handler). O-1/O-2/
	// O-3 (departments) and O-5/O-6 (plans) moved to the Catalog / Admin
	// Config Service (migration-runbook Phase 4, LLD §12 step 4).
	op := v1.Group("/operator", RejectSystemPrincipal(), RequireOperatorRole())
	op.PATCH("/tenants/:id/feature-flags", operatorH.SetFeatureFlags) // O-4
	op.POST("/tenants/:id/reassign-owner", operatorH.ReassignOwner)   // O-7
	// Operator console reads (rev 2.71): O-8 list/search tenants (cross-
	// tenant, sysPool, no path tenant), O-9 read one tenant's flag overrides,
	// O-10 list one tenant's active members (both bind the path tenant).
	if operatorQueryH := cfg.OperatorQueryHandler; operatorQueryH != nil {
		op.GET("/tenants", operatorQueryH.ListTenants)                       // O-8
		op.GET("/tenants/:id/feature-flags", operatorQueryH.GetFeatureFlags) // O-9
		op.GET("/tenants/:id/members", operatorQueryH.ListMembers)           // O-10
	}

	// Internal /api/v1/internal/* routes — mTLS + iam-system role (RLS-5,
	// IAPI-2, AUTH-5). NetworkPolicy + Istio AuthorizationPolicy are the
	// primary defence; RequireInternalCaller is application-layer
	// defence-in-depth. commercial-system (CD-19) is additionally accepted on
	// I-11/I-17/I-18 only — see commercialSystemAllowedRoutes in middleware.go.
	// llm-system (llm-workers, LLD rev 2.69) is accepted on I-8 only — see
	// llmSystemAllowedRoutes.
	// notification-system (Notification router, LLD rev 2.74) is accepted on
	// I-21/I-17/I-9/I-8 only — see notificationSystemAllowedRoutes.
	// ingestion-system (LLM Ingestion Service, LLD rev 2.77) is accepted on
	// I-17 only — see ingestionSystemAllowedRoutes.
	// token-issuer-system (platform-token-issuer, LLD rev 2.79) is accepted on
	// I-17/I-8 only — see tokenIssuerSystemAllowedRoutes.
	internal := v1.Group("/internal", RequireInternalCaller())
	internal.POST("/tenants", internalH.ProvisionTenant)             // I-1
	internal.GET("/users/:id/memberships", internalH.GetMemberships) // I-8 HOT PATH (:id is the user; tenant from ?tenant_id=)
	// I-16 (§16 RP-C3) is cross-tenant at the DB layer (BYPASSRLS sysPool)
	// but the caller still authenticates like every other internal route —
	// gincommon's RequireAuth requires x-tenant-id on every /api/v1 request
	// regardless, so RP's client sends a sentinel uuid.Nil value for it
	// (never read by this handler, which queries sysPool unconditionally).
	internal.GET("/subscription-lapses", internalH.ListSubscriptionLapses) // I-16 (§16 RP-C3)
	// CR-4: pre-signup trial-eligibility gate. No path tenant — the tenant
	// does not exist yet at call time. Sits directly on the /internal group
	// (not tenantScoped) and is never subject to BindPathTenant or the
	// TestInternalTenantRoutes_AllBindPathTenant coverage gate.
	internal.POST("/trial-eligibility", internalH.CheckTrialEligibility) // CR-4

	// Every tenant-scoped internal route lives under this group so the path
	// tenant — not x-tenant-id — is the RLS tenant (BindPathTenant).
	// TestInternalTenantRoutes_AllBindPathTenant fails CI for a
	// /internal/tenants/:id/* route registered outside it.
	tenantScoped := internal.Group("/tenants/:id", BindPathTenant(PathTenantConfig{
		Strict: cfg.StrictTenantPathValidation,
		Logger: cfg.GinConfig.Logger,
	}))
	tenantScoped.PATCH("", internalH.PatchTenantRealm)                      // I-2
	tenantScoped.POST("/members", internalH.AddMember)                      // I-3 (§8.10 accept + JIT add)
	tenantScoped.POST("/dept-memberships", internalH.AssignFromGroups)      // I-10 (§8.5 SAML JIT)
	tenantScoped.PATCH("/members/:user_id", internalH.PatchMemberLifecycle) // I-4
	tenantScoped.DELETE("/members/:user_id", internalH.DeleteMember)        // I-5
	tenantScoped.GET("/locale", internalH.GetLocale)                        // I-9
	tenantScoped.GET("/mfa-freshness", internalH.GetMFAFreshness)           // I-14 (§16 A72)
	tenantScoped.GET("/seat-usage", internalH.GetSeatUsage)                 // I-11
	// I-12 (tender ACL check) retired, moved to iam-tender-acl's TAC-4
	// (ADR-0007 Wave 3). ID never reused.
	tenantScoped.POST("/tenders/:tender_id/assignee-override", internalH.AssigneeOverride) // I-13
	tenantScoped.GET("/members/:user_id/exists", internalH.CheckMemberExists)              // I-15
	tenantScoped.GET("/plan-context", internalH.GetPlanContext)                            // I-17 (CD-13)
	tenantScoped.GET("/plan-change-check", internalH.PlanChangeCheck)                      // I-18 (CD-20)
	// I-19 — Workflow Services' assignee eligibility read (uncached).
	tenantScoped.GET("/members/:user_id/eligibility", internalH.CheckAssigneeEligibility) // I-19
	// I-20 — Tender Service department-name lookup (TND-OM-P3). Mirrors P-3
	// but accepts iam-system so no forwarded user session is required.
	tenantScoped.GET("/departments", internalH.ListDepartments)                 // I-20
	tenantScoped.GET("/owner-contact", internalH.GetOwnerContact)               // I-22 (Gap 2 — Tender export notify)
	tenantScoped.PUT("/automation-principal", internalH.SetAutomationPrincipal) // I-23 (§6.2.3.10 — RP after mintPlatformAutomation)
	// ADR-0009 — list members holding a Catalog role UUID (Notification hand-off §5).
	tenantScoped.GET("/roles/:role_id/members", internalH.ListMembersByRoleID)
	// C-IAM-5 — active member ids by tenant role or department, for the
	// Notification router (Notification hand-off §3). Optional so a router
	// built without the roster service simply omits the route.
	if rosterH := cfg.TenantRosterHandler; rosterH != nil {
		tenantScoped.GET("/members", rosterH.ListMembers) // C-IAM-5
	}
}

// prewarmTenantPathMismatch zero-initialises the mismatch counter for every
// registered /internal/tenants/:id/* route, so the series exist (scrape,
// inventory, dashboards) before the first mismatch.
func prewarmTenantPathMismatch(r *gin.Engine) {
	for _, ri := range r.Routes() {
		if ri.Path == internalTenantRoutePrefix || strings.HasPrefix(ri.Path, internalTenantRoutePrefix+"/") {
			metrics.PrewarmTenantHeaderPathMismatch(ri.Path, ri.Method)
		}
	}
}

// internalTenantRoutePrefix is the BindPathTenant route group's full path.
const internalTenantRoutePrefix = "/api/v1/internal/tenants/:id"
