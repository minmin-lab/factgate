-- Business database of one final-v5-grain arm: the same publication boundary
-- as db/init/00-schema.sql, 05-ordinal-sidecars.sql, 07-freeze-publications.sql
-- and 10-reader.sh, without their demo and benchmark relations.
-- psql variables: reader_password, datasource_id.
BEGIN;
CREATE SCHEMA reporting;
CREATE SCHEMA taskgate_ordinal;
REVOKE ALL ON SCHEMA taskgate_ordinal FROM PUBLIC;
CREATE TABLE reporting.datasource_attestation (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    datasource_id TEXT NOT NULL
);
INSERT INTO reporting.datasource_attestation(singleton, datasource_id) VALUES (TRUE, :'datasource_id');
CREATE ROLE taskgate_snapshot_owner
    NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
CREATE FUNCTION taskgate_ordinal.reject_frozen_publication_mutation()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog
AS $taskgate_reject_mutation$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '55000',
        MESSAGE = format('TaskGate frozen publication relation %I.%I rejects %s', TG_TABLE_SCHEMA, TG_TABLE_NAME, TG_OP);
END
$taskgate_reject_mutation$;
REVOKE ALL ON FUNCTION taskgate_ordinal.reject_frozen_publication_mutation() FROM PUBLIC;
CREATE TRIGGER reject_frozen_attestation_mutation
BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON reporting.datasource_attestation
FOR EACH STATEMENT EXECUTE FUNCTION taskgate_ordinal.reject_frozen_publication_mutation();
ALTER TABLE reporting.datasource_attestation OWNER TO taskgate_snapshot_owner;
ALTER FUNCTION taskgate_ordinal.reject_frozen_publication_mutation() OWNER TO taskgate_snapshot_owner;
ALTER SCHEMA reporting OWNER TO taskgate_snapshot_owner;
ALTER SCHEMA taskgate_ordinal OWNER TO taskgate_snapshot_owner;
CREATE ROLE gateway_reader
  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS
  PASSWORD :'reader_password';
ALTER ROLE gateway_reader SET default_transaction_read_only = on;
ALTER ROLE gateway_reader SET statement_timeout = '60min';
ALTER ROLE gateway_reader SET search_path = pg_catalog;
GRANT CONNECT ON DATABASE mart TO gateway_reader;
GRANT USAGE ON SCHEMA reporting TO gateway_reader;
GRANT USAGE ON SCHEMA taskgate_ordinal TO gateway_reader;
GRANT SELECT ON reporting.datasource_attestation TO gateway_reader;
COMMIT;
