CREATE ROLE authenticated NOLOGIN;
CREATE ROLE depot_fixture LOGIN NOINHERIT PASSWORD :'password';
GRANT authenticated TO depot_fixture;
CREATE TABLE public.member_rows (owner_id uuid, tenant_id uuid, label text);
INSERT INTO public.member_rows VALUES
  ('613a50e7-c96b-4062-85b9-98177804b562','6a832d53-6f2a-442c-ba41-cca1e7beec8b','mine'),
  ('a81f29c2-5c8d-404c-b14b-e4df2b52f083','6a832d53-6f2a-442c-ba41-cca1e7beec8b','other member'),
  ('613a50e7-c96b-4062-85b9-98177804b562','99a55ae3-e101-4723-9506-e9799535cddc','other organization');
ALTER TABLE public.member_rows ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.member_rows FORCE ROW LEVEL SECURITY;
CREATE POLICY member_rows_by_subject ON public.member_rows FOR SELECT TO authenticated
USING (owner_id::text = current_setting('request.jwt.claims')::json->>'sub'
   AND NOT (current_setting('request.headers')::jsonb ? 'authorization')
   AND tenant_id::text = current_setting('request.jwt.claims')::json->>'tenant_id');
CREATE TABLE public.unenforced (label text);
CREATE TABLE public.unforced (label text);
ALTER TABLE public.unforced ENABLE ROW LEVEL SECURITY;
CREATE TABLE public.no_policy (label text);
INSERT INTO public.no_policy VALUES('default deny');
ALTER TABLE public.no_policy ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.no_policy FORCE ROW LEVEL SECURITY;
CREATE TABLE public.no_permission (label text);
ALTER TABLE public.no_permission ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.no_permission FORCE ROW LEVEL SECURITY;
CREATE FUNCTION public.computed_label(row_value public.member_rows) RETURNS text
LANGUAGE sql STABLE AS $$ SELECT row_value.label $$;
CREATE VIEW public.member_view AS SELECT * FROM public.member_rows;
GRANT SELECT ON public.member_rows, public.unenforced, public.unforced, public.no_policy, public.member_view TO authenticated;
