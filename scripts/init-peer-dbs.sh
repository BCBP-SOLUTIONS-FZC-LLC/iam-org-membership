#!/usr/bin/env bash
# Databases and roles for the `peers` profile of docker-compose.yml. Safe to run
# again: it creates only what is missing. Dev passwords only.
set -euo pipefail

sql() { psql -q -v ON_ERROR_STOP=1 -h postgres -U postgres "$@"; }

database() {
  if [ -z "$(sql -tAc "SELECT 1 FROM pg_database WHERE datname='$1'")" ]; then
    sql -c "CREATE DATABASE $1"
  fi
}

# role <name> <password> [attributes]
role() {
  if [ -z "$(sql -tAc "SELECT 1 FROM pg_roles WHERE rolname='$1'")" ]; then
    sql -c "CREATE ROLE $1 LOGIN PASSWORD '$2' ${3:-}"
  fi
}

for db in event_consumer tender_acl user_profile billing commercial_entitlements tokenissuer; do
  database "$db"
done

role event_consumer_app event_consumer_app_dev_password
role event_consumer_migrator event_consumer_migrator_dev_password
sql -d event_consumer <<'SQL'
GRANT ALL PRIVILEGES ON DATABASE event_consumer TO event_consumer_migrator;
GRANT CONNECT ON DATABASE event_consumer TO event_consumer_app;
GRANT USAGE, CREATE ON SCHEMA public TO event_consumer_migrator;
GRANT USAGE ON SCHEMA public TO event_consumer_app;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
SQL

role user_profile_app devpassword "NOSUPERUSER NOBYPASSRLS"
role user_profile_migrator devpassword "NOSUPERUSER BYPASSRLS CREATEROLE"
sql -d user_profile <<'SQL'
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
GRANT ALL PRIVILEGES ON DATABASE user_profile TO user_profile_migrator;
GRANT CONNECT ON DATABASE user_profile TO user_profile_app;
GRANT USAGE, CREATE ON SCHEMA public TO user_profile_migrator;
GRANT USAGE ON SCHEMA public TO user_profile_app;
ALTER DEFAULT PRIVILEGES FOR ROLE user_profile_migrator IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO user_profile_app;
ALTER DEFAULT PRIVILEGES FOR ROLE user_profile_migrator IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO user_profile_app;
ALTER DEFAULT PRIVILEGES FOR ROLE user_profile_migrator IN SCHEMA public
  GRANT EXECUTE ON FUNCTIONS TO user_profile_app;
SQL

role billing_migrator devpassword "NOSUPERUSER NOBYPASSRLS"
role billing_app devpassword "NOSUPERUSER NOBYPASSRLS"
role billing_system devpassword "NOSUPERUSER BYPASSRLS"
role billing_audit_drainer devpassword "NOSUPERUSER NOBYPASSRLS"
role admin_readonly devpassword "NOSUPERUSER NOBYPASSRLS"
sql -d billing <<'SQL'
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS btree_gist;
GRANT ALL PRIVILEGES ON DATABASE billing TO billing_migrator;
GRANT USAGE, CREATE ON SCHEMA public TO billing_migrator;
GRANT CONNECT ON DATABASE billing TO billing_app, billing_system, billing_audit_drainer, admin_readonly;
GRANT USAGE ON SCHEMA public TO billing_app, billing_system, billing_audit_drainer, admin_readonly;
SQL

role commercial_entitlements_app devpassword "NOSUPERUSER NOBYPASSRLS"
role commercial_entitlements_migrator devpassword "BYPASSRLS"
if [ -z "$(sql -tAc "SELECT 1 FROM pg_roles WHERE rolname='entitlements_app'")" ]; then
  sql -c "CREATE ROLE entitlements_app NOLOGIN"
fi
sql -d commercial_entitlements <<'SQL'
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
GRANT ALL PRIVILEGES ON DATABASE commercial_entitlements TO commercial_entitlements_migrator;
GRANT CONNECT ON DATABASE commercial_entitlements TO commercial_entitlements_app;
GRANT USAGE ON SCHEMA public TO commercial_entitlements_app;
GRANT USAGE, CREATE ON SCHEMA public TO commercial_entitlements_migrator;
SQL

# The issuer's own bootstrap script, mounted from its checkout.
if [ -z "$(sql -tAc "SELECT 1 FROM pg_roles WHERE rolname='tokenissuer_app'")" ]; then
  sql -d tokenissuer -v app_password="'apppassword'" -v relay_password="'relaypassword'" \
    -v prune_password="'prunepassword'" -f /issuer-bootstrap.sql
fi

# Notification's roles and database, from the notification-common checkout.
if [ -z "$(sql -tAc "SELECT 1 FROM pg_roles WHERE rolname='notification_migrator'")" ]; then
  # Roles are cluster-wide and billing already made admin_readonly.
  grep -v 'CREATE ROLE admin_readonly' /notification-roles.sql | sql
fi

echo "Peer databases ready."
