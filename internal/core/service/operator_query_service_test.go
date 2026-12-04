package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── stubs (prefix "oq") ────────────────────────────────────────────────

type oqReader struct {
	gotFilter domain.OperatorTenantListFilter
	gotLimit  int
	page      *domain.OperatorTenantListPage
	err       error
}

func (r *oqReader) ListTenantsForOperator(_ context.Context, f domain.OperatorTenantListFilter, _ *domain.OperatorTenantListCursor, limit int) (*domain.OperatorTenantListPage, error) {
	r.gotFilter, r.gotLimit = f, limit
	return r.page, r.err
}

type oqTenants struct {
	port.TenantRepositoryNoop
	tenant *domain.Tenant
	err    error
}

func (r *oqTenants) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	return r.tenant, r.err
}

// oqMembers serves a fixed ordered list in keyset pages of the requested size.
type oqMembers struct {
	rows  []domain.TenantMembership
	err   error
	calls int
}

func (m *oqMembers) List(_ context.Context, _ uuid.UUID, cur *domain.MembershipListCursor, limit int) (*domain.MembershipListPage, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	start := 0
	if cur != nil {
		for i, r := range m.rows {
			if r.ID == cur.ID {
				start = i + 1
			}
		}
	}
	end := start + limit
	page := &domain.MembershipListPage{}
	if end < len(m.rows) {
		last := m.rows[end-1]
		page.NextCursor = &domain.MembershipListCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	} else {
		end = len(m.rows)
	}
	for _, r := range m.rows[start:end] {
		page.Items = append(page.Items, domain.MembershipListItem{Membership: r})
	}
	return page, nil
}
func (m *oqMembers) FindByUserID(context.Context, uuid.UUID, uuid.UUID) (*domain.TenantMembership, error) {
	return nil, nil
}
func (m *oqMembers) Insert(context.Context, *domain.TenantMembership) (*domain.TenantMembership, error) {
	return nil, nil
}
func (m *oqMembers) SetStatus(context.Context, uuid.UUID, uuid.UUID, domain.MembershipStatus, int64) (*domain.TenantMembership, error) {
	return nil, nil
}
func (m *oqMembers) SoftDelete(context.Context, uuid.UUID, uuid.UUID, int64) error { return nil }
func (m *oqMembers) CountActive(context.Context, uuid.UUID) (int, error)           { return 0, nil }
func (m *oqMembers) ListActiveUserIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

type oqRoles struct {
	port.TenantRoleRepository
	granted []domain.TenantRole
	err     error
}

func (r *oqRoles) ListByUsers(context.Context, uuid.UUID, []uuid.UUID) ([]domain.TenantRole, error) {
	return r.granted, r.err
}

func oqRows(statuses ...domain.MembershipStatus) []domain.TenantMembership {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]domain.TenantMembership, len(statuses))
	for i, s := range statuses {
		out[i] = domain.TenantMembership{
			ID: uuid.New(), UserID: uuid.New(), Status: s, CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}
	}
	return out
}

func oqSvc(r *oqReader, t *oqTenants, m *oqMembers, ro *oqRoles) *OperatorQueryService {
	return NewOperatorQueryService(r, t, m, ro)
}

// ── O-8 ────────────────────────────────────────────────────────────────

func TestOperatorQuery_ListTenants_PassesFilterAndTrimsQuery(t *testing.T) {
	r := &oqReader{page: &domain.OperatorTenantListPage{}}
	s := oqSvc(r, nil, nil, nil)
	_, err := s.ListTenants(context.Background(), domain.OperatorTenantListFilter{
		Status: domain.StatusActive, Plan: "pro", OwnerlessOnly: true, Query: "  acme ",
	}, nil, 25)
	require.NoError(t, err)
	assert.Equal(t, "acme", r.gotFilter.Query)
	assert.Equal(t, domain.StatusActive, r.gotFilter.Status)
	assert.True(t, r.gotFilter.OwnerlessOnly)
	assert.Equal(t, 25, r.gotLimit)
}

func TestOperatorQuery_ListTenants_Validation(t *testing.T) {
	long := make([]byte, operatorQueryMaxLen+1)
	for i := range long {
		long[i] = 'a'
	}
	cases := map[string]domain.OperatorTenantListFilter{
		"invalid_status_filter": {Status: "gone"},
		"invalid_plan_filter":   {Plan: "Pro Plan!"},
		"invalid_query":         {Query: string(long)},
	}
	for code, f := range cases {
		t.Run(code, func(t *testing.T) {
			r := &oqReader{}
			_, err := oqSvc(r, nil, nil, nil).ListTenants(context.Background(), f, nil, 10)
			var de *domain.DomainError
			require.ErrorAs(t, err, &de)
			assert.ErrorIs(t, err, domain.ErrValidation)
			assert.Equal(t, code, de.Details["code"])
			assert.Zero(t, r.gotLimit, "reader must not be reached")
		})
	}
}

func TestOperatorQuery_ListTenants_ReaderError(t *testing.T) {
	r := &oqReader{err: errors.New("db")}
	_, err := oqSvc(r, nil, nil, nil).ListTenants(context.Background(), domain.OperatorTenantListFilter{}, nil, 10)
	assert.EqualError(t, err, "db")
}

// ── O-9 ────────────────────────────────────────────────────────────────

func TestOperatorQuery_GetFeatureFlags(t *testing.T) {
	want := &domain.Tenant{ID: uuid.New(), RecordVersion: 4, FeatureFlags: map[string]any{"sso_enabled": true}}
	got, err := oqSvc(nil, &oqTenants{tenant: want}, nil, nil).GetFeatureFlags(context.Background(), want.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	nf := domain.NewError(domain.ErrTenantNotFound, "tenant not found")
	_, err = oqSvc(nil, &oqTenants{err: nf}, nil, nil).GetFeatureFlags(context.Background(), want.ID)
	assert.ErrorIs(t, err, nf)
}

// ── O-10 ───────────────────────────────────────────────────────────────

func TestOperatorQuery_ListActiveMembers_SkipsSuspendedAndAddsRoles(t *testing.T) {
	rows := oqRows(domain.MembershipActive, domain.MembershipSuspended, domain.MembershipActive)
	roles := &oqRoles{granted: []domain.TenantRole{{UserID: rows[2].UserID, RoleCode: domain.RoleTenantAdmin}}}
	s := oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{rows: rows}, roles)

	page, err := s.ListActiveMembers(context.Background(), uuid.New(), nil, 10)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Nil(t, page.NextCursor)
	assert.Equal(t, rows[0].UserID, page.Items[0].UserID)
	assert.Equal(t, []domain.TenantRoleCode{domain.RoleMember}, page.Items[0].Roles)
	assert.Equal(t, []domain.TenantRoleCode{domain.RoleMember, domain.RoleTenantAdmin}, page.Items[1].Roles)
}

func TestOperatorQuery_ListActiveMembers_PaginatesAcrossSuspendedRows(t *testing.T) {
	rows := oqRows(domain.MembershipActive, domain.MembershipSuspended, domain.MembershipSuspended,
		domain.MembershipActive, domain.MembershipActive)
	m := &oqMembers{rows: rows}
	s := oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, m, &oqRoles{})

	p1, err := s.ListActiveMembers(context.Background(), uuid.New(), nil, 2)
	require.NoError(t, err)
	require.Len(t, p1.Items, 2)
	assert.Equal(t, rows[0].UserID, p1.Items[0].UserID)
	assert.Equal(t, rows[3].UserID, p1.Items[1].UserID)
	require.NotNil(t, p1.NextCursor, "a further active member exists")

	p2, err := s.ListActiveMembers(context.Background(), uuid.New(), p1.NextCursor, 2)
	require.NoError(t, err)
	require.Len(t, p2.Items, 1)
	assert.Equal(t, rows[4].UserID, p2.Items[0].UserID)
	assert.Nil(t, p2.NextCursor)
}

func TestOperatorQuery_ListActiveMembers_BudgetExhaustedResumes(t *testing.T) {
	// More suspended rows than the fill budget can read: the page is short
	// but carries a cursor so the console keeps paging.
	n := (operatorMemberFillPages + 2)
	st := make([]domain.MembershipStatus, n)
	for i := range st {
		st[i] = domain.MembershipSuspended
	}
	st[0] = domain.MembershipActive
	rows := oqRows(st...)
	s := oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{rows: rows}, &oqRoles{})

	p, err := s.ListActiveMembers(context.Background(), uuid.New(), nil, 1)
	require.NoError(t, err)
	require.Len(t, p.Items, 1)
	require.NotNil(t, p.NextCursor)
	assert.Equal(t, rows[0].ID, p.NextCursor.ID)

	// An all-suspended stretch returns zero items but still advances.
	p, err = s.ListActiveMembers(context.Background(), uuid.New(), p.NextCursor, 1)
	require.NoError(t, err)
	assert.Empty(t, p.Items)
	require.NotNil(t, p.NextCursor)
	assert.NotEqual(t, rows[0].ID, p.NextCursor.ID)
}

func TestOperatorQuery_ListActiveMembers_Empty(t *testing.T) {
	s := oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{}, &oqRoles{})
	p, err := s.ListActiveMembers(context.Background(), uuid.New(), nil, 10)
	require.NoError(t, err)
	assert.NotNil(t, p.Items)
	assert.Empty(t, p.Items)
	assert.Nil(t, p.NextCursor)
}

func TestOperatorQuery_ListActiveMembers_Errors(t *testing.T) {
	ctx := context.Background()
	nf := domain.NewError(domain.ErrTenantNotFound, "tenant not found")
	_, err := oqSvc(nil, &oqTenants{err: nf}, &oqMembers{}, &oqRoles{}).ListActiveMembers(ctx, uuid.New(), nil, 5)
	assert.ErrorIs(t, err, nf, "unknown or offboarded tenant")

	_, err = oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{err: errors.New("list")}, &oqRoles{}).ListActiveMembers(ctx, uuid.New(), nil, 5)
	assert.EqualError(t, err, "list")

	rows := oqRows(domain.MembershipActive)
	_, err = oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{rows: rows}, &oqRoles{err: errors.New("roles")}).ListActiveMembers(ctx, uuid.New(), nil, 5)
	assert.EqualError(t, err, "roles")
}

func TestOperatorQuery_ListTenants_AcceptedBoundaries(t *testing.T) {
	exact := make([]byte, operatorQueryMaxLen)
	for i := range exact {
		exact[i] = 'a'
	}
	for _, st := range []domain.SubscriptionStatus{"", domain.StatusTrial, domain.StatusActive, domain.StatusPastDue,
		domain.StatusCancelled, domain.StatusSuspended, domain.StatusTrialExpired, domain.StatusOffboarded} {
		r := &oqReader{page: &domain.OperatorTenantListPage{}}
		_, err := oqSvc(r, nil, nil, nil).ListTenants(context.Background(), domain.OperatorTenantListFilter{Status: st, Plan: "a-b_9", Query: string(exact)}, nil, 1)
		require.NoError(t, err, string(st))
	}
}

func TestOperatorQuery_ListTenants_RejectsBadPlanShapes(t *testing.T) {
	for _, p := range []domain.TenantPlan{"Pro", "pro plan", "pro;drop", "", domain.TenantPlan(make([]byte, 33))} {
		if p == "" {
			continue
		}
		_, err := oqSvc(&oqReader{}, nil, nil, nil).ListTenants(context.Background(), domain.OperatorTenantListFilter{Plan: p}, nil, 1)
		assert.ErrorIs(t, err, domain.ErrValidation, string(p))
	}
}

func TestOperatorQuery_ListActiveMembers_ExactlyLimitNoCursor(t *testing.T) {
	rows := oqRows(domain.MembershipActive, domain.MembershipActive)
	s := oqSvc(nil, &oqTenants{tenant: &domain.Tenant{}}, &oqMembers{rows: rows}, &oqRoles{})
	p, err := s.ListActiveMembers(context.Background(), uuid.New(), nil, 2)
	require.NoError(t, err)
	assert.Len(t, p.Items, 2)
	assert.Nil(t, p.NextCursor)
}
