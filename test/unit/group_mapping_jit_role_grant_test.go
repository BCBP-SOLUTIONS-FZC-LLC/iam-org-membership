// Tests for I-10 JIT group resolution applying role_id from GM-I1
// (ADR-0009 hand-off §6).
//
// Coverage:
//   - Role UUID from GM-I1 is written to tenant_roles (not just the name)
//   - RoleName from GM-I1 is preserved on the grant
//   - Additive only (GTRM-4): already-held role UUID is not re-granted
//   - member role name in GM-I1 result is skipped (TR-7)
//   - Multiple roles: each UUID granted
//   - Unmatched group: not granted
//   - GrantedTenantRoles in JITResult carries UUIDs (ADR-0009 change)
package unit_test

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── fixtures ──────────────────────────────────────────────────────────────

var (
	jitDirectorID    = uuid.MustParse("1111aaaa-0000-0000-0000-000000000001")
	jitTenderAdminID = uuid.MustParse("1111aaaa-0000-0000-0000-000000000002")
)

// jitRoleRepo records which role UUIDs were granted.
type jitRoleRepo struct {
	fakeTenantRoleRepo
	granted []domain.TenantRole
}

func (r *jitRoleRepo) ListByUser(ctx context.Context, tenantID, userID uuid.UUID) ([]domain.TenantRole, error) {
	if r.listByUserFn != nil {
		return r.listByUserFn(ctx, tenantID, userID)
	}
	return nil, nil
}

func (r *jitRoleRepo) Grant(_ context.Context, tr *domain.TenantRole) (*domain.TenantRole, error) {
	r.granted = append(r.granted, *tr)
	return tr, nil
}

// jitGMClient returns a fixed GM-I1 resolution.
type jitGMClient struct {
	resolution *port.GroupResolution
	err        error
}

func (f *jitGMClient) ResolveGroups(_ context.Context, _ uuid.UUID, _ []string) (*port.GroupResolution, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.resolution == nil {
		return &port.GroupResolution{
			DeptMappings:       []port.ResolvedDeptMapping{},
			DeptRoleMappings:   []port.ResolvedDeptRoleMapping{},
			TenantRoleMappings: []port.ResolvedTenantRoleMapping{},
		}, nil
	}
	return f.resolution, nil
}

var _ port.GroupMappingClient = (*jitGMClient)(nil)

// ── GM-I1 returns role_id: UUID written to tenant_roles ──────────────────

func TestJIT_I10_RoleID_WrittenToTenantRoles(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		DeptMappings:     []port.ResolvedDeptMapping{},
		DeptRoleMappings: []port.ResolvedDeptRoleMapping{},
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "directors", RoleID: jitDirectorID, RoleName: "director"},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	_, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"directors"})
	require.NoError(t, err)

	require.Len(t, roleRepo.granted, 1)
	assert.Equal(t, jitDirectorID, roleRepo.granted[0].RoleID, "RoleID must be the UUID from GM-I1")
	assert.Equal(t, "director", roleRepo.granted[0].RoleName, "RoleName from GM-I1 stored on grant")
}

// ── Additive only (GTRM-4) ───────────────────────────────────────────────

func TestJIT_I10_AdditiveOnly_AlreadyHeldRoleSkipped(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	roleRepo.listByUserFn = func(context.Context, uuid.UUID, uuid.UUID) ([]domain.TenantRole, error) {
		return []domain.TenantRole{{RoleID: jitDirectorID, RoleName: "director"}}, nil
	}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "directors", RoleID: jitDirectorID, RoleName: "director"},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	_, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"directors"})
	require.NoError(t, err)

	assert.Empty(t, roleRepo.granted, "GTRM-4: already-held role UUID must not be re-granted")
}

// ── Member role skipped (TR-7) ────────────────────────────────────────────

func TestJIT_I10_MemberRoleName_Skipped(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "members", RoleID: uuid.New(), RoleName: domain.RoleMember},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	_, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(), []string{"members"})
	require.NoError(t, err)

	assert.Empty(t, roleRepo.granted, "TR-7: member role must never be granted by JIT")
}

// ── Multiple roles: each UUID granted ────────────────────────────────────

func TestJIT_I10_MultipleRoles_AllGranted(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "directors", RoleID: jitDirectorID, RoleName: "director"},
			{KeycloakGroupName: "tenders", RoleID: jitTenderAdminID, RoleName: "tender_admin"},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	res, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(),
		[]string{"directors", "tenders"})
	require.NoError(t, err)

	require.Len(t, roleRepo.granted, 2)
	grantedIDs := []uuid.UUID{roleRepo.granted[0].RoleID, roleRepo.granted[1].RoleID}
	assert.Contains(t, grantedIDs, jitDirectorID)
	assert.Contains(t, grantedIDs, jitTenderAdminID)

	// GrantedTenantRoles now carries UUIDs (ADR-0009)
	assert.Len(t, res.GrantedTenantRoles, 2, "JITResult.GrantedTenantRoles must report all granted UUIDs")
	assert.Contains(t, res.GrantedTenantRoles, jitDirectorID)
	assert.Contains(t, res.GrantedTenantRoles, jitTenderAdminID)
}

// ── Unmatched group: not granted ─────────────────────────────────────────

func TestJIT_I10_UnmatchedGroup_NotGranted(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "directors", RoleID: jitDirectorID, RoleName: "director"},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	res, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(),
		[]string{"other_group"})
	require.NoError(t, err)

	assert.Empty(t, roleRepo.granted, "unmatched group must not trigger a grant")
	assert.Empty(t, res.GrantedTenantRoles)
}

// ── Dedup: same role in two groups, granted once ──────────────────────────

func TestJIT_I10_DuplicateRoleIDFromTwoGroups_GrantedOnce(t *testing.T) {
	roleRepo := &jitRoleRepo{}
	gmClient := &jitGMClient{resolution: &port.GroupResolution{
		TenantRoleMappings: []port.ResolvedTenantRoleMapping{
			{KeycloakGroupName: "directors", RoleID: jitDirectorID, RoleName: "director"},
			{KeycloakGroupName: "senior_directors", RoleID: jitDirectorID, RoleName: "director"},
		},
	}}

	svc := buildGMSvc(&activeMemberRepo{}, roleRepo, nil, &gmTxRunner{}, nil, gmClient)
	res, err := svc.AssignFromGroups(context.Background(), uuid.New(), uuid.New(),
		[]string{"directors", "senior_directors"})
	require.NoError(t, err)

	assert.Len(t, roleRepo.granted, 1, "same role UUID from two groups must be deduped")
	assert.Len(t, res.GrantedTenantRoles, 1)
}
