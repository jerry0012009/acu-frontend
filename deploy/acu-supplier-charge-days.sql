BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '15s';
CREATE TABLE IF NOT EXISTS acu_supplier_charge_days (
  utc_day date PRIMARY KEY,
  generation bigint NOT NULL DEFAULT 1,
  applied_generation bigint NOT NULL DEFAULT 0,
  refreshed_at timestamptz
);
CREATE TABLE IF NOT EXISTS acu_supplier_charge_daily (
  utc_day date NOT NULL REFERENCES acu_supplier_charge_days(utc_day),
  channel_id text NOT NULL,
  model text NOT NULL,
  charge_cny numeric NOT NULL,
  paid_count bigint NOT NULL,
  missing_count bigint NOT NULL,
  PRIMARY KEY (utc_day, channel_id, model)
);
CREATE OR REPLACE FUNCTION acu_mark_supplier_charge_day() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE days date[] := ARRAY[]::date[];
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF ROW(OLD.created_at,OLD.status,OLD.final_quota,OLD.channel,OLD.actual_model,OLD.user_charge_cny,OLD.cost_breakdown_json,OLD.report_idempotency_key)
       IS NOT DISTINCT FROM ROW(NEW.created_at,NEW.status,NEW.final_quota,NEW.channel,NEW.actual_model,NEW.user_charge_cny,NEW.cost_breakdown_json,NEW.report_idempotency_key) THEN
      RETURN NULL;
    END IF;
  END IF;
  IF TG_OP <> 'INSERT' AND OLD.status='finalized' AND OLD.final_quota>0 AND OLD.report_idempotency_key NOT LIKE 'migration:%' THEN
    days := array_append(days,(to_timestamp(OLD.created_at) AT TIME ZONE 'UTC')::date);
  END IF;
  IF TG_OP <> 'DELETE' AND NEW.status='finalized' AND NEW.final_quota>0 AND NEW.report_idempotency_key NOT LIKE 'migration:%' THEN
    days := array_append(days,(to_timestamp(NEW.created_at) AT TIME ZONE 'UTC')::date);
  END IF;
  INSERT INTO acu_supplier_charge_days(utc_day)
    SELECT DISTINCT day FROM unnest(days) AS t(day) ORDER BY day
  ON CONFLICT (utc_day) DO UPDATE SET generation=acu_supplier_charge_days.generation+1;
  RETURN NULL;
END;
$$;
CREATE OR REPLACE TRIGGER acu_supplier_charge_day_dirty
AFTER INSERT OR UPDATE OR DELETE ON acu_usage_finalizes FOR EACH ROW EXECUTE FUNCTION acu_mark_supplier_charge_day();
COMMIT;
