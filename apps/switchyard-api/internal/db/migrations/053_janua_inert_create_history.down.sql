DO $$ BEGIN
 LOCK TABLE janua_staging_inert_starts, janua_staging_inert_attempts, janua_staging_inert_creates IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM janua_staging_inert_starts) THEN
  RAISE EXCEPTION 'inert create history requires reviewed retirement';
 END IF;
END $$;
DROP TABLE janua_staging_inert_creates, janua_staging_inert_attempts, janua_staging_inert_starts;
