-- Automation principal: the Keycloak service-account user UUID (sub) of the
-- tenant's platform-automation principal (HLD §5.8, LLD §6.2.3.10).
--
-- Written by I-23 (PUT /internal/tenants/:id/automation-principal) after
-- Realm Provisioner mints or re-mints the principal. NULL = not yet minted
-- or not yet registered. I-8 uses this to return a synthetic projection
-- (is_automation_principal:true) for the automation caller instead of 404,
-- so services like LLM can authorise automated actions (W-4, W-7, §7.3.18).
--
-- The column holds the Keycloak SA user UUID, NOT the Token Service
-- principal_id: the Keycloak sub is what appears in JWTs and therefore
-- in x-user-id on automated calls.
--
-- Numbered 000014 (next after 000013_tenant_logo_key).
ALTER TABLE public.tenants ADD COLUMN automation_principal_id uuid NULL;

CREATE INDEX idx_tenants_automation_principal_id
    ON public.tenants (automation_principal_id)
    WHERE automation_principal_id IS NOT NULL AND deleted_at IS NULL;

COMMENT ON COLUMN public.tenants.automation_principal_id IS
    'Keycloak service-account user UUID (sub) of the platform-automation principal; NULL until minted. Used by I-8 to return a synthetic projection (§6.2.3.10).';
