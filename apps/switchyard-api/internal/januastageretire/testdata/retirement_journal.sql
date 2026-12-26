-- Disposable proof only. This is deliberately outside db/migrations.
CREATE TABLE drill_reviews (
  operation_id uuid PRIMARY KEY REFERENCES janua_staging_inert_operations(id),
  actor_id uuid NOT NULL REFERENCES users(id),
  fingerprint text NOT NULL CHECK (fingerprint ~ '^[a-f0-9]{64}$'),
  reason text NOT NULL CHECK (length(trim(reason)) BETWEEN 1 AND 512),
  observed_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
  orphan_effects boolean NOT NULL CHECK (orphan_effects),
  CHECK (expires_at = observed_at + interval '10 minutes')
);

CREATE TABLE drill_receipts (
  operation_id uuid NOT NULL REFERENCES drill_reviews(operation_id),
  seq integer NOT NULL CHECK(seq BETWEEN 1 AND 39),
  event text NOT NULL CHECK (event IN ('intent','refused','unknown','acknowledged',
    'unverified','absent','observed_absent','orphan_observed','child_approved','retired_held')),
  object_key text NOT NULL, uid text NOT NULL, resource_version text NOT NULL,
  CHECK ((event = 'retired_held' AND object_key='' AND uid='' AND resource_version='')
    OR (event <> 'retired_held' AND object_key<>'' AND uid<>'' AND resource_version<>'')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (operation_id, seq)
);
CREATE UNIQUE INDEX drill_terminal ON drill_receipts(operation_id) WHERE event='retired_held';
CREATE UNIQUE INDEX drill_once ON drill_receipts(operation_id,event,object_key);
DO $$ DECLARE t text; BEGIN
  FOREACH t IN ARRAY ARRAY['drill_reviews','drill_receipts'] LOOP
    EXECUTE format('CREATE TRIGGER immutable BEFORE UPDATE OR DELETE OR TRUNCATE ON %I
      FOR EACH STATEMENT EXECUTE FUNCTION refuse_janua_inert_rewrite()',t);
  END LOOP;
END $$;

-- Both sessions take the same project lock. A spent retirement claim must
-- also stop the old materializer after that lock has been released.
CREATE FUNCTION drill_no_restart() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM drill_reviews WHERE operation_id=NEW.operation_id) THEN
    RAISE EXCEPTION 'operation held';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER refuse_spent BEFORE INSERT ON janua_staging_inert_starts
  FOR EACH ROW EXECUTE FUNCTION drill_no_restart();

-- Require a contiguous log and a complete, unambiguous record before the
-- terminal event. This is in addition to the ordered native checks in Go.
CREATE FUNCTION drill_append() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.seq <> (SELECT count(*)+1 FROM drill_receipts WHERE operation_id=NEW.operation_id)
     OR EXISTS (SELECT 1 FROM drill_receipts WHERE operation_id=NEW.operation_id AND
       event IN ('unknown','refused','unverified','retired_held')) THEN
    RAISE EXCEPTION 'invalid checkpoint';
  END IF;
  IF NEW.event = 'retired_held' AND NOT (
    SELECT count(*) FILTER (WHERE event IN ('absent','observed_absent')) = 10
       AND count(*) FILTER (WHERE event='child_approved') = count(*) FILTER (WHERE event='orphan_observed')
       AND count(*) FILTER (WHERE event='intent') = count(*) FILTER (WHERE event='acknowledged')
       AND count(*) FILTER (WHERE event='acknowledged') = count(*) FILTER (WHERE event='absent')
    FROM drill_receipts WHERE operation_id=NEW.operation_id
  ) THEN
    RAISE EXCEPTION 'missing receipts';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER check_progress BEFORE INSERT ON drill_receipts
  FOR EACH ROW EXECUTE FUNCTION drill_append();
