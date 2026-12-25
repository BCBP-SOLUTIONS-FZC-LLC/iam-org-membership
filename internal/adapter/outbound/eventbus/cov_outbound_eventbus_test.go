package eventbus

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// covNoOpenFS lists files but refuses to open them.
type covNoOpenFS struct{ fstest.MapFS }

func (f covNoOpenFS) Open(name string) (fs.File, error) {
	if name == "schemas/TenantCreated.json" {
		return nil, errors.New("open refused")
	}
	return f.MapFS.Open(name)
}

func (f covNoOpenFS) ReadFile(name string) ([]byte, error) {
	if name == "schemas/TenantCreated.json" {
		return nil, errors.New("open refused")
	}
	return f.MapFS.ReadFile(name)
}

func TestCovRegisteredDefinition_ReadError(t *testing.T) {
	_, err := registeredDefinition(covNoOpenFS{fstest.MapFS{"schemas/TenantCreated.json": {Data: []byte("{}")}}}, "TenantCreated")
	assert.ErrorContains(t, err, "open refused")
}

func TestCovAllSchemaNames_MissingDir(t *testing.T) {
	old := schemasFS
	t.Cleanup(func() { schemasFS = old })
	schemasFS = embed.FS{}
	names, err := AllSchemaNames()
	assert.Error(t, err)
	assert.Nil(t, names)
}

func TestCovValidatingCodec_DuplicateSchemaName(t *testing.T) {
	// "mfa_reset.json" maps to MFAReset; "MFAReset.json" falls back to its stem.
	_, err := newValidatingCodecFromFS(NoopCodec{}, fstest.MapFS{
		"schemas/MFAReset.json":  {Data: []byte(`{"type":"object"}`)},
		"schemas/mfa_reset.json": {Data: []byte(`{"type":"object"}`)},
	})
	assert.ErrorContains(t, err, "register schema")
}

func TestCovEnqueue_CarriesTraceContextAndLogsFailure(t *testing.T) {
	port.SetSpanContextExtractor(func(context.Context) port.SpanContext {
		return port.SpanContext{TraceID: "trace-cov", SpanID: "span-cov"}
	})
	t.Cleanup(func() { port.SetSpanContextExtractor(nil) })
	ev := &domain.DomainEvent{Type: "TenantCreated", TenantID: uuid.New(), Data: map[string]any{"a": "b"}}

	tx := &fakeTx{}
	log := &covErrLogger{}
	p := New("test", NoopCodec{}).WithLogger(log)
	require.NoError(t, p.Enqueue(pgadapter.WithTx(context.Background(), tx), ev))
	var env string
	for _, a := range tx.lastArgs {
		if b, ok := a.(json.RawMessage); ok {
			a = []byte(b)
		}
		env += fmt.Sprintf("%s ", a)
	}
	assert.Contains(t, env, "trace-cov")
	assert.Contains(t, env, "span-cov")

	boom := errors.New("insert failed")
	tx.execFn = func(context.Context, string, ...any) (pgconn.CommandTag, error) { return pgconn.CommandTag{}, boom }
	assert.ErrorIs(t, p.Enqueue(pgadapter.WithTx(context.Background(), tx), ev), boom)
	assert.Equal(t, []string{"outbox.Enqueue failed"}, log.errs)
}

type covErrLogger struct{ errs []string }

func (l *covErrLogger) Debug(string, map[string]any) {}
func (l *covErrLogger) Info(string, map[string]any)  {}
func (l *covErrLogger) Warn(string, map[string]any)  {}
func (l *covErrLogger) Error(m string, _ map[string]any) {
	l.errs = append(l.errs, m)
}
