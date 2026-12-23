// Tests for I-8 TenantRoleView response shape (ADR-0009 hand-off §3).
//
// Coverage:
//   - Roles populated with role_id + role_name + role_display_name + requires_mfa
//   - member role (TR-7) injected first with correct view data
//   - Catalog unavailable: role IDs still present, names degrade gracefully
//   - Automation principal: empty roles slice (not nil)
//   - Multiple elevated roles: each resolved from catalog
//   - Inactive role in DB (no match in catalog): UUID kept, name empty
package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── test role catalog UUIDs ────────────────────────────────────────────────

var (
	arvMemberID      = uuid.MustParse("cccc0001-0000-0000-0000-000000000001")
	arvTenantOwnerID = uuid.MustParse("cccc0001-0000-0000-0000-000000000002")
	arvTenantAdminID = uuid.MustParse("cccc0001-0000-0000-0000-000000000003")
	arvDirectorID    = uuid.MustParse("cccc0001-0000-0000-0000-000000000004")
)

// arvCatalog is a fake RoleCatalogReader with the standard test roles.
type arvCatalog struct {
	roles []domain.CatalogRole
	err   error
}

func newARVCatalog() *arvCatalog {
	return &arvCatalog{roles: []domain.CatalogRole{
		{ID: arvMemberID, Name: "member", DisplayName: "Member", RequiresMFA: false, IsActive: true},
		{ID: arvTenantOwnerID, Name: "tenant_owner", DisplayName: "Tenant Owner", RequiresMFA: true, IsActive: true},
		{ID: arvTenantAdminID, Name: "tenant_admin", DisplayName: "Tenant Admin", RequiresMFA: true, IsActive: true},
		{ID: arvDirectorID, Name: "director", DisplayName: "Director", RequiresMFA: true, IsActive: true},
	}}
}

func (c *arvCatalog) Roles(_ context.Context, _ uuid.UUID) ([]domain.CatalogRole, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.roles, nil
}
func (c *arvCatalog) RoleByID(_ context.Context, _, roleID uuid.UUID) (*domain.CatalogRole, error) {
	for i, r := range c.roles {
		if r.ID == roleID {
			return &c.roles[i], nil
		}
	}
	return nil, nil
}
func (c *arvCatalog) FindRoleByName(_ context.Context, _ uuid.UUID, name string) (*domain.CatalogRole, error) {
	for i, r := range c.roles {
		if r.Name == name {
			return &c.roles[i], nil
		}
	}
	return nil, nil
}

var _ port.RoleCatalogReader = (*arvCatalog)(nil)

// arvRepo is a fake AuthZRepository that returns a minimal MembershipProjectionRow.
type arvRepo struct {
	roleIDs []uuid.UUID
	auto    bool
}

func (r *arvRepo) FindMembershipProjection(_ context.Context, tenantID, userID uuid.UUID) (*port.MembershipProjectionRow, error) {
	if r.auto {
		return nil, nil
	}
	return &port.MembershipProjectionRow{
		MembershipStatus:   domain.MembershipActive,
		TenantPlan:         domain.PlanStarter,
		SubscriptionStatus: domain.StatusActive,
		RoleIDs:            r.roleIDs,
		Departments:        []domain.DeptMembershipView{},
	}, nil
}
func (r *arvRepo) IsAutomationPrincipal(_ context.Context, _, _ uuid.UUID) (bool, error) {
	return r.auto, nil
}

var _ port.AuthZRepository = (*arvRepo)(nil)

func arvSvc(roleIDs []uuid.UUID, catalog port.RoleCatalogReader) *AuthZService {
	svc := NewAuthZService(&arvRepo{roleIDs: roleIDs}, &nilPlanCatalog{}, nil, newInMemCache())
	return svc.WithRoles(catalog)
}

// nilPlanCatalog implements port.PlanCatalogReader returning empty results.
type nilPlanCatalog struct{}

func (*nilPlanCatalog) Plans(_ context.Context) ([]domain.Plan, error) { return nil, nil }
func (*nilPlanCatalog) PlanByCode(_ context.Context, _ domain.TenantPlan) (*domain.Plan, error) {
	return nil, nil
}

// ── TR-7: member role injected first ─────────────────────────────────────

func TestI8_RoleView_MemberAlwaysFirst(t *testing.T) {
	svc := arvSvc([]uuid.UUID{arvTenantAdminID}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	require.NotEmpty(t, proj.Roles)
	assert.Equal(t, "member", proj.Roles[0].RoleName, "TR-7: member must be first")
	assert.Equal(t, arvMemberID, proj.Roles[0].RoleID)
	assert.False(t, proj.Roles[0].RequiresMFA, "member role does not require MFA")
}

func TestI8_RoleView_MemberFirst_EvenWithNoElevatedRoles(t *testing.T) {
	svc := arvSvc([]uuid.UUID{}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	require.Len(t, proj.Roles, 1, "plain member: only the derived member role")
	assert.Equal(t, "member", proj.Roles[0].RoleName)
}

// ── Elevated roles fully populated ───────────────────────────────────────

func TestI8_RoleView_ElevatedRole_FullyPopulated(t *testing.T) {
	svc := arvSvc([]uuid.UUID{arvTenantAdminID}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	require.Len(t, proj.Roles, 2) // member + tenant_admin
	adminView := proj.Roles[1]
	assert.Equal(t, arvTenantAdminID, adminView.RoleID)
	assert.Equal(t, "tenant_admin", adminView.RoleName)
	assert.Equal(t, "Tenant Admin", adminView.RoleDisplayName)
	assert.True(t, adminView.RequiresMFA)
}

func TestI8_RoleView_MultipleElevatedRoles(t *testing.T) {
	svc := arvSvc([]uuid.UUID{arvTenantOwnerID, arvDirectorID}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	require.Len(t, proj.Roles, 3) // member + tenant_owner + director
	names := make([]string, len(proj.Roles))
	for i, r := range proj.Roles {
		names[i] = r.RoleName
	}
	assert.Equal(t, "member", names[0], "TR-7: member always first")
	assert.Contains(t, names[1:], "tenant_owner")
	assert.Contains(t, names[1:], "director")
}

func TestI8_RoleView_RequiresMFA_PerRole(t *testing.T) {
	svc := arvSvc([]uuid.UUID{arvTenantOwnerID, arvDirectorID}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	mfaByName := map[string]bool{}
	for _, r := range proj.Roles {
		mfaByName[r.RoleName] = r.RequiresMFA
	}
	assert.False(t, mfaByName["member"])
	assert.True(t, mfaByName["tenant_owner"])
	assert.True(t, mfaByName["director"])
}

// ── Catalog unavailable: graceful degradation ─────────────────────────────

func TestI8_RoleView_CatalogUnavailable_RoleIDPreserved(t *testing.T) {
	unavailable := &arvCatalog{err: assert.AnError}
	svc := arvSvc([]uuid.UUID{arvTenantAdminID}, unavailable)

	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err, "catalog outage must not fail I-8")

	// The elevated role UUID is still in the response; name degrades to "".
	var elevated *domain.TenantRoleView
	for i := range proj.Roles {
		if proj.Roles[i].RoleID == arvTenantAdminID {
			elevated = &proj.Roles[i]
		}
	}
	require.NotNil(t, elevated, "role UUID must be present even when catalog is down")
	assert.Equal(t, "", elevated.RoleName, "role name gracefully empty on catalog outage")
}

func TestI8_RoleView_NoCatalog_MemberInjectedWithoutUUID(t *testing.T) {
	// No catalog wired (WithRoles not called).
	svc := NewAuthZService(&arvRepo{roleIDs: []uuid.UUID{arvTenantAdminID}},
		&nilPlanCatalog{}, nil, newInMemCache())

	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	// member is still injected as first role with an empty UUID.
	assert.Equal(t, "member", proj.Roles[0].RoleName)
	assert.Equal(t, uuid.Nil, proj.Roles[0].RoleID, "without catalog, member UUID is zero")
}

// ── Unknown role in DB (no catalog match) ────────────────────────────────

func TestI8_RoleView_UnknownRoleID_UUIDPresentNameEmpty(t *testing.T) {
	orphanID := uuid.New() // not in catalog
	svc := arvSvc([]uuid.UUID{orphanID}, newARVCatalog())

	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	// Should have member + 1 unresolved role
	require.Len(t, proj.Roles, 2)
	orphan := proj.Roles[1]
	assert.Equal(t, orphanID, orphan.RoleID, "UUID must be preserved even without catalog match")
	assert.Empty(t, orphan.RoleName, "unresolved role name must be empty")
}

// ── Automation principal ──────────────────────────────────────────────────

func TestI8_RoleView_AutomationPrincipal_EmptyRoles(t *testing.T) {
	svc := NewAuthZService(&arvRepo{auto: true}, &nilPlanCatalog{}, nil, newInMemCache()).
		WithRoles(newARVCatalog())

	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)
	require.NotNil(t, proj)
	assert.True(t, proj.IsAutomationPrincipal)
	assert.Empty(t, proj.Roles, "automation principal has no roles")
}

// ── JSON wire format ──────────────────────────────────────────────────────

func TestI8_RoleView_JSONShape_ContainsAllFields(t *testing.T) {
	svc := arvSvc([]uuid.UUID{arvTenantAdminID}, newARVCatalog())
	proj, err := svc.GetMembership(context.Background(), uuid.New(), uuid.New())
	require.NoError(t, err)

	b, err := json.Marshal(proj.Roles[1]) // tenant_admin view
	require.NoError(t, err)

	var m map[string]interface{}
	require.NoError(t, json.Unmarshal(b, &m))
	assert.Contains(t, m, "role_id", "wire: role_id field present")
	assert.Contains(t, m, "role_name", "wire: role_name field present")
	assert.Contains(t, m, "role_display_name", "wire: role_display_name field present")
	assert.Contains(t, m, "requires_mfa", "wire: requires_mfa field present")
	assert.Equal(t, arvTenantAdminID.String(), m["role_id"])
	assert.Equal(t, "tenant_admin", m["role_name"])
	assert.Equal(t, "Tenant Admin", m["role_display_name"])
	assert.Equal(t, true, m["requires_mfa"])
}
