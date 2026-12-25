package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCovCore_ReassignOwner_OwnerRoleUnresolvable(t *testing.T) {
	for name, catalog := range map[string]*ccCatalog{"no catalog": nil, "catalog down": {err: errCC}} {
		log := &stubLogger{}
		roles := &ccRoles{grantErr: errCC}
		svc := service.NewOperatorService(&ccTenants{tenant: ccTenant()}, roles, &ccMem{find: ccActive}, nil, nil).
			WithLogger(log)
		if catalog != nil {
			svc.WithCatalog(catalog)
		}
		_, err := svc.ReassignOwner(context.Background(), uuid.New(), uuid.New(), uuid.New())
		assert.ErrorIs(t, err, domain.ErrCatalogUnavailable, name)
		assert.Equal(t, 1, log.warnCalls, name)
	}
}

func TestCovCore_ReassignOwner_SoftDeletedOffboardedTenant(t *testing.T) {
	now := time.Now()
	tenants := &ccTenants{
		find: func(int) (*domain.Tenant, error) { return nil, domain.ErrTenantNotFound },
		gone: &domain.Tenant{DeletedAt: &now},
	}
	_, err := service.NewOperatorService(tenants, nil, nil, nil, nil).
		ReassignOwner(context.Background(), uuid.New(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, domain.ErrTenantOffboarded)
}

func TestCovCore_ReassignOwner_EnqueueErrorFailsCall(t *testing.T) {
	svc := service.NewOperatorService(&ccTenants{tenant: ccTenant()}, &ccRoles{}, &ccMem{find: ccActive}, nil,
		&injectingTxRunner{pub: &ccRec{err: errCC}}).WithCatalog(ccStdCatalog())
	tr, err := svc.ReassignOwner(context.Background(), uuid.New(), uuid.New(), uuid.New())
	assert.ErrorIs(t, err, errCC)
	assert.Nil(t, tr)
}

// A flags write that leaves record_version unchanged is not audited.
func TestCovCore_SetFeatureFlags_UnchangedRowVersionNotAudited(t *testing.T) {
	tenant := ccTenant()
	tenant.FeatureFlags = map[string]any{"sso_enabled": int64(1)}
	rec := &captureRecorder{}
	svc := service.NewOperatorService(&ccTenants{tenant: tenant}, nil, nil, nil, &auditTxRunner{rec: rec})

	_, err := svc.SetFeatureFlags(context.Background(), tenant.ID,
		map[string]any{"sso_enabled": int64(2)}, tenant.RecordVersion)
	require.NoError(t, err)
	assert.Empty(t, rec.entries)
}
