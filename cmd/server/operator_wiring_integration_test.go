//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	httpadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/inbound/http"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/test/dbseed"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// Composition-root test for the O-8 wiring against real Postgres: the real
// connectSystemPool + newOperatorQueryHandler (what main() calls) behind the
// real router, with SYSTEM_DATABASE_URL unset (app-pool fallback, WARN) and
// set (BYPASSRLS pool, cross-tenant). main() itself is not started: it also
// needs Valkey, AWS and the SQS consumers.

type recLog struct {
	mu    sync.Mutex
	warns []string
}

func (l *recLog) Debug(string, map[string]any) {}
func (l *recLog) Info(string, map[string]any)  {}
func (l *recLog) Error(string, map[string]any) {}
func (l *recLog) Warn(msg string, _ map[string]any) {
	l.mu.Lock()
	l.warns = append(l.warns, msg)
	l.mu.Unlock()
}
func (l *recLog) has(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, w := range l.warns {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

const (
	wiringAppPw      = "apppassword-testonly"
	wiringMigratorPw = "migratorpassword-testonly"
)

// wiringDB starts Postgres, creates the two runtime roles, migrates, grants
// the app role, and seeds two tenants. Returns the app and migrator DSNs and
// the tenant ids.
func wiringDB(t *testing.T) (appDSN, migratorDSN string) {
	t.Helper()
	ctx := context.Background()
	c, err := tcpostgres.Run(ctx, "postgres:19-alpine",
		tcpostgres.WithDatabase("org_membership"), tcpostgres.WithUsername("postgres"), tcpostgres.WithPassword("testpassword"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(60*time.Second)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Terminate(ctx) })
	superDSN, err := c.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	raw, err := dbseed.New(ctx, superDSN)
	require.NoError(t, err)
	t.Cleanup(raw.Close)
	for _, s := range []string{
		fmt.Sprintf(`CREATE ROLE org_membership_app LOGIN PASSWORD '%s' NOBYPASSRLS`, wiringAppPw),
		fmt.Sprintf(`CREATE ROLE org_membership_migrator LOGIN PASSWORD '%s' BYPASSRLS`, wiringMigratorPw),
	} {
		_, err = raw.Exec(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, pgadapter.MigrateSchema(ctx, superDSN, nil))
	for _, s := range []string{
		`GRANT CONNECT ON DATABASE org_membership TO org_membership_app`,
		`GRANT USAGE ON SCHEMA public TO org_membership_app`,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO org_membership_app`,
		`GRANT EXECUTE ON FUNCTION app_tenant_id() TO org_membership_app`,
		`GRANT EXECUTE ON FUNCTION log_rls_violation(text, uuid, text) TO org_membership_app`,
		`GRANT EXECUTE ON FUNCTION rls_check_tenant(uuid, text) TO org_membership_app`,
	} {
		_, err = raw.Exec(ctx, s)
		require.NoError(t, err, s)
	}
	for i := 0; i < 2; i++ {
		id := uuid.New()
		_, err = raw.Exec(ctx, `INSERT INTO tenants (id, slug, name, plan, status, trial_ends_at) VALUES ($1,$2,$2,'starter','trial', now() + interval '30 days')`,
			id, fmt.Sprintf("wiring-%d", i))
		require.NoError(t, err)
	}
	appDSN = strings.Replace(superDSN, "postgres:testpassword@", "org_membership_app:"+wiringAppPw+"@", 1)
	migratorDSN = strings.Replace(superDSN, "postgres:testpassword@", "org_membership_migrator:"+wiringMigratorPw+"@", 1)
	return
}

func wiringRouter(t *testing.T, appDSN string, log *recLog) (http.Handler, bool) {
	t.Helper()
	ctx := context.Background()
	appPool, err := pgcommon.NewPool(ctx, pgcommon.Config{DSN: appDSN, GUCProvider: pgcommon.GUCSetFromContext})
	require.NoError(t, err)
	t.Cleanup(appPool.Close)
	sysPool, separate, err := connectSystemPool(ctx, appDSN, log, nil)
	require.NoError(t, err, "server must start")
	t.Cleanup(sysPool.Close)

	h := newOperatorQueryHandler(sysPool, pgadapter.NewTenantRepository(appPool),
		pgadapter.NewMembershipRepository(appPool), pgadapter.NewTenantRoleRepository(appPool))
	return httpadapter.NewRouter(httpadapter.RouterConfig{
		GinConfig:            gincommon.Config{Domain: "iam", Environment: "test", ServiceName: "iam-org-membership"},
		OperatorQueryHandler: h,
	}).Handler(), separate
}

func wiringO8(t *testing.T, h http.Handler, tenantHeader uuid.UUID) []string {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/operator/tenants", http.NoBody)
	req.Header.Set("x-user-id", uuid.NewString())
	req.Header.Set("x-tenant-roles", "platform_operator")
	req.Header.Set("x-tenant-id", tenantHeader.String())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Items []struct {
			Slug string `json:"slug"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	out := []string{}
	for _, it := range body.Items {
		out = append(out, it.Slug)
	}
	return out
}

func TestOperatorWiring_SystemDatabaseURLUnset_FallsBackToAppPoolWithWarn(t *testing.T) {
	appDSN, _ := wiringDB(t)
	t.Setenv("DATABASE_URL", appDSN)
	t.Setenv("SYSTEM_DATABASE_URL", "")
	log := &recLog{}

	h, separate := wiringRouter(t, appDSN, log)
	assert.False(t, separate)
	assert.True(t, log.has("SYSTEM_DATABASE_URL not set"), "a clear WARN is logged: %v", log.warns)

	// Two tenants exist, but the fallback pool is the app role with no
	// app.tenant_id bound (the system pool has no GUCProvider), so RLS shows
	// it no row at all: O-8 answers 200 with an empty list, whatever the
	// x-tenant-id header says. This is the documented dev behaviour.
	assert.Empty(t, wiringO8(t, h, uuid.Nil))
	assert.Empty(t, wiringO8(t, h, uuid.New()))
}

func TestOperatorWiring_SystemDatabaseURLSet_ListsAcrossTenants(t *testing.T) {
	appDSN, migratorDSN := wiringDB(t)
	t.Setenv("DATABASE_URL", appDSN)
	t.Setenv("SYSTEM_DATABASE_URL", migratorDSN)
	log := &recLog{}

	h, separate := wiringRouter(t, appDSN, log)
	assert.True(t, separate)
	assert.False(t, log.has("SYSTEM_DATABASE_URL not set"), "no fallback warning when the system DSN is set")
	assert.ElementsMatch(t, []string{"wiring-0", "wiring-1"}, wiringO8(t, h, uuid.Nil))
}
