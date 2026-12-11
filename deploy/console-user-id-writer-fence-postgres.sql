BEGIN;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '15s';

CREATE TABLE IF NOT EXISTS public.console_id_writer_fence (
  singleton boolean PRIMARY KEY CHECK (singleton),
  enabled boolean NOT NULL
);
INSERT INTO public.console_id_writer_fence VALUES (true, false) ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION public.console_check_id_writer() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public AS $$
DECLARE protected boolean;
BEGIN
  IF current_setting('acu.console_user_id_writer', true) IS DISTINCT FROM 'v1' THEN
    SELECT enabled INTO STRICT protected FROM public.console_id_writer_fence WHERE singleton FOR SHARE;
    IF protected THEN
      RAISE EXCEPTION 'Console user ID writer generation is unsupported' USING ERRCODE = '55000';
    END IF;
  END IF;
  RETURN NULL;
END;
$$;

DO $$
DECLARE relation record;
BEGIN
  FOR relation IN SELECT c.oid,c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname='public' AND c.relkind='r' AND c.relname<>'console_id_writer_fence'
  LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid=relation.oid AND tgname='console_id_writer_guard') THEN
      EXECUTE format('CREATE TRIGGER console_id_writer_guard BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON public.%I FOR EACH STATEMENT EXECUTE PROCEDURE public.console_check_id_writer()', relation.relname);
    END IF;
    EXECUTE format('ALTER TABLE public.%I ENABLE ALWAYS TRIGGER console_id_writer_guard', relation.relname);
  END LOOP;
END;
$$;

\if :{?activate_console_writer_fence}
UPDATE public.console_id_writer_fence SET enabled=true WHERE singleton AND NOT enabled;
\endif
COMMIT;
