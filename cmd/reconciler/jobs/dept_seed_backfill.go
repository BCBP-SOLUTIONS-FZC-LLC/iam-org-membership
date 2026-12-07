package jobs

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// DeptSeedBackfill activates a set of catalog departments on every existing
// tenant that does not already have them (Gap 10 — TENDER_BD + CONTRACTS).
//
// The department IDs are supplied via jctx.BackfillDeptIDs, resolved from
// the BACKFILL_DEPT_IDS env var in cmd/reconciler/main.go. When the list is
// empty the job exits immediately as a no-op — a CronJob run with no IDs set
// is harmless.
//
// The underlying SQL (ReconcilerStore.BackfillActivateDept) runs on the
// sysPool (BYPASSRLS), so no per-tenant GUC switching is required. Each call
// inserts at most BatchLimit rows and returns the count; the loop continues
// until a batch comes back short (convergence). Re-runs are safe: the INSERT
// uses ON CONFLICT (tenant_id, department_id) DO NOTHING.
func DeptSeedBackfill(ctx context.Context, jctx *Context) (Result, error) {
	if len(jctx.BackfillDeptIDs) == 0 {
		jctx.Logger.Info("dept-seed-backfill: no BACKFILL_DEPT_IDS set — skipping")
		return Result{}, nil
	}
	batchLimit := jctx.BatchLimit
	if batchLimit <= 0 {
		batchLimit = defaultPruneBatchLimit
	}

	var res Result
	for _, deptID := range jctx.BackfillDeptIDs {
		activated, err := backfillOneDept(ctx, jctx, deptID, batchLimit)
		res.Attempted += activated
		res.Succeeded += activated
		if err != nil {
			res.Failed++
			jctx.Logger.Warn("dept-seed-backfill: dept activation failed",
				"dept_id", deptID.String(), "error", err.Error())
			return res, fmt.Errorf("backfill dept %s: %w", deptID, err)
		}
		jctx.Logger.Info("dept-seed-backfill: dept activated",
			"dept_id", deptID.String(), "tenants_activated", activated)
	}
	return res, nil
}

func backfillOneDept(ctx context.Context, jctx *Context, deptID uuid.UUID, batchLimit int) (int, error) {
	total := 0
	for {
		n, err := jctx.Reconciler.BackfillActivateDept(ctx, deptID, batchLimit)
		if err != nil {
			return total, err
		}
		total += int(n)
		if n < int64(batchLimit) {
			break
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
	return total, nil
}
