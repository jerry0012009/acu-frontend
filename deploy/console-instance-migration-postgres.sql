BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '15s';

CREATE TABLE IF NOT EXISTS console_migration_identities (
  id bigint PRIMARY KEY,
  source char(32) NOT NULL
);

CREATE TABLE IF NOT EXISTS console_migration_accounts (
  source char(32) NOT NULL,
  source_user_id bigint NOT NULL,
  target_user_id bigint NOT NULL,
  mode varchar(8) NOT NULL,
  balance varchar(8) NOT NULL,
  target_account char(64) NOT NULL,
  PRIMARY KEY (source, source_user_id)
);
ALTER TABLE console_migration_accounts ADD COLUMN IF NOT EXISTS snapshot text;
CREATE INDEX IF NOT EXISTS idx_console_migration_accounts_target_user_id ON console_migration_accounts (target_user_id);

CREATE TABLE IF NOT EXISTS console_migration_events (
  key char(64) PRIMARY KEY,
  source char(32) NOT NULL,
  source_user_id bigint NOT NULL,
  source_event_id bigint NOT NULL,
  kind varchar(16) NOT NULL,
  digest char(64) NOT NULL,
  target_user_id bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_console_migration_events_target_user_id ON console_migration_events (target_user_id);

\ir console-instance-migration-log-postgres.sql

COMMIT;
