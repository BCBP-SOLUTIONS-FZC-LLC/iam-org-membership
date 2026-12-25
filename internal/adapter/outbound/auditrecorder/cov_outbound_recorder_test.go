package auditrecorder

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
)

type covTx struct{ pgx.Tx }

// A metadata value that cannot be encoded fails the call before anything is
// written (the nil embedded pgx.Tx would panic if Enqueue were reached).
func TestCovRecord_UnencodableMetadata(t *testing.T) {
	r := newRecorder(t)
	ctx := port.WithTx(context.Background(), covTx{})
	bad := port.AuditEntry{EntryType: port.AuditEntryInvitationCreated, Metadata: map[string]any{"c": make(chan int)}}
	assert.ErrorContains(t, r.Record(ctx, bad), "metadata")
	assert.ErrorContains(t, r.RecordBatch(ctx, []port.AuditEntry{bad}), "metadata")
}
