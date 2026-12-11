CREATE TABLE IF NOT EXISTS console_migration_log_receipts (
  key char(64) PRIMARY KEY,
  digest char(64) NOT NULL,
  target_user_id bigint NOT NULL
);
