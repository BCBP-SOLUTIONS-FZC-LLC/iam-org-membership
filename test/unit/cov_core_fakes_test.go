// Fakes shared by the cov_core_*_test.go files. Each embeds the port
// interface, so a call to a method a test did not set up panics.
package unit_test

import (
	"context"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
)

type ccMem struct {
	port.MembershipRepository
	find      func(n int) (*domain.TenantMembership, error)
	finds     int
	setStatus int
	setErr    error
	softDel   error
	inserts   int
	countErr  error
}

func (m *ccMem) FindByUserID(context.Context, uuid.UUID, uuid.UUID) (*domain.TenantMembership, error) {
	m.finds++
	return m.find(m.finds)
}
func (m *ccMem) SetStatus(_ context.Context, _, u uuid.UUID, s domain.MembershipStatus, _ int64) (*domain.TenantMembership, error) {
	m.setStatus++
	return &domain.TenantMembership{UserID: u, Status: s}, m.setErr
}
func (m *ccMem) SoftDelete(context.Context, uuid.UUID, uuid.UUID, int64) error { return m.softDel }
func (m *ccMem) CountActive(context.Context, uuid.UUID) (int, error)           { return 0, m.countErr }
func (m *ccMem) Insert(_ context.Context, in *domain.TenantMembership) (*domain.TenantMembership, error) {
	m.inserts++
	in.ID = uuid.New()
	return in, nil
}

func ccActive(int) (*domain.TenantMembership, error) {
	return &domain.TenantMembership{ID: uuid.New(), Status: domain.MembershipActive, RecordVersion: 1}, nil
}

type ccRoles struct {
	port.TenantRoleRepository
	list         func(n int) ([]domain.TenantRole, error)
	lists        int
	byRole       []domain.TenantRole
	byRoleErr    error
	owners       int
	activeOwners int
	activeErr    error
	grantErr     error
	softAll      []domain.TenantRole
}

func (r *ccRoles) ListByUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	r.lists++
	if r.list == nil {
		return nil, nil
	}
	return r.list(r.lists)
}
func (r *ccRoles) ListByRoleID(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return r.byRole, r.byRoleErr
}
func (r *ccRoles) CountActiveOwners(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return r.owners, nil
}
func (r *ccRoles) CountActiveOwnersActive(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return r.activeOwners, r.activeErr
}
func (r *ccRoles) Grant(_ context.Context, tr *domain.TenantRole) (*domain.TenantRole, error) {
	return tr, r.grantErr
}
func (r *ccRoles) Revoke(_ context.Context, _, u, id uuid.UUID) (*domain.TenantRole, error) {
	return &domain.TenantRole{UserID: u, RoleID: id}, nil
}
func (r *ccRoles) SoftDeleteAllForUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
	return r.softAll, nil
}

type ccDeptMems struct {
	port.DeptMembershipRepository
	listErr error
	softAll []domain.DeptMembership
	prev    *domain.DeptMembership
}

func (d *ccDeptMems) ListByUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.DeptMembership, error) {
	return nil, d.listErr
}
func (d *ccDeptMems) SoftDeleteAllForUser(context.Context, uuid.UUID, uuid.UUID) ([]domain.DeptMembership, error) {
	return d.softAll, nil
}
func (d *ccDeptMems) Assign(_ context.Context, _, u, dept, _ uuid.UUID, lvl domain.DeptRole, _ uuid.UUID) (*domain.DeptMembership, *domain.DeptMembership, error) {
	return &domain.DeptMembership{UserID: u, DepartmentID: dept, RoleLevel: lvl}, d.prev, nil
}

type ccTenants struct {
	port.TenantRepositoryNoop
	tenant    *domain.Tenant
	find      func(n int) (*domain.Tenant, error)
	finds     int
	gone      *domain.Tenant
	lockErr   error
	setLogo   error
	markErr   error
	ownerless int
	seatsErr  error
}

func (t *ccTenants) FindByID(context.Context, uuid.UUID) (*domain.Tenant, error) {
	t.finds++
	if t.find != nil {
		return t.find(t.finds)
	}
	return t.tenant, nil
}
func (t *ccTenants) FindByIDIncludingDeleted(context.Context, uuid.UUID) (*domain.Tenant, error) {
	return t.gone, nil
}
func (t *ccTenants) LockByID(context.Context, uuid.UUID) error { return t.lockErr }
func (t *ccTenants) SetLogoKey(context.Context, uuid.UUID, string) (*domain.Tenant, error) {
	return t.tenant, t.setLogo
}
func (t *ccTenants) MarkOwnerlessIfUnset(context.Context, uuid.UUID) (bool, error) {
	t.ownerless++
	return true, t.markErr
}
func (t *ccTenants) Update(context.Context, uuid.UUID, *domain.TenantPatch) (*domain.Tenant, error) {
	return t.tenant, nil
}
func (t *ccTenants) LicensedSeatsForUpdate(context.Context, uuid.UUID) (int, error) {
	return 10, t.seatsErr
}

type ccCatalog struct {
	roles   []domain.CatalogRole
	err     error
	byIDErr error
}

func (c *ccCatalog) Roles(context.Context, uuid.UUID) ([]domain.CatalogRole, error) {
	return c.roles, c.err
}
func (c *ccCatalog) RoleByID(context.Context, uuid.UUID, uuid.UUID) (*domain.CatalogRole, error) {
	return nil, c.byIDErr
}
func (c *ccCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, name string) (*domain.CatalogRole, error) {
	for i := range c.roles {
		if c.roles[i].Name == name {
			return &c.roles[i], nil
		}
	}
	return nil, c.err
}

var (
	ccOwnerID    = uuid.MustParse("cccc0001-0000-0000-0000-000000000001")
	ccAdminID    = uuid.MustParse("cccc0001-0000-0000-0000-000000000002")
	ccDirectorID = uuid.MustParse("cccc0001-0000-0000-0000-000000000003")
)

func ccStdCatalog() *ccCatalog {
	return &ccCatalog{roles: []domain.CatalogRole{
		{ID: ccOwnerID, Name: domain.RoleTenantOwner, IsActive: true, IsAssignable: true},
		{ID: ccAdminID, Name: domain.RoleTenantAdmin, IsActive: true, IsAssignable: true},
		{ID: ccDirectorID, Name: "director", IsActive: true, IsAssignable: true},
	}}
}

// ccRec is an outbox publisher and audit recorder that can fail on one event.
type ccRec struct {
	failType string
	err      error
	events   []*domain.DomainEvent
}

func (p *ccRec) Enqueue(_ context.Context, e *domain.DomainEvent) error {
	if p.err != nil && (p.failType == "" || e.Type == p.failType) {
		return p.err
	}
	p.events = append(p.events, e)
	return nil
}

func ccAdminCtx() context.Context {
	return requestctx.WithContext(context.Background(), &requestctx.RequestContext{
		UserID: uuid.New(), Roles: []string{"tenant_admin"}, ClientIP: "10.1.2.3", UserAgent: "cov-agent",
	})
}

func ccTenant() *domain.Tenant {
	return &domain.Tenant{
		ID: uuid.New(), Slug: "acme", Name: "Acme", Plan: domain.PlanPro, Status: domain.StatusActive,
		RecordVersion: 2, FeatureFlags: map[string]any{}, UpdatedAt: time.Now(),
	}
}
