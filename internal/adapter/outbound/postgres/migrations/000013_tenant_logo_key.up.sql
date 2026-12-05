-- Tenant branding: the S3 object key of the tenant's logo (LLD rev 2.73).
--
-- Org & Membership owns the tenant's logo and display name (display name is
-- tenants.name, already served as display_name). The logo bytes live in S3;
-- this column holds only the bare object key, laid out per tenant as
-- tenants/<tenant_id>/branding/logo-<uuid> so a stored key can never point at
-- another tenant's object. NULL = no logo set.
--
-- Written only by the logo confirm step (P-37) after it HEADs the object;
-- never settable through P-2. A plan downgrade keeps the stored key: readers
-- hide it by the effective custom_branding entitlement (branding_enabled).
--
-- Numbered 000013 (next after 000012_trial_plan).
ALTER TABLE public.tenants ADD COLUMN logo_key text;

ALTER TABLE public.tenants ADD CONSTRAINT tenants_logo_key_scoped
    CHECK (logo_key IS NULL
           OR (length(logo_key) <= 512
               AND logo_key LIKE 'tenants/' || id::text || '/branding/logo-%'));

COMMENT ON COLUMN public.tenants.logo_key IS
    'S3 object key of the tenant logo (tenants/<tenant_id>/branding/logo-<uuid>); NULL = none. Kept across a plan downgrade; readers gate on the effective custom_branding entitlement';
