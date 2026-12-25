package domain

import "github.com/google/uuid"

// Reserved system-principal UUIDs (CD-19). These identities are system
// service accounts, never real human users. They must be rejected by every
// membership-create, role-grant, and dept-membership-assign path even when
// the Token Service's AUTH-9 call fails open.
//
// Values MUST stay in sync with pkg/requestctx.IamSystemSentinelUUID and
// pkg/requestctx.CommercialSystemSentinelUUID and
// pkg/requestctx.LlmSystemSentinelUUID and
// pkg/requestctx.NotificationSystemSentinelUUID and
// pkg/requestctx.IngestionSystemSentinelUUID and
// pkg/requestctx.TokenIssuerSystemSentinelUUID.
var (
	// reservedIAMSystem is the GUC identity for IAM-internal operations
	// (maps to uuid.Nil in parseBridgedIdentity).
	reservedIAMSystem = uuid.Nil

	// reservedCommercialSystem is the sentinel UUID for the commercial-system
	// principal introduced in CD-19 (Billing, Entitlements callers).
	reservedCommercialSystem = uuid.MustParse("00000000-0000-0000-0000-0000000000c1")

	// reservedLlmSystem is the sentinel UUID for the llm-system principal
	// (llm-workers, I-8 only — LLD rev 2.69).
	reservedLlmSystem = uuid.MustParse("00000000-0000-0000-0000-0000000000d1")

	// reservedNotificationSystem is the sentinel UUID for the
	// notification-system principal (Notification router — LLD rev 2.74).
	reservedNotificationSystem = uuid.MustParse("00000000-0000-0000-0000-0000000000e1")

	// reservedIngestionSystem is the sentinel UUID for the ingestion-system
	// principal (LLM Ingestion erase workers — LLD rev 2.77).
	reservedIngestionSystem = uuid.MustParse("00000000-0000-0000-0000-0000000000f1")

	// reservedTokenIssuerSystem is the sentinel UUID for the
	// token-issuer-system principal (platform-token-issuer — LLD rev 2.79).
	reservedTokenIssuerSystem = uuid.MustParse("00000000-0000-0000-0000-0000000000b2")
)

// IsReservedSystemPrincipal reports whether id belongs to a reserved service
// identity that must never be enrolled as a member or granted a role. Returns
// true for the iam-system sentinel (uuid.Nil), the commercial-system
// sentinel, the llm-system sentinel, the notification-system sentinel, the
// ingestion-system sentinel and the token-issuer-system sentinel. Called as a hard pre-check in invitation/membership/dept-membership
// service methods so that AUTH-9's Token Service fail-open path cannot
// accidentally allow enrollment of these principals.
func IsReservedSystemPrincipal(id uuid.UUID) bool {
	return id == reservedIAMSystem || id == reservedCommercialSystem || id == reservedLlmSystem ||
		id == reservedNotificationSystem || id == reservedIngestionSystem ||
		id == reservedTokenIssuerSystem
}
