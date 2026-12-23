package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
)

type InvitationRepository struct {
	pool *pgcommon.Pool
}

var _ port.InvitationRepository = (*InvitationRepository)(nil)

func NewInvitationRepository(pool *pgcommon.Pool) *InvitationRepository {
	return &InvitationRepository{pool: pool}
}

const inviteCols = `id, tenant_id, email, full_name, initial_tenant_roles, initial_dept_mappings,
	invited_by, keycloak_user_id, status, expires_at, accepted_at, kc_cleanup_pending,
	record_version, created_at, updated_at`

func scanInvitation(row pgcommon.Row) (*domain.PendingInvitation, error) {
	var inv domain.PendingInvitation
	var rolesArr []string
	var deptMappingsJSON []byte
	var status string
	if err := row.Scan(&inv.ID, &inv.TenantID, &inv.Email, &inv.FullName,
		&rolesArr, &deptMappingsJSON,
		&inv.InvitedBy, &inv.KeycloakUserID, &status, &inv.ExpiresAt, &inv.AcceptedAt,
		&inv.KCCleanupPending, &inv.RecordVersion, &inv.CreatedAt, &inv.UpdatedAt); err != nil {
		return nil, err
	}
	inv.Status = domain.InvitationStatus(status)
	inv.InitialTenantRoles = make([]uuid.UUID, len(rolesArr))
	for i, r := range rolesArr {
		id, _ := uuid.Parse(r)
		inv.InitialTenantRoles[i] = id
	}
	if len(deptMappingsJSON) > 0 && string(deptMappingsJSON) != "null" {
		if err := json.Unmarshal(deptMappingsJSON, &inv.InitialDeptMappings); err != nil {
			return nil, err
		}
	}
	if inv.InitialDeptMappings == nil {
		inv.InitialDeptMappings = []domain.InvitationDeptMapping{}
	}
	return &inv, nil
}

func (r *InvitationRepository) List(ctx context.Context, tenantID uuid.UUID) ([]domain.PendingInvitation, error) {
	var out []domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE tenant_id = $1 AND status = 'pending' ORDER BY created_at DESC`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			inv, err := scanInvitation(rows)
			if err != nil {
				return err
			}
			out = append(out, *inv)
		}
		return rows.Err()
	})
	return out, err
}

// ListAll is P-30 with ?include_terminal=true: every status, newest first.
func (r *InvitationRepository) ListAll(ctx context.Context, tenantID uuid.UUID) ([]domain.PendingInvitation, error) {
	var out []domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE tenant_id = $1 ORDER BY created_at DESC`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			inv, err := scanInvitation(rows)
			if err != nil {
				return err
			}
			out = append(out, *inv)
		}
		return rows.Err()
	})
	return out, err
}

func (r *InvitationRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.PendingInvitation, error) {
	var out *domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		inv, err := scanInvitation(tx.QueryRow(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				return nil
			}
			return err
		}
		out = inv
		return nil
	})
	return out, err
}

func (r *InvitationRepository) FindByID(ctx context.Context, tenantID, id uuid.UUID) (*domain.PendingInvitation, error) {
	var out *domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		row := tx.QueryRow(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE tenant_id = $1 AND id = $2`, tenantID, id)
		inv, err := scanInvitation(row)
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				return domain.NewError(domain.ErrInvitationNotFound, "invitation not found")
			}
			return err
		}
		out = inv
		return nil
	})
	return out, err
}

func (r *InvitationRepository) FindPendingByEmail(ctx context.Context, tenantID uuid.UUID, email string) (*domain.PendingInvitation, error) {
	var out *domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		// email is citext (case-insensitive collation) — plain `=` already
		// resolves a REGISTER webhook whose email casing differs from the
		// invite (PI-4 acceptance vs plain-add branch discriminator), and
		// matches uq_pi_pending's index on the raw column. A LOWER()-wrapped
		// comparison here would still be correct but would not use that
		// partial unique index, forcing a full scan instead of a point
		// lookup.
		row := tx.QueryRow(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE tenant_id = $1 AND email = $2 AND status = 'pending'`, tenantID, email)
		inv, err := scanInvitation(row)
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				return nil // no active invitation is OK — caller checks
			}
			return err
		}
		out = inv
		return nil
	})
	return out, err
}

func (r *InvitationRepository) FindPendingByKeycloakUser(ctx context.Context, tenantID, keycloakUserID uuid.UUID) (*domain.PendingInvitation, error) {
	var out *domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		row := tx.QueryRow(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE tenant_id = $1 AND keycloak_user_id = $2 AND status = 'pending'`, tenantID, keycloakUserID)
		inv, err := scanInvitation(row)
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				return nil
			}
			return err
		}
		out = inv
		return nil
	})
	return out, err
}

func (r *InvitationRepository) Insert(ctx context.Context, inv *domain.PendingInvitation) (*domain.PendingInvitation, error) {
	if inv.ID == uuid.Nil {
		inv.ID = uuid.New()
	}
	if inv.Status == "" {
		inv.Status = domain.InvitePending
	}
	rolesArr := make([]string, len(inv.InitialTenantRoles))
	for i, r := range inv.InitialTenantRoles {
		rolesArr[i] = r.String()
	}
	deptMappingsJSON, err := json.Marshal(inv.InitialDeptMappings)
	if err != nil {
		return nil, err
	}
	if len(inv.InitialDeptMappings) == 0 {
		deptMappingsJSON = []byte(`[]`)
	}

	var out *domain.PendingInvitation
	err = withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		row := tx.QueryRow(ctx, `
			INSERT INTO pending_invitations (id, tenant_id, email, full_name,
				initial_tenant_roles, initial_dept_mappings,
				invited_by, keycloak_user_id, status, expires_at, kc_cleanup_pending)
			VALUES ($1, $2, $3, $4, $5::uuid[], $6::jsonb, $7, $8, $9, $10, false)
			RETURNING `+inviteCols,
			inv.ID, inv.TenantID, inv.Email, inv.FullName,
			rolesArr, string(deptMappingsJSON),
			inv.InvitedBy, inv.KeycloakUserID, string(inv.Status), inv.ExpiresAt)
		created, err := scanInvitation(row)
		if err != nil {
			// unique_violation on the email index → invitation_already_exists (409).
			// pgcommon.IsUniqueViolation is the pgcommon-approved helper for 23505
			// detection — avoids importing pgconn directly for a check the library
			// already provides (same pattern as tenant_repository.go:202).
			if pgcommon.IsUniqueViolation(err) {
				return domain.NewError(domain.ErrInvitationAlreadyExists,
					"invitation already exists for this email")
			}
			return err
		}
		out = created
		return nil
	})
	return out, err
}

func (r *InvitationRepository) SetKeycloakUserID(ctx context.Context, tenantID, id uuid.UUID, keycloakUserID uuid.UUID, expectedVersion int64) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE pending_invitations SET keycloak_user_id = $3
			WHERE tenant_id = $1 AND id = $2 AND record_version = $4`,
			tenantID, id, keycloakUserID, expectedVersion)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var v int64
			probe := tx.QueryRow(ctx, `SELECT record_version FROM pending_invitations WHERE tenant_id = $1 AND id = $2`, tenantID, id)
			if perr := probe.Scan(&v); perr != nil {
				if errors.Is(perr, pgcommon.ErrNoRows) {
					return domain.NewError(domain.ErrInvitationNotFound, "invitation not found")
				}
				return perr
			}
			return domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
				WithDetails(map[string]any{"record_version": v})
		}
		return nil
	})
}

func (r *InvitationRepository) SetStatus(ctx context.Context, tenantID, id uuid.UUID, status domain.InvitationStatus, expectedVersion int64) (*domain.PendingInvitation, error) {
	var out *domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		acceptedAtClause := ""
		if status == domain.InviteAccepted {
			acceptedAtClause = ", accepted_at = now()"
		}
		row := tx.QueryRow(ctx, `
			UPDATE pending_invitations SET status = $3`+acceptedAtClause+`
			WHERE tenant_id = $1 AND id = $2 AND record_version = $4 AND status = 'pending'
			RETURNING `+inviteCols,
			tenantID, id, string(status), expectedVersion)
		inv, err := scanInvitation(row)
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				var v int64
				var s string
				probe := tx.QueryRow(ctx, `SELECT record_version, status FROM pending_invitations WHERE tenant_id = $1 AND id = $2`, tenantID, id)
				if perr := probe.Scan(&v, &s); perr != nil {
					if errors.Is(perr, pgcommon.ErrNoRows) {
						return domain.NewError(domain.ErrInvitationNotFound, "invitation not found")
					}
					return perr
				}
				// Terminal state (revoked/accepted/expired) — treat as not found per LLD P-31.
				if s != "pending" {
					return domain.NewError(domain.ErrInvitationNotFound, "invitation not found")
				}
				return domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
					WithDetails(map[string]any{"record_version": v})
			}
			return err
		}
		out = inv
		return nil
	})
	return out, err
}

func (r *InvitationRepository) SetKCCleanupPending(ctx context.Context, tenantID, id uuid.UUID, pending bool, expectedVersion int64) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE pending_invitations SET kc_cleanup_pending = $3
			WHERE tenant_id = $1 AND id = $2 AND record_version = $4`,
			tenantID, id, pending, expectedVersion)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var v int64
			probe := tx.QueryRow(ctx, `SELECT record_version FROM pending_invitations WHERE tenant_id = $1 AND id = $2`, tenantID, id)
			if perr := probe.Scan(&v); perr != nil {
				if errors.Is(perr, pgcommon.ErrNoRows) {
					return domain.NewError(domain.ErrInvitationNotFound, "invitation not found")
				}
				return perr
			}
			return domain.NewError(domain.ErrOptimisticLockConflict, "record version conflict").
				WithDetails(map[string]any{"record_version": v})
		}
		return nil
	})
}

func (r *InvitationRepository) CountPending(ctx context.Context, tenantID uuid.UUID) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM pending_invitations WHERE tenant_id = $1 AND status = 'pending' AND expires_at > now()`, tenantID).Scan(&n)
	})
	return n, err
}

func (r *InvitationRepository) ListExpiring(ctx context.Context, before time.Time, limit int) ([]domain.PendingInvitation, error) {
	var out []domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE status = 'pending' AND expires_at < $1 LIMIT `+itoa(limit), before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			inv, err := scanInvitation(rows)
			if err != nil {
				return err
			}
			out = append(out, *inv)
		}
		return rows.Err()
	})
	return out, err
}

func (r *InvitationRepository) ListPendingKCCleanup(ctx context.Context, limit int) ([]domain.PendingInvitation, error) {
	var out []domain.PendingInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+inviteCols+` FROM pending_invitations WHERE kc_cleanup_pending = true LIMIT `+itoa(limit))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			inv, err := scanInvitation(rows)
			if err != nil {
				return err
			}
			out = append(out, *inv)
		}
		return rows.Err()
	})
	return out, err
}

// MostRecentCreatedAt returns the created_at of the most recent invitation
// for (tenant_id, email) regardless of status — PI-11 cooldown check.
func (r *InvitationRepository) MostRecentCreatedAt(ctx context.Context, tenantID uuid.UUID, email string) (time.Time, error) {
	var t time.Time
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		row := tx.QueryRow(ctx,
			`SELECT created_at FROM pending_invitations
			 WHERE tenant_id = $1 AND email = $2
			 ORDER BY created_at DESC LIMIT 1`,
			tenantID, email)
		return row.Scan(&t)
	})
	if errors.Is(err, pgcommon.ErrNoRows) {
		return time.Time{}, nil
	}
	return t, err
}

// CountCreatedInWindow returns the count of invitations created for the
// tenant since `since` — PI-12 per-tenant hourly rate check.
func (r *InvitationRepository) CountCreatedInWindow(ctx context.Context, tenantID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT COUNT(*) FROM pending_invitations
			 WHERE tenant_id = $1 AND created_at >= $2`,
			tenantID, since).Scan(&n)
	})
	return n, err
}

// CountCreatedInWindowByActor returns the count of invitations created by a
// specific actor for the tenant since `since` — SECURITY-5 per-actor hourly
// rate check. Counts every status — revoked/expired/accepted invitations within
// the window still consumed a slot in the originating hour. pending_invitations
// has no deleted_at column: rows are hard-deleted, so a removed row simply
// drops out of the count.
func (r *InvitationRepository) CountCreatedInWindowByActor(ctx context.Context, tenantID, actorID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT COUNT(*) FROM pending_invitations
			 WHERE tenant_id = $1 AND invited_by = $2 AND created_at >= $3`,
			tenantID, actorID, since).Scan(&n)
	})
	return n, err
}

func (r *InvitationRepository) ExpireOverdue(ctx context.Context, limit int) ([]domain.ExpiredInvitation, error) {
	var out []domain.ExpiredInvitation
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		out = nil
		// SECURITY-8: erase PII (email, full_name) atomically with the status
		// flip so expired invitations never retain PII beyond the expiry event.
		// The outer status re-check matters under READ COMMITTED: only the
		// outer quals are re-evaluated after waiting on a row lock, so without
		// it a revoke or accept committing mid-sweep would be overwritten and
		// audited as invitation.expired. SKIP LOCKED leaves rows another
		// transaction holds to the next sweep.
		rows, err := tx.Query(ctx, `
			UPDATE pending_invitations
			SET status = 'expired', kc_cleanup_pending = true,
			    email = '', full_name = 'redacted'
			WHERE id IN (
				SELECT id FROM pending_invitations
				WHERE status = 'pending' AND expires_at < now()
				ORDER BY expires_at
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)
			  AND status = 'pending'
			RETURNING id, tenant_id, expires_at`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e domain.ExpiredInvitation
			if err := rows.Scan(&e.ID, &e.TenantID, &e.ExpiresAt); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// EraseRevokedPII is the deferred SECURITY-8 erase for revoked invitations
// (see port doc): revoked rows created before createdBefore that still hold
// an email are scrubbed, oldest first, bounded by limit.
func (r *InvitationRepository) EraseRevokedPII(ctx context.Context, createdBefore time.Time, limit int) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE pending_invitations
			SET email = '', full_name = 'redacted'
			WHERE id IN (
				SELECT id FROM pending_invitations
				WHERE status = 'revoked' AND email <> '' AND created_at < $1
				ORDER BY created_at
				LIMIT $2
			)`, createdBefore, limit)
		if err != nil {
			return err
		}
		n = int(tag.RowsAffected())
		return nil
	})
	return n, err
}

func (r *InvitationRepository) ClearKCCleanupPendingByID(ctx context.Context, id uuid.UUID) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE pending_invitations SET kc_cleanup_pending = false WHERE id = $1`, id)
		return err
	})
}

// ErasePII overwrites the PII columns on a terminal invitation row (SECURITY-8).
// When tenantID is non-nil the WHERE clause is narrowed by tenant_id so the
// tenant-scoped RLS pool can execute it; cross-tenant callers (reconciler sysPool)
// pass uuid.Nil and the match is on id alone (BYPASSRLS).
func (r *InvitationRepository) ErasePII(ctx context.Context, tenantID, id uuid.UUID) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		if tenantID == uuid.Nil {
			_, err := tx.Exec(ctx,
				`UPDATE pending_invitations SET email = '', full_name = 'redacted' WHERE id = $1`,
				id)
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE pending_invitations SET email = '', full_name = 'redacted'
			 WHERE id = $1 AND tenant_id = $2`,
			id, tenantID)
		return err
	})
}
