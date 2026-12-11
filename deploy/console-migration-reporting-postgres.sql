BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '15s';

ALTER TABLE quota_data ADD COLUMN IF NOT EXISTS historical_token_name varchar(64);
ALTER TABLE acu_usage_finalizes ADD COLUMN IF NOT EXISTS historical_token_name varchar(64);
ALTER TABLE console_migration_events ADD COLUMN IF NOT EXISTS flow_attributed boolean;

COMMIT;
