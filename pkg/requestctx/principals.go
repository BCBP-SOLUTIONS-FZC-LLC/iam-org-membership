package requestctx

import "github.com/google/uuid"

// Reserved principal identifiers used across the service's auth middleware
// and GUC bindings. The string values double as x-tenant-roles header values
// and as GUC app.user_id labels on internal writes.
const (
	// IamSystemPrincipal is the reserved role string for IAM-internal callers
	// (Realm Provisioner, Event Consumer, reconcilers). Accepted on every
	// /api/v1/internal/* route (AUTH-5 / IAPI-2 / RLS-5).
	IamSystemPrincipal = "iam-system"

	// CommercialSystemPrincipal is the reserved role string for Commercial
	// domain callers (Billing, Entitlements). Accepted ONLY on the three
	// routes listed in commercialSystemAllowedRoutes (CD-19).
	CommercialSystemPrincipal = "commercial-system"

	// LlmSystemPrincipal is the reserved role string for the LLM domain's
	// system callers (the llm-workers Temporal workers, which re-read a
	// principal's memberships with no user request in hand). Accepted ONLY
	// on the routes listed in llmSystemAllowedRoutes (I-8, LLD rev 2.69).
	LlmSystemPrincipal = "llm-system"

	// NotificationSystemPrincipal is the reserved role string for the
	// Notification router (own principal, not iam-system; Notification reply
	// to IAM §5, LLD rev 2.74). Accepted ONLY on the routes listed in
	// notificationSystemAllowedRoutes (I-21, I-17, I-9, I-8).
	NotificationSystemPrincipal = "notification-system"

	// IamSystemSentinelUUID is the fixed UUID that parseBridgedIdentity maps
	// the "iam-system" user-id string to. uuid.Nil in Go; documented as the
	// cross-repo contract in internal_handler.go (GAP-TAC-OM-15 / DLG-OM-GAP-004).
	IamSystemSentinelUUID = "00000000-0000-0000-0000-0000000000a1"

	// CommercialSystemSentinelUUID is the fixed UUID assigned to the
	// commercial-system principal. Chosen outside the iam-system range (a1…)
	// so the two identities are distinguishable in logs and audit entries.
	CommercialSystemSentinelUUID = "00000000-0000-0000-0000-0000000000c1"

	// LlmSystemSentinelUUID is the fixed UUID assigned to the llm-system
	// principal, outside the a1 (iam-system) and c1 (commercial-system)
	// values so all three are distinguishable in logs and audit entries.
	LlmSystemSentinelUUID = "00000000-0000-0000-0000-0000000000d1"

	// NotificationSystemSentinelUUID is the fixed UUID assigned to the
	// notification-system principal, outside the a1/c1/d1 values so all four
	// are distinguishable in logs and audit entries.
	NotificationSystemSentinelUUID = "00000000-0000-0000-0000-0000000000e1"

	// IngestionSystemPrincipal is the reserved role string for the LLM
	// Ingestion Service. Accepted ONLY on I-17 (plan-context) so the
	// erasure-check before a corpus purge can verify tenant status (I4,
	// LLD rev 2.77). Option A: 404 is treated as "gone" with the 3-day soak.
	IngestionSystemPrincipal = "ingestion-system"

	// IngestionSystemSentinelUUID is the fixed UUID assigned to the
	// ingestion-system principal, outside the a1/c1/d1/e1 values so all five
	// are distinguishable in logs and audit entries.
	IngestionSystemSentinelUUID = "00000000-0000-0000-0000-0000000000f1"

	// TokenIssuerSystemPrincipal is the reserved role string for the platform
	// token issuer (platform-token-issuer). Accepted ONLY on I-17 and I-8, so
	// that the issuer does not present itself as iam-system (LLD rev 2.79).
	TokenIssuerSystemPrincipal = "token-issuer-system"

	// TokenIssuerSystemSentinelUUID is the fixed UUID assigned to the
	// token-issuer-system principal. …a2 sits in the iam-system range and
	// …b1 is Audit Log's platform_tenant sentinel, so neither is used.
	TokenIssuerSystemSentinelUUID = "00000000-0000-0000-0000-0000000000b2"
)

// CommercialSystemUUID is the sentinel UUID for commercial-system callers,
// exported so domain/service code can guard against it being enrolled as a member.
var CommercialSystemUUID = uuid.MustParse(CommercialSystemSentinelUUID)

// LlmSystemUUID is the sentinel UUID for llm-system callers, exported so
// domain/service code can guard against it being enrolled as a member.
var LlmSystemUUID = uuid.MustParse(LlmSystemSentinelUUID)

// NotificationSystemUUID is the sentinel UUID for notification-system callers,
// exported so domain/service code can guard against it being enrolled as a member.
var NotificationSystemUUID = uuid.MustParse(NotificationSystemSentinelUUID)

// IngestionSystemUUID is the sentinel UUID for ingestion-system callers,
// exported so domain/service code can guard against it being enrolled as a member.
var IngestionSystemUUID = uuid.MustParse(IngestionSystemSentinelUUID)

// TokenIssuerSystemUUID is the sentinel UUID for token-issuer-system callers,
// exported so domain/service code can guard against it being enrolled as a member.
var TokenIssuerSystemUUID = uuid.MustParse(TokenIssuerSystemSentinelUUID)
