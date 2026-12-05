ALTER TABLE public.tenants DROP CONSTRAINT IF EXISTS tenants_logo_key_scoped;
ALTER TABLE public.tenants DROP COLUMN IF EXISTS logo_key;
