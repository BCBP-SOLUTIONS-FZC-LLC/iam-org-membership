package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ccInvites struct {
	fakeInviteRepo
	pending    *domain.PendingInvitation
	all        []domain.PendingInvitation
	actorCount int
	actorErr   error
	countErr   error
	eraseErr   error
	clearErr   error
	revoked    *domain.PendingInvitation
	erased     int
	cleared    int
}

func (f *ccInvites) FindPendingByEmail(context.Context, uuid.UUID, string) (*domain.PendingInvitation, error) {
	return f.pending, nil
}
func (f *ccInvites) FindPendingByKeycloakUser(context.Context, uuid.UUID, uuid.UUID) (*domain.PendingInvitation, error) {
	return f.pending, nil
}
func (f *ccInvites) FindByID(context.Context, uuid.UUID, uuid.UUID) (*domain.PendingInvitation, error) {
	return f.pending, nil
}
func (f *ccInvites) ListAll(context.Context, uuid.UUID) ([]domain.PendingInvitation, error) {
	return f.all, nil
}
func (f *ccInvites) CountPending(context.Context, uuid.UUID) (int, error) { return 0, f.countErr }
func (f *ccInvites) CountCreatedInWindowByActor(context.Context, uuid.UUID, uuid.UUID, time.Time) (int, error) {
	return f.actorCount, f.actorErr
}
func (f *ccInvites) SetStatus(context.Context, uuid.UUID, uuid.UUID, domain.InvitationStatus, int64) (*domain.PendingInvitation, error) {
	return f.revoked, nil
}
func (f *ccInvites) SetKCCleanupPending(context.Context, uuid.UUID, uuid.UUID, bool, int64) error {
	return nil
}
func (f *ccInvites) ErasePII(context.Context, uuid.UUID, uuid.UUID) error {
	f.erased++
	return f.eraseErr
}
func (f *ccInvites) ClearKCCleanupPendingByID(context.Context, uuid.UUID) error {
	f.cleared++
	return f.clearErr
}

type ccRP struct{ port.RealmProvisionerClient }

func (ccRP) DeleteUser(context.Context, uuid.UUID, uuid.UUID) error { return nil }

func ccInviteSvc(inv port.InvitationRepository, m port.MembershipRepository, tn port.TenantRepository,
	tx port.TxRunner, log port.Logger,
) *service.InvitationService {
	return service.NewInvitationService(inv, m, &ccRoles{}, &ccDeptMems{}, tn, ccRP{}, nil, tx, log, 7)
}

func ccInviteInput(roles ...uuid.UUID) service.InvitationInput {
	return service.InvitationInput{Email: "a@example.com", FullName: "A B", InitialTenantRoles: roles}
}

func TestCovCore_ListIncludingTerminal(t *testing.T) {
	want := []domain.PendingInvitation{{ID: uuid.New(), Status: domain.InviteRevoked}}
	got, err := ccInviteSvc(&ccInvites{all: want}, nil, nil, nil, nil).
		ListIncludingTerminal(context.Background(), uuid.New())
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestCovCore_Invite_InitialRoleValidation(t *testing.T) {
	memberID := uuid.New()
	cat := &ccCatalog{roles: []domain.CatalogRole{{ID: memberID, Name: domain.RoleMember, IsActive: true}}}
	_, err := ccInviteSvc(&ccInvites{}, nil, nil, nil, nil).WithCatalog(cat).
		Invite(context.Background(), uuid.New(), ccInviteInput(memberID), uuid.New())
	assert.ErrorIs(t, err, domain.ErrInvalidRole)

	_, err = ccInviteSvc(&ccInvites{}, nil, nil, nil, nil).WithCatalog(&ccCatalog{err: errCC}).
		Invite(context.Background(), uuid.New(), ccInviteInput(memberID), uuid.New())
	assert.ErrorIs(t, err, domain.ErrCatalogUnavailable)
}

func TestCovCore_Invite_PerActorRateLimit(t *testing.T) {
	_, err := ccInviteSvc(&ccInvites{actorCount: 2}, nil, nil, nil, nil).WithMaxInvitesPerActorPerHour(2).
		Invite(context.Background(), uuid.New(), ccInviteInput(), uuid.New())
	require.ErrorIs(t, err, domain.ErrInviteRateLimited)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, 3600, de.Details["retry_after_seconds"])

	_, err = ccInviteSvc(&ccInvites{actorErr: errCC}, nil, nil, nil, nil).WithMaxInvitesPerActorPerHour(2).
		Invite(context.Background(), uuid.New(), ccInviteInput(), uuid.New())
	assert.ErrorIs(t, err, errCC)
}

func ccNotMember(int) (*domain.TenantMembership, error) { return nil, domain.ErrMemberNotFound }

func TestCovCore_AddFromRegister_PlainAddErrors(t *testing.T) {
	cases := map[string]struct {
		mem *ccMem
		inv *ccInvites
	}{
		"membership lookup": {&ccMem{find: func(int) (*domain.TenantMembership, error) { return nil, errCC }}, &ccInvites{}},
		"pending count":     {&ccMem{find: ccNotMember}, &ccInvites{countErr: errCC}},
	}
	cases["active count"] = struct {
		mem *ccMem
		inv *ccInvites
	}{&ccMem{find: ccNotMember, countErr: errCC}, &ccInvites{}}
	for name, tc := range cases {
		_, err := ccInviteSvc(tc.inv, tc.mem, &ccTenants{tenant: ccTenant()}, &injectingTxRunner{pub: &ccRec{}}, nil).
			AddFromRegister(context.Background(), uuid.New(), uuid.New(), uuid.New(), "a@example.com")
		assert.ErrorIs(t, err, errCC, name)
		assert.Zero(t, tc.mem.inserts, name)
	}
}

func ccPendingInvite() *domain.PendingInvitation {
	kc := uuid.New()
	return &domain.PendingInvitation{
		ID: uuid.New(), Status: domain.InvitePending, Email: "a@example.com", KeycloakUserID: &kc,
		ExpiresAt: time.Now().Add(time.Hour), InvitedBy: uuid.New(), RecordVersion: 1,
		InitialTenantRoles:  []uuid.UUID{ccDirectorID},
		InitialDeptMappings: []domain.InvitationDeptMapping{{DepartmentID: uuid.New(), Level: domain.DeptReviewer}},
	}
}

func TestCovCore_AddFromRegister_AcceptEventFailuresAndPIIBestEffort(t *testing.T) {
	for _, typ := range []string{domain.EventTenantRoleGranted, domain.EventDepartmentMembershipGranted} {
		p := ccPendingInvite()
		inv := &ccInvites{pending: p, revoked: p}
		_, err := ccInviteSvc(inv, &ccMem{find: ccNotMember}, &ccTenants{tenant: ccTenant()},
			&injectingTxRunner{pub: &ccRec{failType: typ, err: errCC}}, nil).
			AddFromRegister(context.Background(), uuid.New(), uuid.New(), *p.KeycloakUserID, p.Email)
		assert.ErrorIs(t, err, errCC, typ)
		assert.Zero(t, inv.erased, "PII must survive a rolled-back acceptance")
	}

	// PII erasure failing after commit does not fail the acceptance.
	p := ccPendingInvite()
	inv := &ccInvites{pending: p, revoked: p, eraseErr: errCC}
	log := &stubLogger{}
	mem, err := ccInviteSvc(inv, &ccMem{find: ccNotMember}, &ccTenants{tenant: ccTenant()},
		&injectingTxRunner{pub: &ccRec{}}, log).
		AddFromRegister(context.Background(), uuid.New(), uuid.New(), *p.KeycloakUserID, p.Email)
	require.NoError(t, err)
	require.NotNil(t, mem)
	assert.Equal(t, 1, inv.erased)
	assert.Equal(t, 1, log.warnCalls)
}

func TestCovCore_Revoke_PostCommitCleanupFailuresOnlyWarn(t *testing.T) {
	p := ccPendingInvite()
	p.UpdatedAt = time.Now()
	inv := &ccInvites{revoked: p, clearErr: errCC, eraseErr: errCC}
	log := &stubLogger{}
	got, err := ccInviteSvc(inv, nil, nil, nil, log).Revoke(context.Background(), uuid.New(), p.ID, 1)
	require.NoError(t, err)
	assert.Same(t, p, got)
	assert.Equal(t, 1, inv.cleared)
	assert.Equal(t, 1, inv.erased)
	assert.Equal(t, 2, log.warnCalls)
}

func TestCovCore_Revoke_LockErrorAndZeroOccurredAt(t *testing.T) {
	inv := &ccInvites{revoked: ccPendingInvite()}
	_, err := ccInviteSvc(inv, nil, &ccTenants{lockErr: errCC}, nil, nil).
		Revoke(context.Background(), uuid.New(), uuid.New(), 1)
	assert.ErrorIs(t, err, errCC)

	rec := &captureRecorder{}
	_, err = ccInviteSvc(inv, nil, nil, &auditTxRunner{rec: rec}, nil).
		Revoke(context.Background(), uuid.New(), uuid.New(), 1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "zero OccurredAt")
	assert.Empty(t, rec.entries)
}

func (f *ccInvites) CountCreatedInWindow(context.Context, uuid.UUID, time.Time) (int, error) {
	return 0, nil
}
func (f *ccInvites) MostRecentCreatedAt(context.Context, uuid.UUID, string) (time.Time, error) {
	return time.Time{}, nil
}

func (f *ccInvites) LockByID(context.Context, uuid.UUID) (*domain.PendingInvitation, error) {
	return f.pending, nil
}

func TestCovCore_AddFromRegister_SeatCapReadErrorAborts(t *testing.T) {
	mem := &ccMem{find: ccNotMember}
	_, err := ccInviteSvc(&ccInvites{}, mem, &ccTenants{seatsErr: errCC}, &injectingTxRunner{pub: &ccRec{}}, nil).
		AddFromRegister(context.Background(), uuid.New(), uuid.New(), uuid.New(), "a@example.com")
	assert.ErrorIs(t, err, errCC)
	assert.Zero(t, mem.inserts)
}
