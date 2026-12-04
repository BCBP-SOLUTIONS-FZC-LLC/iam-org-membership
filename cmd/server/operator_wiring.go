package main

import (
	"context"

	httpadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/inbound/http"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/service"
	pgcommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// connectSystemPool builds the BYPASSRLS system pool (LLD §4.4) and reports
// whether it is a separate connection (SYSTEM_DATABASE_URL set to a different
// DSN than the app pool). When it is not set the pool reuses the app DSN: a
// WARN is logged and every cross-tenant read (I-16, PUB-1, O-8, exporters)
// is RLS-filtered. configure adjusts the config before the pool is built
// (the composition root passes the db.query tracer).
//
// Extracted from main() unchanged so the SYSTEM_DATABASE_URL set/unset
// wiring has a testable seam.
func connectSystemPool(ctx context.Context, appDSN string, log port.Logger, configure func(*pgcommon.Config)) (pool *pgcommon.Pool, separate bool, err error) {
	sysDSN := pgadapter.SystemDSNFromEnv()
	sysCfg := pgadapter.SystemPoolConfig(sysDSN, log)
	if configure != nil {
		configure(&sysCfg)
	}
	pool, err = pgcommon.NewPool(ctx, sysCfg)
	if err != nil {
		return nil, false, err
	}
	if sysDSN == appDSN {
		log.Warn("SYSTEM_DATABASE_URL not set — sysPool reuses app DSN; cross-tenant queries will be RLS-filtered", nil)
	}
	return pool, sysDSN != appDSN, nil
}

// newOperatorQueryHandler wires the operator console reads: O-8 reads through
// the BYPASSRLS sysPool, O-9/O-10 through the RLS-scoped repositories with
// the path tenant bound.
func newOperatorQueryHandler(sysPool *pgcommon.Pool, tenants port.TenantRepository, memberships port.MembershipRepository, roles port.TenantRoleRepository) *httpadapter.OperatorQueryHandler {
	reader := pgadapter.NewTenantRepository(sysPool)
	return httpadapter.NewOperatorQueryHandler(service.NewOperatorQueryService(reader, tenants, memberships, roles))
}
