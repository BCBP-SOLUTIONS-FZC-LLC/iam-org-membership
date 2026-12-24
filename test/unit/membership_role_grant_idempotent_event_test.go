// NEW-CONC-01 (EVT-10, LLD L2650: "No event is emitted without its DB
// change"): P-28 ReconcileRoles emits TenantRoleGranted only when this call
// really inserted the role row. Grant uses INSERT … ON CONFLICT DO NOTHING
// and returns the EXISTING row when a concurrent identical call won the
// race; that row has a different ID than the one this call asked for.
package unit_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// well-known test UUIDs for the two roles used in CONC-01 tests.
var (
	c1TenantAdminRoleID = uuid.MustParse("11111111-0000-0000-0000-000000000001")
	c1TenderAdminRoleID = uuid.MustParse("11111111-0000-0000-0000-000000000002")
)

// c1Roles is a TenantRoleRepository for P-28 grant tests. held are the
// role UUIDs the user already has; for a UUID in lost, Grant returns an existing
// row with a different ID (another call inserted it first).
type c1Roles struct {
	held       []uuid.UUID
	lost       map[uuid.UUID]bool
	grantCalls int
}

func (r *c1Roles) ListByUser(_ context.Context, tid, uid uuid.UUID) ([]domain.TenantRole, error) {
	out := make([]domain.TenantRole, 0, len(r.held))
	for _, id := range r.held {
		name := c1RoleNameFor(id)
		out = append(out, domain.TenantRole{ID: uuid.New(), TenantID: tid, UserID: uid, RoleID: id, RoleName: name})
	}
	return out, nil
}
func (r *c1Roles) ListByUsers(context.Context, uuid.UUID, []uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}
func (r *c1Roles) ListByRoleID(_ context.Context, _, _ uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}
func (r *c1Roles) CountActiveOwners(_ context.Context, _, _ uuid.UUID) (int, error) { return 2, nil }
func (r *c1Roles) CountActiveOwnersActive(_ context.Context, _, _ uuid.UUID) (int, error) {
	return 2, nil
}
func (r *c1Roles) Grant(_ context.Context, tr *domain.TenantRole) (*domain.TenantRole, error) {
	r.grantCalls++
	out := *tr
	if r.lost[tr.RoleID] {
		out.ID = uuid.New() // the row a concurrent call inserted
	}
	return &out, nil
}
func (r *c1Roles) Revoke(_ context.Context, tid, uid, roleID uuid.UUID) (*domain.TenantRole, error) {
	return &domain.TenantRole{TenantID: tid, UserID: uid, RoleID: roleID}, nil
}
func (r *c1Roles) SoftDeleteAllForUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return nil, nil
}

var _ port.TenantRoleRepository = (*c1Roles)(nil)

// c1RoleNameFor resolves a well-known test UUID to a role name.
func c1RoleNameFor(id uuid.UUID) string {
	switch id {
	case c1TenantAdminRoleID:
		return domain.RoleTenantAdmin
	case c1TenderAdminRoleID:
		return domain.RoleTenderAdmin
	default:
		return "unknown"
	}
}

// c1FakeCatalog is a RoleCatalogReader that returns the two well-known test roles.
type c1FakeCatalog struct{}

func (c *c1FakeCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	return []domain.CatalogRole{
		{ID: c1TenantAdminRoleID, Name: domain.RoleTenantAdmin, IsActive: true, IsAssignable: true},
		{ID: c1TenderAdminRoleID, Name: domain.RoleTenderAdmin, IsActive: true, IsAssignable: true},
	}, nil
}
func (c *c1FakeCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	switch roleID {
	case c1TenantAdminRoleID:
		return &domain.CatalogRole{ID: c1TenantAdminRoleID, Name: domain.RoleTenantAdmin, IsActive: true, IsAssignable: true}, nil
	case c1TenderAdminRoleID:
		return &domain.CatalogRole{ID: c1TenderAdminRoleID, Name: domain.RoleTenderAdmin, IsActive: true, IsAssignable: true}, nil
	}
	return nil, nil
}
func (c *c1FakeCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, name string) (*domain.CatalogRole, error) {
	switch name {
	case domain.RoleTenantAdmin:
		return &domain.CatalogRole{ID: c1TenantAdminRoleID, Name: domain.RoleTenantAdmin, IsActive: true, IsAssignable: true}, nil
	case domain.RoleTenderAdmin:
		return &domain.CatalogRole{ID: c1TenderAdminRoleID, Name: domain.RoleTenderAdmin, IsActive: true, IsAssignable: true}, nil
	}
	return nil, nil
}

var _ port.RoleCatalogReader = (*c1FakeCatalog)(nil)

// c1Run calls ReconcileRoles and returns the granted rows and the
// TenantRoleGranted events enqueued in the transaction.
func c1Run(t *testing.T, roles *c1Roles, desired ...uuid.UUID) ([]domain.TenantRole, []*domain.DomainEvent) {
	t.Helper()
	pub := &ruPublisher{}
	m := &b9Members{statuses: b9Statuses(b9Active)}
	svc := service.NewMembershipService(m, roles, b9NoDepts(), &port.TenantRepositoryNoop{}, nil, nil,
		&fakeRPClient{}, nil, &ruTxRunner{pub: pub}, nil).
		WithCatalog(&c1FakeCatalog{})
	granted, _, err := svc.ReconcileRoles(context.Background(), uuid.New(), uuid.New(), desired, uuid.New())
	require.NoError(t, err, "P-28 still succeeds")
	var evts []*domain.DomainEvent
	for _, e := range pub.events {
		if e.Type == domain.EventTenantRoleGranted {
			evts = append(evts, e)
		}
	}
	return granted, evts
}

// RED before the fix: Grant returned the row another call inserted → no event, not in granted.
func TestCONC01_LostRace_NoGrantedEvent(t *testing.T) {
	roles := &c1Roles{lost: map[uuid.UUID]bool{c1TenantAdminRoleID: true}}
	granted, evts := c1Run(t, roles, c1TenantAdminRoleID)
	assert.Equal(t, 1, roles.grantCalls)
	assert.Empty(t, evts, "EVT-10: no TenantRoleGranted without this call's DB change")
	assert.Empty(t, granted, "a role this call did not insert is not reported as granted by it")
}

// Control: Grant inserted the row (same ID) → exactly one event.
func TestCONC01_WonRace_OneGrantedEvent(t *testing.T) {
	roles := &c1Roles{}
	granted, evts := c1Run(t, roles, c1TenantAdminRoleID)
	require.Len(t, evts, 1)
	assert.Equal(t, domain.RoleTenantAdmin, evts[0].Data.(domain.TenantRoleGrantedPayload).RoleName)
	assert.Len(t, granted, 1)
}

// Control: the role is already held → no Grant call, no event.
func TestCONC01_AlreadyHeld_NoGrantNoEvent(t *testing.T) {
	roles := &c1Roles{held: []uuid.UUID{c1TenantAdminRoleID}}
	granted, evts := c1Run(t, roles, c1TenantAdminRoleID)
	assert.Zero(t, roles.grantCalls)
	assert.Empty(t, evts)
	assert.Empty(t, granted)
}

// RED before the fix: two new roles, one lost the race → exactly one event, for the other role.
func TestCONC01_TwoRolesOneLost_ExactlyOneEvent(t *testing.T) {
	roles := &c1Roles{lost: map[uuid.UUID]bool{c1TenantAdminRoleID: true}}
	granted, evts := c1Run(t, roles, c1TenantAdminRoleID, c1TenderAdminRoleID)
	assert.Equal(t, 2, roles.grantCalls)
	require.Len(t, evts, 1)
	assert.Equal(t, domain.RoleTenderAdmin, evts[0].Data.(domain.TenantRoleGrantedPayload).RoleName)
	require.Len(t, granted, 1)
	assert.Equal(t, domain.RoleTenderAdmin, granted[0].RoleName)
}
