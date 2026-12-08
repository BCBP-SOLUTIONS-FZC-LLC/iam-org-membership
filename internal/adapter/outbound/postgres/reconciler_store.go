package postgres

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ReconcilerStore implements port.ReconcilerStore against the BYPASSRLS
// sysPool. Cross-tenant sweeps (realm-sync, trial hard-delete) live here so
// cmd/reconciler/jobs never issues SQL.
type ReconcilerStore struct {
	pool *pgcommon.Pool
}

var _ port.ReconcilerStore = (*ReconcilerStore)(nil)

func NewReconcilerStore(pool *pgcommon.Pool) *ReconcilerStore {
	return &ReconcilerStore{pool: pool}
}

func (s *ReconcilerStore) ListRealmSyncPending(ctx context.Context, limit int) ([]port.RealmSyncCandidate, error) {
	var out []port.RealmSyncCandidate
	err := withPool(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, local_accounts_enabled FROM tenants
			WHERE realm_sync_pending = true AND deleted_at IS NULL
			ORDER BY local_accounts_enabled ASC
			LIMIT $1`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c port.RealmSyncCandidate
			if err := rows.Scan(&c.TenantID, &c.LocalAccountsEnabled); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *ReconcilerStore) ClearRealmSyncPending(ctx context.Context, tenantID uuid.UUID) error {
	return withPool(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tenants SET realm_sync_pending = false WHERE id = $1`, tenantID)
		return err
	})
}

// ListExpiredTrialTenants returns at most limit IDs of trial_expired tenants
// whose trial_ends_at is older than graceDays. The caller hard-deletes each
// tenant atomically with its TenantMembershipsPurged outbox entry.
func (s *ReconcilerStore) ListExpiredTrialTenants(ctx context.Context, graceDays, limit int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := withPool(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id FROM tenants
			WHERE status = 'trial_expired'
			  AND trial_ends_at < now() - make_interval(days => $1)
			  AND deleted_at IS NULL
			LIMIT $2`, graceDays, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

// BackfillActivateDept bulk-inserts a tenant_departments row for every live
// tenant that does not already have one for departmentID. Uses the sysPool
// (BYPASSRLS) so it operates cross-tenant without per-row GUC switching.
// Returns the count of newly activated rows. Idempotent via the composite
// PRIMARY KEY (tenant_id, department_id) and ON CONFLICT DO NOTHING (Gap 10).
func (s *ReconcilerStore) BackfillActivateDept(ctx context.Context, departmentID uuid.UUID, limit int) (int64, error) {
	var n int64
	err := withPool(ctx, s.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			WITH targets AS (
				SELECT t.id AS tenant_id
				FROM   tenants t
				WHERE  t.deleted_at IS NULL
				  AND  NOT EXISTS (
					SELECT 1
					FROM   tenant_departments td
					WHERE  td.tenant_id     = t.id
					  AND  td.department_id = $1
				  )
				ORDER BY t.id
				LIMIT $2
			),
			inserted AS (
				INSERT INTO tenant_departments (tenant_id, department_id, is_active)
				SELECT tenant_id, $1, true FROM targets
				ON CONFLICT (tenant_id, department_id) DO NOTHING
				RETURNING tenant_id
			)
			SELECT count(*) FROM inserted`, departmentID, limit).Scan(&n)
	})
	return n, err
}

// ListTenantsWithParkedEvents returns tenants whose parked events (CD-50,
// EVT-18) can now be replayed: the tenant row exists, live or soft-deleted.
// Parked events for a tenant that still has no row are left alone; the
// parked_tenant_events_stale gauge reports them.
func (s *ReconcilerStore) ListTenantsWithParkedEvents(ctx context.Context, limit int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := withPool(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT p.tenant_id
			FROM pending_tenant_events p
			JOIN tenants t ON t.id = p.tenant_id
			GROUP BY p.tenant_id
			ORDER BY min(p.parked_at)
			LIMIT $1`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}
