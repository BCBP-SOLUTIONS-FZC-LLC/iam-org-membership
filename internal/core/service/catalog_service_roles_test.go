// Tests for CatalogService.Roles / RoleByID / FindRoleByName and the
// om:roles:{tenant_id} two-tier cache (ADR-0009 Option C, hand-off §2).
//
// Coverage:
//   - Roles: cache hit, cache miss → CAT-I3, stale-if-error fallback,
//     both tiers empty + client error → ErrCatalogUnavailable
//   - RoleByID: found, not found
//   - FindRoleByName: found, not found
//   - Cache keys: primary om:roles:{tid}, stale om:roles:stale:{tid}
package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── helpers ───────────────────────────────────────────────────────────────

type crFakeClient struct {
	rolesFn func(context.Context, uuid.UUID) ([]port.CatalogRole, error)
	calls   int
}

func (c *crFakeClient) Departments(_ context.Context) ([]port.CatalogDepartment, error) {
	return nil, errors.New("not expected")
}
func (c *crFakeClient) Plans(_ context.Context) ([]port.CatalogPlan, error) {
	return nil, errors.New("not expected")
}
func (c *crFakeClient) Roles(ctx context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
	c.calls++
	if c.rolesFn != nil {
		return c.rolesFn(ctx, tid)
	}
	return nil, errors.New("not configured")
}

var _ port.CatalogAdminClient = (*crFakeClient)(nil)

func crRoles(tid uuid.UUID) []port.CatalogRole {
	return []port.CatalogRole{
		{ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000001"), Name: "tenant_owner", DisplayName: "Tenant Owner", RequiresMFA: true, IsActive: true},
		{ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000002"), Name: "tenant_admin", DisplayName: "Tenant Admin", RequiresMFA: true, IsActive: true},
		{ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000003"), Name: "tender_admin", DisplayName: "Tender Admin", RequiresMFA: false, IsActive: true},
		{ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000004"), Name: "member", DisplayName: "Member", RequiresMFA: false, IsActive: true},
		{TenantID: &tid, ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000005"), Name: "director", DisplayName: "Director", RequiresMFA: true, IsActive: true},
	}
}

func crSvc(client port.CatalogAdminClient, cache port.Cache) *CatalogService {
	return NewCatalogService(client, cache).WithLogger(nil)
}

// ── Roles: cache hit ───────────────────────────────────────────────────────

func TestCatalogRoles_Hit_ReturnsFromCache(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, _ uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tenantID), nil
	}}
	cache := newCSCache()
	svc := crSvc(client, cache)

	// First call: miss → CAT-I3 → populate cache
	roles1, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Len(t, roles1, 5)
	assert.Equal(t, 1, client.calls)

	// Second call: hit → no additional CAT-I3 call
	roles2, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Len(t, roles2, 5)
	assert.Equal(t, 1, client.calls, "cache hit must not call CAT-I3 again")
}

func TestCatalogRoles_CacheKey_IsTenantScoped(t *testing.T) {
	t1, t2 := uuid.New(), uuid.New()
	var calledFor []uuid.UUID
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		calledFor = append(calledFor, tid)
		return crRoles(tid), nil
	}}
	cache := newCSCache()
	svc := crSvc(client, cache)

	_, _ = svc.Roles(context.Background(), t1)
	_, _ = svc.Roles(context.Background(), t2)
	_, _ = svc.Roles(context.Background(), t1) // second call for t1 — must be a hit

	assert.Len(t, calledFor, 2, "each tenant gets its own cache key")
	assert.Equal(t, t1, calledFor[0])
	assert.Equal(t, t2, calledFor[1])

	// Verify keys are correct
	primaryKey := fmt.Sprintf("om:roles:%s", t1)
	staleKey := fmt.Sprintf("om:roles:stale:%s", t1)
	assert.NotEmpty(t, cache.values[primaryKey], "primary key set")
	assert.NotEmpty(t, cache.values[staleKey], "stale key set")
}

// ── Roles: cache miss ──────────────────────────────────────────────────────

func TestCatalogRoles_Miss_CallsCAT_I3(t *testing.T) {
	tenantID := uuid.New()
	var captured uuid.UUID
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		captured = tid
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	roles, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Equal(t, tenantID, captured, "must call CAT-I3 with the correct tenant_id")
	assert.Len(t, roles, 5)
}

func TestCatalogRoles_Miss_PopulatesBothCacheTiers(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	cache := newCSCache()
	svc := crSvc(client, cache)

	_, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)

	primary := fmt.Sprintf("om:roles:%s", tenantID)
	stale := fmt.Sprintf("om:roles:stale:%s", tenantID)
	assert.NotEmpty(t, cache.values[primary], "primary key (600 s) written")
	assert.NotEmpty(t, cache.values[stale], "stale key (24 h) written")
	assert.Equal(t, cache.values[primary], cache.values[stale], "both tiers hold the same payload on a fresh miss")
}

// ── Roles: stale-if-error fallback ────────────────────────────────────────

func TestCatalogRoles_StaleIfError_ServedWhenCAT_I3Down(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{}
	cache := newCSCache()
	svc := crSvc(client, cache)

	// Seed the stale tier manually.
	staleKey := fmt.Sprintf("om:roles:stale:%s", tenantID)
	staleRoles := []domain.CatalogRole{
		{ID: uuid.MustParse("bbbb0001-0000-0000-0000-000000000001"), Name: "tenant_owner", IsActive: true},
	}
	staleJSON, err := jsonMarshal(staleRoles)
	require.NoError(t, err)
	_ = cache.Set(context.Background(), staleKey, staleJSON, 0)

	// CAT-I3 is down.
	client.rolesFn = func(_ context.Context, _ uuid.UUID) ([]port.CatalogRole, error) {
		return nil, errors.New("catalog unavailable")
	}

	roles, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err, "stale-if-error must not surface the upstream error")
	require.Len(t, roles, 1)
	assert.Equal(t, "tenant_owner", roles[0].Name)
}

func TestCatalogRoles_BothTiersEmpty_CAT_I3Down_ReturnsError(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, _ uuid.UUID) ([]port.CatalogRole, error) {
		return nil, errors.New("catalog unavailable")
	}}
	svc := crSvc(client, newCSCache())

	_, err := svc.Roles(context.Background(), tenantID)
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable,
		"both cache tiers empty + CAT-I3 down → ErrCatalogUnavailable")
}

// ── Roles: nil cache (no Valkey) ──────────────────────────────────────────

func TestCatalogRoles_NilCache_AlwaysCallsCAT_I3(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, nil)

	for i := 0; i < 3; i++ {
		roles, err := svc.Roles(context.Background(), tenantID)
		require.NoError(t, err)
		assert.Len(t, roles, 5)
	}
	assert.Equal(t, 3, client.calls, "nil cache: every call hits CAT-I3")
}

// ── RoleByID ──────────────────────────────────────────────────────────────

func TestCatalogRoles_RoleByID_Found(t *testing.T) {
	tenantID := uuid.New()
	targetID := uuid.MustParse("aaaa0001-0000-0000-0000-000000000002") // tenant_admin
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	role, err := svc.RoleByID(context.Background(), tenantID, targetID)
	require.NoError(t, err)
	require.NotNil(t, role)
	assert.Equal(t, "tenant_admin", role.Name)
	assert.True(t, role.RequiresMFA)
}

func TestCatalogRoles_RoleByID_NotFound_ReturnsNil(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	role, err := svc.RoleByID(context.Background(), tenantID, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, role, "unknown UUID must return (nil, nil)")
}

func TestCatalogRoles_RoleByID_CatalogError_Propagates(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, _ uuid.UUID) ([]port.CatalogRole, error) {
		return nil, errors.New("catalog unavailable")
	}}
	svc := crSvc(client, newCSCache())

	_, err := svc.RoleByID(context.Background(), tenantID, uuid.New())
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
}

// ── FindRoleByName ────────────────────────────────────────────────────────

func TestCatalogRoles_FindRoleByName_Found(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	role, err := svc.FindRoleByName(context.Background(), tenantID, "tenant_owner")
	require.NoError(t, err)
	require.NotNil(t, role)
	assert.Equal(t, uuid.MustParse("aaaa0001-0000-0000-0000-000000000001"), role.ID)
	assert.True(t, role.RequiresMFA)
}

func TestCatalogRoles_FindRoleByName_NotFound_ReturnsNil(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	role, err := svc.FindRoleByName(context.Background(), tenantID, "super_director")
	require.NoError(t, err)
	assert.Nil(t, role, "unknown name must return (nil, nil)")
}

func TestCatalogRoles_FindRoleByName_MemberRole_Found(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())

	role, err := svc.FindRoleByName(context.Background(), tenantID, "member")
	require.NoError(t, err)
	require.NotNil(t, role)
	assert.False(t, role.RequiresMFA, "member role must not require MFA")
}

// ── RequiresMFA flags ─────────────────────────────────────────────────────

func TestCatalogRoles_RequiresMFA_PlatformDefaults(t *testing.T) {
	tenantID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return crRoles(tid), nil
	}}
	svc := crSvc(client, newCSCache())
	roles, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)

	mfaByName := map[string]bool{}
	for _, r := range roles {
		mfaByName[r.Name] = r.RequiresMFA
	}
	assert.True(t, mfaByName["tenant_owner"], "tenant_owner requires MFA")
	assert.True(t, mfaByName["tenant_admin"], "tenant_admin requires MFA")
	assert.True(t, mfaByName["director"], "director requires MFA (custom role)")
	assert.False(t, mfaByName["tender_admin"], "tender_admin does not require MFA")
	assert.False(t, mfaByName["member"], "member does not require MFA")
}

// ── Custom (tenant-scoped) roles included ─────────────────────────────────

func TestCatalogRoles_TenantCustomRoles_Included(t *testing.T) {
	tenantID := uuid.New()
	customID := uuid.New()
	client := &crFakeClient{rolesFn: func(_ context.Context, tid uuid.UUID) ([]port.CatalogRole, error) {
		return []port.CatalogRole{
			{ID: uuid.MustParse("aaaa0001-0000-0000-0000-000000000001"), Name: "tenant_owner", IsActive: true},
			{TenantID: &tid, ID: customID, Name: "managing_director", IsActive: true},
		}, nil
	}}
	svc := crSvc(client, newCSCache())

	roles, err := svc.Roles(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Len(t, roles, 2)

	byName := map[string]domain.CatalogRole{}
	for _, r := range roles {
		byName[r.Name] = r
	}
	assert.NotNil(t, byName["tenant_owner"].TenantID == nil, "platform default has nil tenant_id")
	assert.Equal(t, customID, byName["managing_director"].ID)
}
