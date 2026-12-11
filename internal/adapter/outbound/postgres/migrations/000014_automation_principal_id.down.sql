DROP INDEX IF EXISTS public.idx_tenants_automation_principal_id;
ALTER TABLE public.tenants DROP COLUMN IF EXISTS automation_principal_id;
