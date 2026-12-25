package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errCov = errors.New("cov: db failure")

// covRows returns, in order: a query error, a scan error, an iteration error.
func covRowFailures() map[string]func() (pgx.Rows, error) {
	return map[string]func() (pgx.Rows, error){
		"query": func() (pgx.Rows, error) { return nil, errCov },
		"scan": func() (pgx.Rows, error) {
			return &fakeRows{scripted: [][]any{{}}, scanErr: errCov}, nil
		},
		"iterate": func() (pgx.Rows, error) { return &fakeRows{iterErr: errCov}, nil },
	}
}

func TestCovRowReaders_PropagateEveryFailure(t *testing.T) {
	readers := map[string]func(ctx context.Context) error{
		"invitations.ListAll": func(ctx context.Context) error {
			_, err := (&InvitationRepository{}).ListAll(ctx, uuid.New())
			return err
		},
		"membership.ListActiveUserIDs": func(ctx context.Context) error {
			_, err := (&MembershipRepository{}).ListActiveUserIDs(ctx, uuid.New())
			return err
		},
		"membership.ListRoster": func(ctx context.Context) error {
			_, err := (&MembershipRepository{}).ListRoster(ctx, uuid.New())
			return err
		},
		"gauge.RLSViolationCounts": func(ctx context.Context) error {
			m, err := (&GaugeRepository{}).RLSViolationCounts(ctx, time.Hour)
			if err != nil {
				assert.Nil(t, m)
			}
			return err
		},
		"parked.ListForTenant": func(ctx context.Context) error {
			_, err := (&ParkedTenantEventRepository{}).ListForTenant(ctx, uuid.New())
			return err
		},
		"tenants.ListSubscriptionLapses": func(ctx context.Context) error {
			_, err := (&TenantRepository{}).ListSubscriptionLapses(ctx, 1)
			return err
		},
		"tenants.ListTenantsForOperator": func(ctx context.Context) error {
			_, err := (&TenantRepository{}).ListTenantsForOperator(ctx, domain.OperatorTenantListFilter{}, nil, 10)
			return err
		},
		"reconciler.ListTenantsWithParkedEvents": func(ctx context.Context) error {
			_, err := (&ReconcilerStore{}).ListTenantsWithParkedEvents(ctx, 5)
			return err
		},
	}
	for name, read := range readers {
		for kind, rows := range covRowFailures() {
			tx := &fakeTx{queryFn: func(context.Context, string, ...any) (pgx.Rows, error) { return rows() }}
			assert.ErrorIs(t, read(injectTx(context.Background(), tx)), errCov, "%s: %s error", name, kind)
		}
	}
}

func TestCovInvitationListAll_ReturnsRows(t *testing.T) {
	tenant := uuid.New()
	tx := &fakeTx{queryFn: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
		assert.NotContains(t, sql, "status = 'pending'", "include_terminal lists every status")
		return &fakeRows{scripted: [][]any{inviteRow(tenant, "a@b.c", "revoked", 1), inviteRow(tenant, "d@e.f", "pending", 1)}}, nil
	}}
	got, err := (&InvitationRepository{}).ListAll(injectTx(context.Background(), tx), tenant)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, domain.InvitationStatus("revoked"), got[0].Status)
}

func TestCovExecWrites_PropagateErrors(t *testing.T) {
	tx := &fakeTx{
		execFn:     func(context.Context, string, ...any) (pgconn.CommandTag, error) { return pgconn.CommandTag{}, errCov },
		queryRowFn: func(context.Context, string, ...any) pgx.Row { return &fakeRow{err: errCov} },
	}
	ctx := injectTx(context.Background(), tx)
	id := uuid.New()

	_, err := (&InvitationRepository{}).EraseRevokedPII(ctx, time.Now(), 10)
	assert.ErrorIs(t, err, errCov)
	assert.ErrorIs(t, (&InvitationRepository{}).ErasePII(ctx, uuid.Nil, id), errCov)
	_, err = (&ParkedTenantEventRepository{}).Claim(ctx, id)
	assert.ErrorIs(t, err, errCov)
	assert.ErrorIs(t, (&TrialSignupLedgerRepository{}).ClaimEmailHash(ctx, "h", id), errCov)
	assert.ErrorIs(t, (&TenantRepository{}).SetAutomationPrincipalID(ctx, id, id), errCov)
	_, err = (&TenantRepository{}).SetLogoKey(ctx, id, "k")
	assert.ErrorIs(t, err, errCov)
	_, err = (&TenantRepository{}).ResolveByIdentifier(ctx, "slug")
	assert.ErrorIs(t, err, errCov)
}

func TestCovSetAutomationPrincipalID_RowsAffected(t *testing.T) {
	tag := pgconn.NewCommandTag("UPDATE 1")
	tx := &fakeTx{execFn: func(context.Context, string, ...any) (pgconn.CommandTag, error) { return tag, nil }}
	ctx := injectTx(context.Background(), tx)
	require.NoError(t, (&TenantRepository{}).SetAutomationPrincipalID(ctx, uuid.New(), uuid.New()))
	tag = pgconn.NewCommandTag("UPDATE 0")
	assert.ErrorIs(t, (&TenantRepository{}).SetAutomationPrincipalID(ctx, uuid.New(), uuid.New()), domain.ErrTenantNotFound)
}

func TestCovSetRealmFields_DuplicateRealmIsConflict(t *testing.T) {
	tx := &fakeTx{execFn: func(context.Context, string, ...any) (pgconn.CommandTag, error) {
		return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505"}
	}}
	err := (&TenantRepository{}).SetRealmFields(injectTx(context.Background(), tx), uuid.New(), "r", domain.RealmShared, "s", 1)
	assert.ErrorIs(t, err, domain.ErrConflict)
}

func TestCovTenantUpdate_ResidencyModeIsBound(t *testing.T) {
	var sql string
	tx := &fakeTx{queryRowFn: func(_ context.Context, q string, _ ...any) pgx.Row {
		sql = q
		return &fakeRow{err: errCov}
	}}
	mode := domain.ResidencyMode("cov")
	_, err := (&TenantRepository{}).Update(injectTx(context.Background(), tx), uuid.New(), &domain.TenantPatch{ResidencyMode: &mode})
	assert.ErrorIs(t, err, errCov)
	assert.Contains(t, sql, "residency_mode = $")
}

func TestCovTenantInsert_UnencodableFeatureFlags(t *testing.T) {
	_, created, err := (&TenantRepository{}).Insert(context.Background(),
		&domain.Tenant{FeatureFlags: map[string]any{"c": make(chan int)}})
	assert.ErrorContains(t, err, "marshal feature_flags")
	assert.False(t, created)
}

func TestCovListTenantsForOperator_LimitDefaultsTo50(t *testing.T) {
	for _, in := range []int{0, 101} {
		var args []any
		tx := &fakeTx{queryFn: func(_ context.Context, _ string, a ...any) (pgx.Rows, error) {
			args = a
			return &fakeRows{}, nil
		}}
		_, err := (&TenantRepository{}).ListTenantsForOperator(injectTx(context.Background(), tx), domain.OperatorTenantListFilter{}, nil, in)
		require.NoError(t, err)
		assert.Equal(t, []any{51}, args)
	}
}

func TestCovListByUsers_EmptyBatchSkipsDB(t *testing.T) {
	// Nil pool and no tx: any database access would panic.
	d, err := (&DeptMembershipRepository{}).ListByUsers(context.Background(), uuid.New(), nil)
	require.NoError(t, err)
	assert.Empty(t, d)
	r, err := (&TenantRoleRepository{}).ListByUsers(context.Background(), uuid.New(), nil)
	require.NoError(t, err)
	assert.Empty(t, r)
}

func TestCovMembershipInsert_WinnerReadFails(t *testing.T) {
	n := 0
	tx := &fakeTx{queryRowFn: func(context.Context, string, ...any) pgx.Row {
		n++
		if n < 3 {
			return &fakeRow{err: pgx.ErrNoRows}
		}
		return &fakeRow{err: errCov}
	}}
	_, err := (&MembershipRepository{}).Insert(injectTx(context.Background(), tx),
		&domain.TenantMembership{TenantID: uuid.New(), UserID: uuid.New()})
	assert.ErrorIs(t, err, errCov)
}

func TestCovListRoster_MalformedIDs(t *testing.T) {
	user, role, dept := uuid.New(), uuid.New(), uuid.New()
	roster := func(row []any) ([]domain.RosterMember, error) {
		tx := &fakeTx{queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
			return &fakeRows{scripted: [][]any{row}}, nil
		}}
		return (&MembershipRepository{}).ListRoster(injectTx(context.Background(), tx), uuid.New())
	}
	got, err := roster([]any{user, []string{"nope", role.String()}, []string{dept.String()}})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []uuid.UUID{role}, got[0].Roles, "a malformed role id is skipped")

	_, err = roster([]any{user, []string{}, []string{"nope"}})
	assert.Error(t, err, "a malformed department id fails the read")
}

func TestCovTxFromContext(t *testing.T) {
	_, ok := TxFromContext(context.Background())
	assert.False(t, ok)
	tx := &fakeTx{}
	got, ok := TxFromContext(injectTx(context.Background(), tx))
	assert.True(t, ok)
	assert.Same(t, tx, got)
}

func TestCovBackfillActivateDept_ReturnsInsertedCount(t *testing.T) {
	dept := uuid.New()
	tx := &fakeTx{queryRowFn: func(_ context.Context, _ string, args ...any) pgx.Row {
		assert.Equal(t, []any{dept, 25}, args)
		return &fakeRow{values: []any{int64(3)}}
	}}
	n, err := (&ReconcilerStore{}).BackfillActivateDept(injectTx(context.Background(), tx), dept, 25)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
}

func TestCovAuthz_SkipsMalformedRoleID(t *testing.T) {
	role := uuid.New()
	row := authzSingleRow([]byte(`{}`), []byte(`["bad","`+role.String()+`"]`), []byte(`[]`))
	tx := &fakeTx{queryRowFn: func(context.Context, string, ...any) pgx.Row { return &fakeRow{values: row} }}
	got, err := (&AuthZRepository{}).FindMembershipProjection(injectTx(context.Background(), tx), uuid.New(), uuid.New())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, []uuid.UUID{role}, got.RoleIDs)
}
