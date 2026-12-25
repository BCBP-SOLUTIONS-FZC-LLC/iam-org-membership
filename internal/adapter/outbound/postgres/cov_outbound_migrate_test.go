package postgres

import (
	"context"
	"testing"

	pgmigrate "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/migrate"
	"github.com/stretchr/testify/assert"
)

func TestCovMigrateSchema_UnreachableDatabaseNamesOutboxStage(t *testing.T) {
	err := MigrateSchema(context.Background(), "postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=1", nil)
	assert.ErrorContains(t, err, "outbox schema")
}

func TestCovExplainMigrationError_NewerDatabase(t *testing.T) {
	err := explainMigrationError("domain migrations", pgmigrate.ErrVersionNotInSource)
	assert.ErrorIs(t, err, pgmigrate.ErrVersionNotInSource)
	assert.ErrorContains(t, err, "newer than this image")
}
