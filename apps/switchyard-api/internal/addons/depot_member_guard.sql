-- Owned by the addon bootstrap role. This hook only restricts the signed
-- identity and checks the relation; it grants no access to application data.
CREATE SCHEMA IF NOT EXISTS enclii_depot_guard;
DO $check$
BEGIN
  IF EXISTS (
    SELECT 1 FROM pg_catalog.pg_namespace AS n
    WHERE n.nspname = 'enclii_depot_guard' AND (
      n.nspowner <> CURRENT_USER::pg_catalog.regrole
      OR EXISTS (
        SELECT 1 FROM pg_catalog.aclexplode(n.nspacl) AS a
        WHERE a.privilege_type = 'CREATE' AND a.grantee <> n.nspowner
      )
    )
  ) THEN
    RAISE EXCEPTION 'the Depot guard schema must be owned exclusively by the bootstrap role';
  END IF;
END
$check$;

CREATE OR REPLACE FUNCTION enclii_depot_guard.member_read()
RETURNS void LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog AS $guard$
DECLARE
  headers jsonb := current_setting('request.headers', true)::jsonb;
  claims jsonb := current_setting('request.jwt.claims', true)::jsonb;
  schema_name text := headers ->> 'accept-profile';
  request_path text := current_setting('request.path', true);
  table_name text := substr(request_path, 2);
  relation oid;
  col text;
BEGIN
  IF current_user <> 'authenticated'
     OR current_setting('transaction_read_only') <> 'on'
     OR current_setting('request.method', true) NOT IN ('GET','HEAD')
     OR schema_name IS NULL OR schema_name !~ '^[a-z_][a-z0-9_]{0,62}$'
     OR schema_name LIKE 'pg\_%' OR schema_name IN ('information_schema','enclii_depot_guard')
     OR request_path IS NULL OR request_path !~ '^/[a-z_][a-z0-9_]{0,62}$'
     OR claims ->> 'role' IS DISTINCT FROM 'authenticated'
     OR claims ->> 'type' IS DISTINCT FROM 'access'
     OR claims ->> 'sub' IS NULL OR claims ->> 'tenant_id' IS NULL THEN
    RAISE SQLSTATE 'PT403' USING MESSAGE = 'Member read unavailable';
  END IF;

  SELECT c.oid INTO relation FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = schema_name AND c.relname = table_name AND c.relkind = 'r';
  IF relation IS NULL THEN
    RAISE SQLSTATE 'PT403' USING MESSAGE = 'Member read unavailable';
  END IF;
  -- Hold the same relation through PostgREST's SELECT so an ALTER, replacement
  -- or policy drop cannot slip between this guard and the data read.
  EXECUTE format('LOCK TABLE ONLY %I.%I IN ACCESS SHARE MODE', schema_name, table_name);
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = relation AND n.nspname = schema_name AND c.relname = table_name
      AND c.relkind = 'r' AND NOT c.relhassubclass
      AND c.relrowsecurity AND c.relforcerowsecurity AND row_security_active(c.oid)
  ) THEN
    RAISE SQLSTATE 'PT403' USING MESSAGE = 'Member read unavailable';
  END IF;
  FOR col IN SELECT unnest(string_to_array(headers ->> 'x-depot-columns', ',')) LOOP
    IF NOT EXISTS (
      SELECT 1 FROM pg_attribute WHERE attrelid = relation AND attname = col
        AND attnum > 0 AND NOT attisdropped
    ) THEN
      RAISE SQLSTATE 'PT403' USING MESSAGE = 'Member read unavailable';
    END IF;
  END LOOP;
  -- Policies see only the user and organization which the gateway just
  -- checked with Janua. Unrelated app roles are not data privileges here.
  PERFORM set_config('request.headers', (headers - 'authorization')::text, true);
  PERFORM set_config('request.jwt.claims', jsonb_build_object(
    'role','authenticated', 'sub',claims ->> 'sub',
    'tenant_id',claims ->> 'tenant_id', 'client_id',claims ->> 'client_id'
  )::text, true);
END
$guard$;
REVOKE ALL ON FUNCTION enclii_depot_guard.member_read() FROM PUBLIC;
GRANT USAGE ON SCHEMA enclii_depot_guard TO authenticated;
GRANT EXECUTE ON FUNCTION enclii_depot_guard.member_read() TO authenticated;
