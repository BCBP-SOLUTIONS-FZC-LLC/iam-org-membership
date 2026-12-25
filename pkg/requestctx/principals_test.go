package requestctx

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// TestCommercialSystemUUID_LiteralValue pins the exact wire value for the
// commercial-system sentinel UUID (CD-19). Every service that participates in
// CD-19 (iam-org-membership, iam-realm-provisioner, iam-catalog-admin) must
// use exactly this UUID. Change requires a cross-repo sync.
func TestCommercialSystemUUID_LiteralValue(t *testing.T) {
	const want = "00000000-0000-0000-0000-0000000000c1"
	assert.Equal(t, want, CommercialSystemSentinelUUID,
		"CommercialSystemSentinelUUID must equal the canonical CD-19 value; cross-repo contract — do not change without syncing iam-realm-provisioner and iam-catalog-admin")
	assert.Equal(t, uuid.MustParse(want), CommercialSystemUUID,
		"CommercialSystemUUID must parse to the canonical CD-19 value")
}

// TestIamSystemSentinelUUID_LiteralValue pins the iam-system sentinel so the
// two identities remain distinguishable in logs and audit entries.
func TestIamSystemSentinelUUID_LiteralValue(t *testing.T) {
	const want = "00000000-0000-0000-0000-0000000000a1"
	assert.Equal(t, want, IamSystemSentinelUUID,
		"IamSystemSentinelUUID must equal the canonical iam-system value; cross-repo contract")
	// parseBridgedIdentity maps "iam-system" → uuid.Nil, NOT IamSystemSentinelUUID.
	// IamSystemSentinelUUID is the documented value; uuid.Nil is the runtime value.
	assert.NotEqual(t, uuid.MustParse(want), uuid.Nil,
		"IamSystemSentinelUUID and uuid.Nil are distinct — the documented value differs from the runtime mapping by design")
}

// TestLlmSystemUUID_LiteralValue pins the llm-system sentinel (LLD rev 2.69).
// It must stay distinct from the a1 and c1 sentinels.
func TestLlmSystemUUID_LiteralValue(t *testing.T) {
	const want = "00000000-0000-0000-0000-0000000000d1"
	assert.Equal(t, want, LlmSystemSentinelUUID)
	assert.Equal(t, uuid.MustParse(want), LlmSystemUUID)
	assert.NotEqual(t, LlmSystemSentinelUUID, CommercialSystemSentinelUUID)
	assert.NotEqual(t, LlmSystemSentinelUUID, IamSystemSentinelUUID)
	assert.Equal(t, "llm-system", LlmSystemPrincipal, "wire value sent by llm-workers in x-user-id / x-tenant-roles")
}

// TestNotificationSystemUUID_LiteralValue pins the notification-system
// sentinel (LLD rev 2.74). It must stay distinct from the a1, c1 and d1 sentinels.
func TestNotificationSystemUUID_LiteralValue(t *testing.T) {
	const want = "00000000-0000-0000-0000-0000000000e1"
	assert.Equal(t, want, NotificationSystemSentinelUUID)
	assert.Equal(t, uuid.MustParse(want), NotificationSystemUUID)
	assert.NotEqual(t, NotificationSystemSentinelUUID, CommercialSystemSentinelUUID)
	assert.NotEqual(t, NotificationSystemSentinelUUID, LlmSystemSentinelUUID)
	assert.NotEqual(t, NotificationSystemSentinelUUID, IamSystemSentinelUUID)
	assert.Equal(t, "notification-system", NotificationSystemPrincipal, "wire value sent by the Notification router in x-user-id / x-tenant-roles")
}

// TestTokenIssuerSystemUUID_LiteralValue pins the wire value platform-token-issuer
// is configured with. Change requires a cross-repo sync.
func TestTokenIssuerSystemUUID_LiteralValue(t *testing.T) {
	const want = "00000000-0000-0000-0000-0000000000b2"
	assert.Equal(t, want, TokenIssuerSystemSentinelUUID)
	assert.Equal(t, uuid.MustParse(want), TokenIssuerSystemUUID)
}
