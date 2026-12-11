BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '15s';

CREATE TABLE IF NOT EXISTS console_user_id_migrations (
  operation_id char(36) PRIMARY KEY,
  old_user_id bigint NOT NULL,
  new_user_id bigint NOT NULL,
  actor_id bigint NOT NULL,
  phase varchar(16) NOT NULL,
  created_at bigint,
  updated_at bigint
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_console_id_migrations_active_old ON console_user_id_migrations (old_user_id) WHERE phase <> 'aborted';
CREATE UNIQUE INDEX IF NOT EXISTS idx_console_id_migrations_active_new ON console_user_id_migrations (new_user_id) WHERE phase <> 'aborted';
CREATE UNIQUE INDEX IF NOT EXISTS idx_console_id_migrations_single_plan ON console_user_id_migrations (phase) WHERE phase = 'planned';
DROP INDEX IF EXISTS idx_console_user_id_migrations_old_user_id;
DROP INDEX IF EXISTS idx_console_user_id_migrations_new_user_id;

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS billing_pending boolean;
ALTER TABLE midjourneys ADD COLUMN IF NOT EXISTS billing_pending boolean;

CREATE TABLE IF NOT EXISTS console_id_writer_drains (
  id char(36) PRIMARY KEY,
  node_name varchar(128) NOT NULL,
  started_at bigint NOT NULL
);

COMMIT;
