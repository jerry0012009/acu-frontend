BEGIN;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE IF NOT EXISTS public.acu_mem_calls (
    user_id bigint NOT NULL,
    key varchar(64) NOT NULL,
    token_id bigint NOT NULL,
    request_id varchar(64) NOT NULL,
    payload_hash char(64) NOT NULL,
    endpoint varchar(32) NOT NULL,
    model varchar(128) NOT NULL,
    channel_id bigint NOT NULL,
    policy_version varchar(32) NOT NULL,
    state varchar(16) NOT NULL,
    created_at bigint,
    PRIMARY KEY (user_id, key)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_acu_mem_calls_request_id
    ON public.acu_mem_calls (request_id);

DO $$
BEGIN
    IF (
        SELECT array_agg(attname::text || ':' || format_type(atttypid, atttypmod) || ':' || attnotnull::text ORDER BY attnum)
        FROM pg_attribute
        WHERE attrelid = 'public.acu_mem_calls'::regclass AND attnum > 0 AND NOT attisdropped
    ) IS DISTINCT FROM ARRAY[
        'user_id:bigint:true', 'key:character varying(64):true', 'token_id:bigint:true',
        'request_id:character varying(64):true', 'payload_hash:character(64):true',
        'endpoint:character varying(32):true', 'model:character varying(128):true', 'channel_id:bigint:true',
        'policy_version:character varying(32):true', 'state:character varying(16):true', 'created_at:bigint:false'
    ] OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.acu_mem_calls'::regclass AND contype = 'p'
            AND convalidated AND NOT condeferrable AND pg_get_constraintdef(oid) = 'PRIMARY KEY (user_id, key)'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index
        WHERE indrelid = 'public.acu_mem_calls'::regclass
            AND indexrelid = 'public.idx_acu_mem_calls_request_id'::regclass
            AND indisunique AND indisvalid AND indisready AND indimmediate
            AND indpred IS NULL AND indexprs IS NULL AND indnatts = 1
            AND pg_get_indexdef(indexrelid, 1, true) = 'request_id'
    ) THEN
        RAISE EXCEPTION 'acu_mem_calls differs from the reviewed ledger schema';
    END IF;
END
$$;

COMMIT;
