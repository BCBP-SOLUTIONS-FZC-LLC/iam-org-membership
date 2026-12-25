// Package requestctx carries the validated caller identity extracted from
// trusted gateway headers (x-user-id, x-tenant-id, x-tenant-roles) through
// the request scope. Handlers and services read this struct rather than
// reaching back into gin.Context, keeping core packages framework-free.
package requestctx

import (
	"context"

	"github.com/google/uuid"
)

type contextKey struct{}

// RequestContext holds the validated caller identity for a single request.
type RequestContext struct {
	UserID    uuid.UUID
	TenantID  uuid.UUID
	Roles     []string
	ClientIP  string
	UserAgent string
}

// WithContext returns a new context carrying rc.
func WithContext(ctx context.Context, rc *RequestContext) context.Context {
	return context.WithValue(ctx, contextKey{}, rc)
}

// FromContext retrieves the RequestContext set by the auth middleware.
func FromContext(ctx context.Context) (*RequestContext, bool) {
	rc, ok := ctx.Value(contextKey{}).(*RequestContext)
	return rc, ok && rc != nil
}

// HasRole reports whether the caller was granted the given role by the gateway.
func (rc *RequestContext) HasRole(role string) bool {
	for _, r := range rc.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// IsAdmin is a convenience for the two role codes that gate tenant-admin
// mutations (§10.4, AUTH-2). Does NOT include tender_admin — that role gates
// tender ACL management (§10.4, AUTH-3), checked separately.
func (rc *RequestContext) IsAdmin() bool {
	return rc.HasRole("tenant_owner") || rc.HasRole("tenant_admin")
}

// IsOperator reports whether the caller carries the platform-level operator
// role (§10.4, AUTH-6). Operator endpoints re-check this before any DB access;
// gateway header hygiene (AUTH-7) prevents client-supplied elevation.
func (rc *RequestContext) IsOperator() bool {
	return rc.HasRole("platform_operator")
}

// IsSystem reports whether the caller is the reserved iam-system principal
// (RLS-5, IAPI-2) — accepted only on /api/v1/internal/* routes.
func (rc *RequestContext) IsSystem() bool {
	return rc.HasRole(IamSystemPrincipal)
}

// IsCommercialSystem reports whether the caller is the commercial-system
// principal introduced in CD-19. Accepted only on the three Commercial-caller
// routes: I-11 (seat-usage), I-17 (plan-context), I-18 (plan-change-check).
func (rc *RequestContext) IsCommercialSystem() bool {
	return rc.HasRole(CommercialSystemPrincipal)
}

// IsLlmSystem reports whether the caller is the llm-system principal (the
// llm-workers service identity, LLD rev 2.69). Accepted only on I-8.
func (rc *RequestContext) IsLlmSystem() bool {
	return rc.HasRole(LlmSystemPrincipal)
}

// IsNotificationSystem reports whether the caller is the notification-system
// principal (the Notification router, LLD rev 2.74). Accepted only on I-21,
// I-17, I-9 and I-8.
func (rc *RequestContext) IsNotificationSystem() bool {
	return rc.HasRole(NotificationSystemPrincipal)
}

// IsIngestionSystem reports whether the caller is the ingestion-system
// principal (the LLM Ingestion Service, LLD rev 2.77). Accepted only on
// I-17 (plan-context) for the pre-purge erasure check (I4).
func (rc *RequestContext) IsIngestionSystem() bool {
	return rc.HasRole(IngestionSystemPrincipal)
}

// IsTokenIssuerSystem reports whether the caller is the token-issuer-system
// principal (platform-token-issuer, LLD rev 2.79). Accepted only on I-17 and
// I-8.
func (rc *RequestContext) IsTokenIssuerSystem() bool {
	return rc.HasRole(TokenIssuerSystemPrincipal)
}

type requestIDKey struct{}

// WithRequestID returns ctx carrying the request's correlation ID
// (x-request-id), so outbound calls made with a plain context.Context can
// forward it without reaching back into gin.Context.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if requestID == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

// RequestIDFromContext returns the ID set by WithRequestID, or "".
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
