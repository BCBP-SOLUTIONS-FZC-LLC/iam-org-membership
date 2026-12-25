package service

// CD-19 guard tests: reserved system principals (iam-system and
// commercial-system) must be rejected by every membership-create, role-grant,
// and dept-membership-assign path. The TOKEN SERVICE's AUTH-9 check is
// fail-open; IsReservedSystemPrincipal is the hard pre-check that runs
// before any Token Service call, ensuring reserved principals can never
// be enrolled even when Token Service is down.

import (
	"context"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tokenServiceAlwaysNotSA is a token service stub that always says "not a
// service account". This simulates the Token Service being configured but
// not knowing about the principal (its normal behaviour for unknown UUIDs).
type tokenServiceAlwaysNotSA struct{}

func (t *tokenServiceAlwaysNotSA) IsServiceAccount(_ context.Context, _, _ uuid.UUID) (bool, error) {
	return false, nil
}

// ── isServiceAccountOrDegrade — reserved principal pre-check ─────────────

func TestInvitationService_ReservedPrincipal_IamSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &InvitationService{tokenService: &tokenServiceAlwaysNotSA{}}
	// uuid.Nil is the iam-system sentinel.
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), uuid.Nil)
	assert.True(t, result,
		"iam-system UUID must be reported as a service account before Token Service is called")
}

func TestInvitationService_ReservedPrincipal_CommercialSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &InvitationService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), requestctx.CommercialSystemUUID)
	assert.True(t, result,
		"commercial-system UUID (CD-19) must be reported as a service account before Token Service is called")
}

func TestMembershipService_ReservedPrincipal_CommercialSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &MembershipService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), requestctx.CommercialSystemUUID)
	assert.True(t, result,
		"commercial-system UUID must be blocked by MembershipService guard (CD-19)")
}

func TestDeptMembershipService_ReservedPrincipal_CommercialSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &DeptMembershipService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), requestctx.CommercialSystemUUID)
	assert.True(t, result,
		"commercial-system UUID must be blocked by DeptMembershipService guard (CD-19)")
}

// TestReservedPrincipal_RegularUser_NotBlocked confirms a real user UUID
// is NOT incorrectly blocked by the reserved-principal pre-check.
func TestReservedPrincipal_RegularUser_NotBlocked(t *testing.T) {
	svc := &InvitationService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), uuid.New())
	// tokenServiceAlwaysNotSA returns false → real user passes through.
	assert.False(t, result, "a random user UUID must not be blocked by the reserved-principal guard")
}

// TestIsReservedSystemPrincipal_IsConsistentWithRequestctxConstants ensures
// the domain helper and the requestctx package agree on which UUIDs are reserved.
func TestIsReservedSystemPrincipal_IsConsistentWithRequestctxConstants(t *testing.T) {
	require.True(t, domain.IsReservedSystemPrincipal(uuid.Nil),
		"uuid.Nil (iam-system) must be reserved in domain package")
	require.True(t, domain.IsReservedSystemPrincipal(requestctx.CommercialSystemUUID),
		"CommercialSystemUUID must be reserved in domain package (CD-19)")
	require.True(t, domain.IsReservedSystemPrincipal(requestctx.LlmSystemUUID),
		"LlmSystemUUID must be reserved in domain package (LLD rev 2.69)")
}

// TestMembershipService_ReservedPrincipal_LlmSystem_IsBlockedBeforeTokenService
// pins that the llm-system sentinel can never be enrolled, even when the
// Token Service would say "not a service account".
func TestMembershipService_ReservedPrincipal_LlmSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &MembershipService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), requestctx.LlmSystemUUID)
	assert.True(t, result, "llm-system sentinel must be treated as a reserved principal")
}

// TestMembershipService_ReservedPrincipal_NotificationSystem_IsBlockedBeforeTokenService
// pins that the notification-system sentinel can never be enrolled.
func TestMembershipService_ReservedPrincipal_NotificationSystem_IsBlockedBeforeTokenService(t *testing.T) {
	svc := &MembershipService{tokenService: &tokenServiceAlwaysNotSA{}}
	result := svc.isServiceAccountOrDegrade(context.Background(), uuid.New(), requestctx.NotificationSystemUUID)
	assert.True(t, result, "notification-system sentinel must be treated as a reserved principal")
}

// TestReservedPrincipal_EveryGuard: each enrolment guard blocks the
// token-issuer-system and ingestion-system ids even when the Token Service
// says "not a service account".
func TestReservedPrincipal_EveryGuard(t *testing.T) {
	stub := &tokenServiceAlwaysNotSA{}
	guards := map[string]func(context.Context, uuid.UUID, uuid.UUID) bool{
		"invitation":      (&InvitationService{tokenService: stub}).isServiceAccountOrDegrade,
		"membership":      (&MembershipService{tokenService: stub}).isServiceAccountOrDegrade,
		"dept membership": (&DeptMembershipService{tokenService: stub}).isServiceAccountOrDegrade,
	}
	ids := map[string]uuid.UUID{
		"token-issuer-system": requestctx.TokenIssuerSystemUUID,
		"ingestion-system":    requestctx.IngestionSystemUUID,
	}
	for guard, blocked := range guards {
		for principal, id := range ids {
			assert.True(t, blocked(context.Background(), uuid.New(), id), "%s guard must block %s", guard, principal)
		}
	}
}
