CREATE TABLE janua_staging_inert_starts (
 operation_id uuid PRIMARY KEY REFERENCES janua_staging_inert_operations(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE janua_staging_inert_attempts (
 operation_id uuid NOT NULL REFERENCES janua_staging_inert_starts(operation_id) ON DELETE RESTRICT,
 ordinal integer NOT NULL CHECK (ordinal BETWEEN 0 AND 5),
 object_key text NOT NULL,
 desired_sha256 text NOT NULL CHECK (desired_sha256 ~ '^[a-f0-9]{64}$'),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (operation_id, object_key),
 UNIQUE (operation_id, ordinal)
);

CREATE TABLE janua_staging_inert_creates (
 operation_id uuid NOT NULL,
 object_key text NOT NULL,
 uid text NOT NULL UNIQUE CHECK (length(uid) BETWEEN 1 AND 256),
 resource_version text NOT NULL CHECK (length(resource_version) BETWEEN 1 AND 256),
 observed_sha256 text NOT NULL CHECK (observed_sha256 ~ '^[a-f0-9]{64}$'),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (operation_id, object_key),
 FOREIGN KEY (operation_id, object_key)
  REFERENCES janua_staging_inert_attempts(operation_id, object_key) ON DELETE RESTRICT
);

DO $$ DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['janua_staging_inert_starts','janua_staging_inert_attempts','janua_staging_inert_creates'] LOOP
  EXECUTE format('CREATE TRIGGER immutable_history BEFORE UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION refuse_janua_inert_rewrite()',t);
  EXECUTE format('CREATE TRIGGER immutable_no_truncate BEFORE TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION refuse_janua_inert_rewrite()',t);
 END LOOP;
END $$;
