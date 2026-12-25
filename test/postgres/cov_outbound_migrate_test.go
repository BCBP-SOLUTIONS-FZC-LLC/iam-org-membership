//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/test/dbseed"
)

type covMigrateLogger struct{ lines int }

func (l *covMigrateLogger) Debug(string, map[string]any) { l.lines++ }
func (l *covMigrateLogger) Info(string, map[string]any)  { l.lines++ }
func (l *covMigrateLogger) Warn(string, map[string]any)  { l.lines++ }
func (l *covMigrateLogger) Error(string, map[string]any) { l.lines++ }

// MigrateSchema succeeds on a fresh database and names the failing stage when
// the audit outbox or the domain migrations cannot apply.
func TestCovMigrateSchema_StagesAndDirtyState(t *testing.T) {
	t.Parallel()
	_, raw, _ := setupTestDB(t)
	ctx := context.Background()

	newDB := func(name string) (string, *dbseed.Pool) {
		_, err := raw.Exec(ctx, "CREATE DATABASE "+name)
		require.NoError(t, err)
		u, err := url.Parse(raw.Config().ConnString())
		require.NoError(t, err)
		u.Path = "/" + name
		p, err := dbseed.New(ctx, u.String())
		require.NoError(t, err)
		t.Cleanup(p.Close)
		return u.String(), p
	}
	dsn, _ := newDB("cov_ok")
	log := &covMigrateLogger{}
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, log))
	assert.Positive(t, log.lines, "migration steps are logged")

	dsn, p := newDB("cov_audit")
	_, err := p.Exec(ctx, "CREATE TABLE pending_audit_entries (x int)")
	require.NoError(t, err)
	assert.ErrorContains(t, pgadapter.MigrateSchema(ctx, dsn, nil), "audit outbox schema")

	dsn, p = newDB("cov_domain")
	_, err = p.Exec(ctx, "CREATE TABLE tenants (x int)")
	require.NoError(t, err)
	assert.ErrorContains(t, pgadapter.MigrateSchema(ctx, dsn, nil), "domain migrations")
	assert.ErrorContains(t, pgadapter.MigrateSchema(ctx, dsn, nil), "dirty")
}
