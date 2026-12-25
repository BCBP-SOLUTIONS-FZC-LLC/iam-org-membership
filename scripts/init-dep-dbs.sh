#!/usr/bin/env bash
# Creates databases for all dependency services that share this Postgres
# instance when running iam-org-membership with its full dependency stack.
# Runs once on first container start via docker-entrypoint-initdb.d/.
set -euo pipefail

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" <<-EOSQL

  -- ── iam-catalog-admin ────────────────────────────────────────────────────
  CREATE DATABASE catalog_admin;
  GRANT ALL PRIVILEGES ON DATABASE catalog_admin TO postgres;

  -- ── iam-audit-log ────────────────────────────────────────────────────────
  CREATE DATABASE audit;
  GRANT ALL PRIVILEGES ON DATABASE audit TO postgres;

  -- ── iam-realm-provisioner ────────────────────────────────────────────────
  CREATE DATABASE provisioner;
  GRANT ALL PRIVILEGES ON DATABASE provisioner TO postgres;

  -- ── iam-group-mapping ────────────────────────────────────────────────────
  CREATE DATABASE group_mapping;
  GRANT ALL PRIVILEGES ON DATABASE group_mapping TO postgres;
  -- Its runtime roles. The migrations grant to them and create them without
  -- LOGIN if they are missing.
  CREATE ROLE group_mapping_app LOGIN PASSWORD 'devpassword' NOSUPERUSER NOBYPASSRLS;
  CREATE ROLE group_mapping_audit_drainer LOGIN PASSWORD 'devpassword' NOSUPERUSER NOBYPASSRLS;

  -- ── iam-delegation ───────────────────────────────────────────────────────
  CREATE DATABASE delegation;
  GRANT ALL PRIVILEGES ON DATABASE delegation TO postgres;

  -- ── iam-token-service ────────────────────────────────────────────────────
  CREATE DATABASE serviceaccount;
  GRANT ALL PRIVILEGES ON DATABASE serviceaccount TO postgres;

EOSQL

echo "Dependency databases created."
