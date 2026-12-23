// Tests for CatalogConsumer.Handle → RoleCatalogChanged (ADR-0009 hand-off §2).
//
// Coverage:
//   - Valid RoleCatalogChanged evicts om:roles:{tid} and om:roles:stale:{tid}
//   - Cache delete failure: event is handled gracefully (best-effort)
//   - Missing tenant_id in payload: warning logged, no eviction
//   - Nil UUID tenant_id: warning logged, no eviction
//   - Invalid (non-UUID) tenant_id: warning logged, no eviction
//   - Invalid event ID: returns error
//   - Other event types: unaffected by RoleCatalogChanged logic
package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// roleChangedPayload builds the JSON payload for a RoleCatalogChanged event.
func roleChangedPayload(tenantID string) []byte {
	b, _ := json.Marshal(map[string]string{"tenant_id": tenantID})
	return b
}

func newRoleConsumer(cache *stubCatalogCache) *CatalogConsumer {
	return NewCatalogConsumer(cache, newFakeInbox(stubTx{}, &recordingDedup{}), nil)
}

// ── Happy path: valid RoleCatalogChanged ──────────────────────────────────

func TestRoleCatalogChanged_ValidTenantID_EvictsRolesCache(t *testing.T) {
	tenantID := uuid.New()
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")
	env.Payload = roleChangedPayload(tenantID.String())

	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	require.NoError(t, err)

	require.Len(t, cache.deleted, 1, "one Delete call expected")
	keys := cache.deleted[0]
	assert.Contains(t, keys, fmt.Sprintf("om:roles:%s", tenantID), "primary key evicted")
	assert.Contains(t, keys, fmt.Sprintf("om:roles:stale:%s", tenantID), "stale key evicted")
}

func TestRoleCatalogChanged_EvictsExactlyTwoKeys(t *testing.T) {
	tenantID := uuid.New()
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")
	env.Payload = roleChangedPayload(tenantID.String())

	_ = consumer.Handle(context.Background(), env) //nolint:staticcheck

	keys := cache.deleted[0]
	assert.Len(t, keys, 2, "exactly primary + stale keys deleted")
	assert.Equal(t, fmt.Sprintf("om:roles:%s", tenantID), keys[0])
	assert.Equal(t, fmt.Sprintf("om:roles:stale:%s", tenantID), keys[1])
}

func TestRoleCatalogChanged_DifferentTenants_EvictedSeparately(t *testing.T) {
	t1, t2 := uuid.New(), uuid.New()
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	for _, tid := range []uuid.UUID{t1, t2} {
		env := catalogEnv(eventRoleCatalogChanged, "")
		env.Payload = roleChangedPayload(tid.String())
		require.NoError(t, consumer.Handle(context.Background(), env)) //nolint:staticcheck
	}

	require.Len(t, cache.deleted, 2)
	assert.Contains(t, cache.deleted[0], fmt.Sprintf("om:roles:%s", t1))
	assert.Contains(t, cache.deleted[1], fmt.Sprintf("om:roles:%s", t2))
}

// ── Cache delete failure: best-effort, no error returned ─────────────────

func TestRoleCatalogChanged_CacheDeleteFails_NoErrorReturned(t *testing.T) {
	tenantID := uuid.New()
	cache := &stubCatalogCache{err: errors.New("valkey down")}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")
	env.Payload = roleChangedPayload(tenantID.String())

	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	assert.NoError(t, err, "cache delete failure must not fail the consumer (best-effort)")
}

// ── Invalid / missing tenant_id ───────────────────────────────────────────

func TestRoleCatalogChanged_NoPayload_NoEviction(t *testing.T) {
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")    // no payload
	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	require.NoError(t, err)
	assert.Empty(t, cache.deleted, "missing payload: no cache eviction")
}

func TestRoleCatalogChanged_NilUUID_NoEviction(t *testing.T) {
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")
	env.Payload = roleChangedPayload(uuid.Nil.String())

	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	require.NoError(t, err)
	assert.Empty(t, cache.deleted, "nil UUID tenant_id: no cache eviction")
}

func TestRoleCatalogChanged_InvalidTenantIDString_NoEviction(t *testing.T) {
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventRoleCatalogChanged, "")
	env.Payload = roleChangedPayload("not-a-uuid")

	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	require.NoError(t, err)
	assert.Empty(t, cache.deleted, "invalid UUID string: no cache eviction")
}

// ── Invalid event ID ──────────────────────────────────────────────────────

func TestRoleCatalogChanged_InvalidEventID_ReturnsError(t *testing.T) {
	consumer := newRoleConsumer(&stubCatalogCache{})

	env := catalogEnv(eventRoleCatalogChanged, "not-a-uuid")
	env.Payload = roleChangedPayload(uuid.New().String())

	err := consumer.Handle(context.Background(), env) //nolint:staticcheck
	require.Error(t, err, "invalid event ID must return an error")
}

// ── Other event types do not evict roles cache ────────────────────────────

func TestDepartmentCatalogChanged_DoesNotEvictRolesCache(t *testing.T) {
	cache := &stubCatalogCache{}
	consumer := newRoleConsumer(cache)

	env := catalogEnv(eventDepartmentCatalogChanged, "")
	_ = consumer.Handle(context.Background(), env) //nolint:staticcheck

	for _, deletedKeys := range cache.deleted {
		for _, k := range deletedKeys {
			assert.NotContains(t, k, "om:roles:", "DepartmentCatalogChanged must not evict role cache")
		}
	}
}
