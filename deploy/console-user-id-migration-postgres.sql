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
CREATE UNIQUE INDEX IF NOT EXISTS idx_console_user_id_migrations_old_user_id ON console_user_id_migrations (old_user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_console_user_id_migrations_new_user_id ON console_user_id_migrations (new_user_id);

CREATE TABLE IF NOT EXISTS console_id_writer_drains (
  id char(36) PRIMARY KEY,
  node_name varchar(128) NOT NULL,
  started_at bigint NOT NULL
);

COMMIT;
