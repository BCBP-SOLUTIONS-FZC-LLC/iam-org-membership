package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errCov = errors.New("cov: boom")

type covRepo struct {
	htTenantRepo
	setSeatsErr, setPlanErr error
	patchFn                 func(port.TenantLifecyclePatch) (int64, error)
	patches                 []port.TenantLifecyclePatch
}

func (r *covRepo) SetSeatsLastEventAt(context.Context, uuid.UUID, time.Time) error {
	return r.setSeatsErr
}
func (r *covRepo) SetPlanLastEventAt(context.Context, uuid.UUID, time.Time) error {
	return r.setPlanErr
}
func (r *covRepo) ApplyLifecyclePatch(_ context.Context, _ uuid.UUID, p port.TenantLifecyclePatch) (int64, error) {
	r.patches = append(r.patches, p)
	if r.patchFn != nil {
		return r.patchFn(p)
	}
	return 1, nil
}

func lockedAs(status domain.SubscriptionStatus) func(context.Context, uuid.UUID) (*port.TenantProjectionLock, error) {
	return func(context.Context, uuid.UUID) (*port.TenantProjectionLock, error) {
		return &port.TenantProjectionLock{Status: status, Plan: domain.PlanPro}, nil
	}
}

type covPublisher struct {
	failOn string
}

func (p covPublisher) Enqueue(_ context.Context, e *domain.DomainEvent) error {
	if e.Type == p.failOn {
		return errCov
	}
	return nil
}

func covHandle(repo port.TenantRepository, pub port.EventPublisher, cache port.Cache, eventType, payload string) (*htIdempotency, error) {
	idemp := &htIdempotency{}
	c := NewMembershipEventConsumer(newFakeInbox(&htSyncTxRunner{publisher: pub}, idemp), repo, nil, cache, 5*time.Minute, nil)
	env := mkHandleEnv(eventType, uuid.NewString())
	if payload != "" {
		env.Payload = json.RawMessage(payload)
	}
	return idemp, c.Handle(context.Background(), env)
}

// A failure at any write step must fail the delivery and leave it unrecorded,
// so SQS redelivers it.
func TestCovConsumer_WriteFailuresAreRetried(t *testing.T) {
	cases := map[string]struct {
		repo    *covRepo
		pub     port.EventPublisher
		event   string
		payload string
	}{
		"lock": {repo: &covRepo{htTenantRepo: htTenantRepo{lockForProjectionFn: func(context.Context, uuid.UUID) (*port.TenantProjectionLock, error) {
			return nil, errCov
		}}}, event: "TrialExpired"},
		"seats watermark": {repo: &covRepo{setSeatsErr: errCov}, event: "TenantSeatsChanged", payload: `{"licensed_seats":5}`},
		"lifecycle watermark": {repo: &covRepo{htTenantRepo: htTenantRepo{setLastEventAtFn: func(context.Context, uuid.UUID, time.Time) error {
			return errCov
		}}}, event: "TrialExpired"},
		"state relay":     {repo: &covRepo{}, pub: covPublisher{failOn: domain.EventTenantStateChanged}, event: "TrialExpired"},
		"wipe":            {repo: &covRepo{htTenantRepo: htTenantRepo{wipeTenantChildrenFn: func(context.Context, uuid.UUID) error { return errCov }}}, event: "TenantOffboarded"},
		"purge relay":     {repo: &covRepo{}, pub: covPublisher{failOn: domain.EventTenantMembershipsPurged}, event: "TenantOffboarded"},
		"reactivate paid": {repo: &covRepo{patchFn: func(port.TenantLifecyclePatch) (int64, error) { return 0, errCov }}, event: "TenantReactivated"},
		"reactivate trial": {repo: &covRepo{patchFn: func(p port.TenantLifecyclePatch) (int64, error) {
			if p.Op == port.LifecycleReactivateTrial {
				return 0, errCov
			}
			return 0, nil
		}}, event: "TenantReactivated"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.repo.lockForProjectionFn == nil {
				tc.repo.lockForProjectionFn = lockedAs(domain.StatusSuspended)
			}
			idemp, err := covHandle(tc.repo, tc.pub, nil, tc.event, tc.payload)
			require.ErrorIs(t, err, errCov)
			assert.Empty(t, idemp.marked)
		})
	}
}

func TestCovConsumer_PlanlessEventsKeepCurrentPlan(t *testing.T) {
	for event, op := range map[string]port.TenantLifecycleOp{
		"DirectPaidSignup":  port.LifecycleActivatePaid,
		"TenantPlanChanged": port.LifecycleSetPlan,
	} {
		repo := &covRepo{htTenantRepo: htTenantRepo{lockForProjectionFn: lockedAs(domain.StatusActive)}}
		_, err := covHandle(repo, nil, nil, event, `{}`)
		require.NoError(t, err, event)
		require.Len(t, repo.patches, 1, event)
		assert.Equal(t, op, repo.patches[0].Op, event)
		assert.Equal(t, domain.PlanPro, repo.patches[0].Plan, event)
	}
}

func TestCovConsumer_DirectPaidSignupWithoutPayloadFails(t *testing.T) {
	repo := &covRepo{htTenantRepo: htTenantRepo{lockForProjectionFn: lockedAs(domain.StatusTrial)}}
	_, err := covHandle(repo, nil, nil, "DirectPaidSignup", "")
	require.Error(t, err)
	assert.Empty(t, repo.patches)
}

type covFailCache struct {
	htCache
	calls int
}

func (c *covFailCache) Delete(context.Context, ...string) error { c.calls++; return errCov }

// Cache eviction is advisory (CACHE-2/9): a failing DEL never fails the event.
func TestCovConsumer_CacheEvictionFailureIsNotFatal(t *testing.T) {
	for _, event := range []string{"TrialExpired", "TenantOffboarded"} {
		cache := &covFailCache{}
		repo := &covRepo{htTenantRepo: htTenantRepo{lockForProjectionFn: lockedAs(domain.StatusActive)}}
		idemp, err := covHandle(repo, nil, cache, event, "")
		require.NoError(t, err, event)
		assert.Equal(t, 1, cache.calls, event)
		assert.Len(t, idemp.marked, 1, event)
	}
}

func TestCovConsumer_BackstopRecordFailureIsReturned(t *testing.T) {
	tenantID := uuid.New()
	idemp := &htIdempotency{markProcessedFn: func(context.Context, string, string) error { return errCov }}
	c := backstopConsumer(&htTenantRepo{}, idemp, &fakeProvisioner{})
	err := c.Handle(context.Background(), tipEnv(t, tenantID, validTIPPayload(tenantID, uuid.New())))
	require.ErrorIs(t, err, errCov)
}

type covParked struct {
	*fakeParkedStore
	lockErr, claimErr error
}

func (s covParked) LockTenantProvisioning(context.Context, uuid.UUID) error { return s.lockErr }
func (s covParked) Claim(ctx context.Context, id uuid.UUID) (bool, error) {
	if s.claimErr != nil {
		return false, s.claimErr
	}
	return s.fakeParkedStore.Claim(ctx, id)
}

func TestCovPark_Failures(t *testing.T) {
	cases := map[string]struct {
		lockErr error
		id      string
		payload string
		want    string
	}{
		"provisioning lock": {lockErr: errCov, want: "boom"},
		"non-uuid id":       {id: "not-a-uuid", want: "is not a uuid"},
		"unencodable":       {payload: `{bad`, want: "encode envelope"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store := newFakeParkedStore()
			idemp := &htIdempotency{}
			c := NewMembershipEventConsumer(newFakeInbox(&htSyncTxRunner{}, idemp), &htTenantRepo{findInclDeletedFn: notFound}, nil, nil, 5*time.Minute, nil).
				WithParkedEvents(covParked{fakeParkedStore: store, lockErr: tc.lockErr}, &parkedTxRunner{store: store})
			env := mkHandleEnv("TenantRealmReady", uuid.NewString())
			if tc.id != "" {
				env.ID = tc.id
			}
			if tc.payload != "" {
				env.Payload = json.RawMessage(tc.payload)
			}
			err := c.Handle(context.Background(), env)
			require.ErrorContains(t, err, tc.want)
			assert.Empty(t, store.events)
			assert.Empty(t, idemp.marked)
		})
	}
}

// A replay step that fails rolls back: the event stays parked.
func TestCovReplay_Failures(t *testing.T) {
	cases := map[string]struct {
		event    string
		claimErr error
		repo     *htTenantRepo
	}{
		"trial length peek": {event: "TrialReactivated", repo: &htTenantRepo{findByIDFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) {
			return nil, errCov
		}}},
		"claim": {event: "TrialExpired", claimErr: errCov, repo: &htTenantRepo{}},
		"row lock": {event: "TrialExpired", repo: &htTenantRepo{lockForProjectionFn: func(context.Context, uuid.UUID) (*port.TenantProjectionLock, error) {
			return nil, errCov
		}}},
		"deleted-row lookup": {event: "TrialExpired", repo: &htTenantRepo{findInclDeletedFn: func(context.Context, uuid.UUID) (*domain.Tenant, error) {
			return nil, errCov
		}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tenantID := uuid.New()
			store := newFakeParkedStore()
			parkEnv(t, store, tenantID, tc.event, time.Now().Add(-time.Minute))
			c := NewMembershipEventConsumer(nil, tc.repo, nil, nil, 5*time.Minute, nil).
				WithParkedEvents(covParked{fakeParkedStore: store, claimErr: tc.claimErr}, &parkedTxRunner{store: store})
			n, err := c.ReplayParked(context.Background(), tenantID)
			require.ErrorIs(t, err, errCov)
			assert.Zero(t, n)
			assert.Len(t, store.events, 1)
		})
	}
}

func TestCovReplay_OffboardEvictsCache(t *testing.T) {
	tenantID := uuid.New()
	store := newFakeParkedStore()
	parkEnv(t, store, tenantID, "TenantOffboarded", time.Now().Add(-time.Minute))
	cache := &htCache{}
	repo := &htTenantRepo{lockForProjectionFn: lockedAs(domain.StatusActive)}
	c := NewMembershipEventConsumer(nil, repo, nil, cache, 5*time.Minute, nil).
		WithParkedEvents(store, &parkedTxRunner{store: store})
	n, err := c.ReplayParkedSweep(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.ElementsMatch(t, gdprWipeCacheKeys(tenantID), cache.deletedKeys)
}
