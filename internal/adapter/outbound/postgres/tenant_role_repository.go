package postgres

import (
	"context"
	"errors"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
)

// TenantRoleRepository owns elevated grants (ADR-0009: role_code → role_id uuid).
type TenantRoleRepository struct {
	pool *pgcommon.Pool
}

var _ port.TenantRoleRepository = (*TenantRoleRepository)(nil)

func NewTenantRoleRepository(pool *pgcommon.Pool) *TenantRoleRepository {
	return &TenantRoleRepository{pool: pool}
}

const tenantRoleCols = `id, tenant_id, user_id, tenant_membership_id, role_id, granted_by, record_version, created_at, updated_at, deleted_at`

func scanTenantRole(row pgcommon.Row) (*domain.TenantRole, error) {
	var r domain.TenantRole
	if err := row.Scan(&r.ID, &r.TenantID, &r.UserID, &r.TenantMembershipID, &r.RoleID, &r.GrantedBy, &r.RecordVersion, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *TenantRoleRepository) ListByUser(ctx context.Context, tenantID, userID uuid.UUID) ([]domain.TenantRole, error) {
	return r.listWhere(ctx, `WHERE tenant_id = $1 AND user_id = $2 AND deleted_at IS NULL`, tenantID, userID)
}

// ListByUsers fetches elevated roles for a batch of users in one round
// trip, eliminating the N+1 pattern in P-4 (MembershipService.List).
func (r *TenantRoleRepository) ListByUsers(ctx context.Context, tenantID uuid.UUID, userIDs []uuid.UUID) ([]domain.TenantRole, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	// BUG-4: ids bound as text[] (uuidStrings) and cast — pgx cannot encode
	// a []uuid.UUID in PgBouncer simple-protocol mode.
	return r.listWhere(ctx, `WHERE tenant_id = $1 AND user_id = ANY($2::uuid[]) AND deleted_at IS NULL`, tenantID, uuidStrings(userIDs))
}

// ListByRoleID returns all users holding the given role UUID (ADR-0009).
func (r *TenantRoleRepository) ListByRoleID(ctx context.Context, tenantID, roleID uuid.UUID) ([]domain.TenantRole, error) {
	return r.listWhere(ctx, `WHERE tenant_id = $1 AND role_id = $2 AND deleted_at IS NULL`, tenantID, roleID)
}

func (r *TenantRoleRepository) listWhere(ctx context.Context, whereClause string, args ...any) ([]domain.TenantRole, error) {
	var out []domain.TenantRole
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+tenantRoleCols+` FROM tenant_roles `+whereClause+` ORDER BY role_id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			tr, err := scanTenantRole(rows)
			if err != nil {
				return err
			}
			out = append(out, *tr)
		}
		return rows.Err()
	})
	return out, err
}

// CountActiveOwners is the hot-path TM-8 guard query.
// ownerRoleID is the Catalog UUID for "tenant_owner" (resolved from om:roles cache).
func (r *TenantRoleRepository) CountActiveOwners(ctx context.Context, tenantID, ownerRoleID uuid.UUID) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT count(*) FROM tenant_roles
			WHERE tenant_id = $1 AND role_id = $2 AND deleted_at IS NULL`, tenantID, ownerRoleID).Scan(&n)
	})
	return n, err
}

// CountActiveOwnersActive is the suspend-path TM-8 guard query.
// Joins tenant_memberships to exclude suspended owners from the count.
func (r *TenantRoleRepository) CountActiveOwnersActive(ctx context.Context, tenantID, ownerRoleID uuid.UUID) (int, error) {
	var n int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT count(*)
			FROM   tenant_roles tr
			WHERE  tr.tenant_id = $1
			  AND  tr.role_id   = $2
			  AND  tr.deleted_at IS NULL
			  AND  EXISTS (
			           SELECT 1
			           FROM   tenant_memberships tm
			           WHERE  tm.tenant_id  = tr.tenant_id
			             AND  tm.user_id    = tr.user_id
			             AND  tm.status     = 'active'
			             AND  tm.deleted_at IS NULL
			       )`, tenantID, ownerRoleID).Scan(&n)
	})
	return n, err
}

func (r *TenantRoleRepository) Grant(ctx context.Context, tr *domain.TenantRole) (*domain.TenantRole, error) {
	if tr.ID == uuid.Nil {
		tr.ID = uuid.New()
	}
	var out *domain.TenantRole
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		// ON CONFLICT DO NOTHING for idempotent role grants (uq_tenant_roles_user_role
		// partial index on (tenant_id, user_id, role_id) WHERE deleted_at IS NULL).
		row := tx.QueryRow(ctx, `
			INSERT INTO tenant_roles (id, tenant_id, user_id, tenant_membership_id, role_id, granted_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id, user_id, role_id) WHERE deleted_at IS NULL
			DO NOTHING
			RETURNING `+tenantRoleCols,
			tr.ID, tr.TenantID, tr.UserID, tr.TenantMembershipID, tr.RoleID, tr.GrantedBy)
		created, err := scanTenantRole(row)
		if err != nil && !errors.Is(err, pgcommon.ErrNoRows) {
			return err
		}
		if created != nil {
			out = created
			return nil
		}
		// Idempotent path — role already granted; return existing row.
		winner := tx.QueryRow(ctx, `
			SELECT `+tenantRoleCols+` FROM tenant_roles
			WHERE tenant_id = $1 AND user_id = $2 AND role_id = $3 AND deleted_at IS NULL`,
			tr.TenantID, tr.UserID, tr.RoleID)
		final, ferr := scanTenantRole(winner)
		if ferr != nil {
			return ferr
		}
		out = final
		return nil
	})
	return out, err
}

func (r *TenantRoleRepository) Revoke(ctx context.Context, tenantID, userID, roleID uuid.UUID) (*domain.TenantRole, error) {
	var out *domain.TenantRole
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		row := tx.QueryRow(ctx, `
			UPDATE tenant_roles SET deleted_at = now()
			WHERE tenant_id = $1 AND user_id = $2 AND role_id = $3 AND deleted_at IS NULL
			RETURNING `+tenantRoleCols,
			tenantID, userID, roleID)
		tr, err := scanTenantRole(row)
		if err != nil {
			if errors.Is(err, pgcommon.ErrNoRows) {
				return domain.NewError(domain.ErrMemberNotFound, "role grant not found")
			}
			return err
		}
		out = tr
		return nil
	})
	return out, err
}

func (r *TenantRoleRepository) SoftDeleteAllForUser(ctx context.Context, tenantID, userID uuid.UUID) ([]domain.TenantRole, error) {
	var out []domain.TenantRole
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE tenant_roles SET deleted_at = now()
			WHERE tenant_id = $1 AND user_id = $2 AND deleted_at IS NULL
			RETURNING `+tenantRoleCols,
			tenantID, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			tr, err := scanTenantRole(rows)
			if err != nil {
				return err
			}
			out = append(out, *tr)
		}
		return rows.Err()
	})
	return out, err
}
