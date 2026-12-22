-- ADR-0009 (Option C — Company Defined Roles), LLD rev 2.78.
--
-- tenant_roles.role_code (tenant_role enum) → role_id (uuid, FK to Catalog
-- roles table in a separate DB, enforced app-side via om:roles cache).
-- pending_invitations.initial_tenant_roles (tenant_role[]) → (uuid[]).
-- DROP tenant_role enum — all columns that referenced it are migrated above.
--
-- This service has never been deployed; no live data migration required.
-- The sentinel DEFAULT '00000000-...' is used only during the ALTER so
-- Postgres accepts the NOT NULL constraint; the default is dropped immediately.

-- Step 1: tenant_roles ────────────────────────────────────────────────────

-- Drop constraint that compared role_code to the string literal 'member'.
ALTER TABLE public.tenant_roles DROP CONSTRAINT chk_tr_no_member;

-- Drop unique partial index keyed on (tenant_id, user_id, role_code).
DROP INDEX public.uq_tenant_roles_active;

-- Drop covering index keyed on (tenant_id, role_code).
DROP INDEX public.idx_tenant_roles_role;

-- Remove the enum column.
ALTER TABLE public.tenant_roles DROP COLUMN role_code;

-- Add role_id. NOT NULL enforced by a nil-UUID sentinel default that is
-- immediately dropped so production inserts cannot accidentally use it.
ALTER TABLE public.tenant_roles
    ADD COLUMN role_id uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000';
ALTER TABLE public.tenant_roles
    ALTER COLUMN role_id DROP DEFAULT;

-- New unique partial index mirrors uq_tenant_roles_active, keyed on role_id.
CREATE UNIQUE INDEX uq_tenant_roles_user_role
    ON public.tenant_roles (tenant_id, user_id, role_id)
    WHERE deleted_at IS NULL;

-- New covering index for ListByRoleID queries.
CREATE INDEX idx_tenant_roles_role_id
    ON public.tenant_roles (tenant_id, role_id)
    WHERE deleted_at IS NULL;

-- DB-level guard: reject the nil UUID so a catalog-unavailable provisioning
-- path cannot silently store an unresolvable role_id (Finding #2 invariant review).
ALTER TABLE public.tenant_roles
    ADD CONSTRAINT chk_tr_role_id_not_nil
    CHECK (role_id != '00000000-0000-0000-0000-000000000000'::uuid);

COMMENT ON COLUMN public.tenant_roles.role_id IS
    'UUID of the Catalog role (ADR-0009 Option C). Validated app-side against CAT-I3 via om:roles cache; nil UUID blocked by chk_tr_role_id_not_nil.';

-- Step 2: pending_invitations ─────────────────────────────────────────────

-- initial_tenant_roles was tenant_role[]; change to uuid[] (role IDs from
-- the Catalog roles table).  No existing rows with non-null values in
-- pre-production; DROP+ADD is simpler than USING cast on a custom type.
ALTER TABLE public.pending_invitations DROP COLUMN initial_tenant_roles;
ALTER TABLE public.pending_invitations
    ADD COLUMN initial_tenant_roles uuid[] NOT NULL DEFAULT '{}';

COMMENT ON COLUMN public.pending_invitations.initial_tenant_roles IS
    'Role UUIDs (Catalog) queued for materialisation on invitation acceptance (ADR-0009).';

-- Step 3: drop tenant_role enum ──────────────────────────────────────────

-- All columns that referenced it (tenant_roles.role_code and
-- pending_invitations.initial_tenant_roles) have been migrated above.
DROP TYPE public.tenant_role;
