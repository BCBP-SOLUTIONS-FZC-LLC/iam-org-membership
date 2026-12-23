package port

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// TxRunner is the seam services use to run business writes and event
// enqueues atomically (EVT-10, CONS-1..4). The concrete implementation is
// `postgres.TxRunner` which opens a transaction, attaches it to ctx for
// repositories and EventPublisher.Enqueue, and commits both together.
//
// Services depend on this port; they never touch pgx directly. Repositories
// participating in the tx read ctx via `TxFromContext` (through the
// `postgres.withPool` helper) so a write inside RunInTx joins the same tx.
type TxRunner interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// txKey is the context key WithTx/TxFromContext use to carry the active
// pgcommon.Tx. Lives here (not in adapter/outbound/postgres) so outbound adapters
// outside the postgres package — e.g. eventbus.Publisher.Enqueue — can read
// the tx without importing another outbound adapter, which go-arch-lint
// forbids (adapters_outbound components may not depend on each other).
type txKey struct{}

// WithTx stores the active pgcommon.Tx in ctx so repository helpers and
// EventPublisher.Enqueue join the same transaction.
func WithTx(ctx context.Context, tx pgcommon.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// TxFromContext retrieves the active pgcommon.Tx set by WithTx, if any.
func TxFromContext(ctx context.Context) (pgcommon.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(pgcommon.Tx)
	return tx, ok
}
