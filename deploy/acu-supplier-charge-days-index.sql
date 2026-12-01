-- Outside a transaction. Check indisvalid before allowing the backfill worker.
SET lock_timeout = '5s';
SET statement_timeout = '5min';
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_acu_usage_finalizes_paid_created
  ON acu_usage_finalizes (created_at)
  WHERE status='finalized' AND final_quota>0;
