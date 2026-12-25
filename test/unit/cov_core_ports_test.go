package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/pkg/requestctx"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCovCore_RepositoryNoopsReturnZeroValues(t *testing.T) {
	ctx, id := context.Background(), uuid.New()
	var inv port.InvitationRepositoryNoop
	n, err := inv.CountCreatedInWindowByActor(ctx, id, id, time.Now())
	require.NoError(t, err)
	assert.Zero(t, n)
	require.NoError(t, inv.ErasePII(ctx, id, id))
	all, err := inv.ListAll(ctx, id)
	require.NoError(t, err)
	assert.Nil(t, all)
	n, err = inv.EraseRevokedPII(ctx, time.Now(), 1)
	require.NoError(t, err)
	assert.Zero(t, n)

	var tn port.TenantRepositoryNoop
	row, err := tn.SetLogoKey(ctx, id, "k")
	require.NoError(t, err)
	assert.Nil(t, row)
	require.NoError(t, tn.SetAutomationPrincipalID(ctx, id, id))
}

func TestCovCore_EffectiveBranding_EmptyOverrideMeansNone(t *testing.T) {
	got := domain.EffectiveBranding(&domain.Plan{CustomBranding: domain.BrandingLogo},
		map[string]any{"custom_branding": ""})
	assert.Equal(t, domain.BrandingNone, got)
}

type ccFieldLog struct {
	stubLogger
	fields map[string]any
}

func (l *ccFieldLog) Info(_ string, f map[string]any) { l.fields = f }

// Not parallel: installs process-wide hooks and restores them.
func TestCovCore_TraceHooks(t *testing.T) {
	t.Cleanup(func() {
		port.SetTraceExtractor(nil)
		port.SetSpanContextExtractor(nil)
		port.SetConsumerSpanFunc(nil)
	})

	port.SetTraceExtractor(func(context.Context) string { return "tid-1" })
	log := &ccFieldLog{}
	port.NewSlogStyleLogger(log).InfoContext(context.Background(), "m", "k", "v")
	assert.Equal(t, "tid-1", log.fields["trace_id"])
	assert.Equal(t, "v", log.fields["k"])

	want := port.SpanContext{TraceID: "t", SpanID: "s"}
	port.SetSpanContextExtractor(func(context.Context) port.SpanContext { return want })
	assert.Equal(t, want, port.SpanContextFromContext(context.Background()))

	var link port.SpanContext
	var ended error
	port.SetConsumerSpanFunc(func(ctx context.Context, _, _ string, l port.SpanContext) (context.Context, func(error)) {
		link = l
		return ctx, func(err error) { ended = err }
	})
	_, end := port.WrapConsumerSpan(context.Background(), "n", "q", want)
	end(errCC)
	assert.Equal(t, want, link)
	assert.ErrorIs(t, ended, errCC)
}

func TestCovCore_WithRequestID_EmptyKeepsContext(t *testing.T) {
	ctx := context.Background()
	assert.Equal(t, ctx, requestctx.WithRequestID(ctx, ""))
}
