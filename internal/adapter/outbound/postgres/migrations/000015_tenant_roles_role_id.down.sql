-- Reverse of 000015_tenant_roles_role_id.up.sql
-- Restores role_code (tenant_role enum), uq_tenant_roles_active,
-- idx_tenant_roles_role, and pending_invitations.initial_tenant_roles (tenant_role[]).
-- No data-loss concerns: pre-production only, no live rows exist.

-- Recreate enum.
CREATE TYPE public.tenant_role AS ENUM ('tenant_owner', 'tenant_admin', 'tender_admin', 'member');

-- Revert pending_invitations.
ALTER TABLE public.pending_invitations DROP COLUMN initial_tenant_roles;
ALTER TABLE public.pending_invitations
    ADD COLUMN initial_tenant_roles public.tenant_role[] NOT NULL DEFAULT '{}';

-- Revert tenant_roles.
ALTER TABLE public.tenant_roles DROP CONSTRAINT IF EXISTS chk_tr_role_id_not_nil;
DROP INDEX IF EXISTS public.uq_tenant_roles_user_role;
DROP INDEX IF EXISTS public.idx_tenant_roles_role_id;

ALTER TABLE public.tenant_roles DROP COLUMN role_id;

ALTER TABLE public.tenant_roles
    ADD COLUMN role_code public.tenant_role NOT NULL DEFAULT 'tender_admin';
ALTER TABLE public.tenant_roles ALTER COLUMN role_code DROP DEFAULT;

ALTER TABLE public.tenant_roles
    ADD CONSTRAINT chk_tr_no_member CHECK (role_code <> 'member');

CREATE UNIQUE INDEX uq_tenant_roles_active
    ON public.tenant_roles (tenant_id, user_id, role_code)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_tenant_roles_role
    ON public.tenant_roles (tenant_id, role_code)
    WHERE deleted_at IS NULL;
