-- PostgreSQL can generate a table-level name for a CHECK referring to two
-- columns. Remove only the exact obsolete fixed-price rule, regardless of name.
DO $$
DECLARE legacy_constraint text;
BEGIN
    FOR legacy_constraint IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'public.orders'::regclass AND contype = 'c'
          AND regexp_replace(pg_get_expr(conbin, conrelid), '[()[:space:]]', '', 'g') = 'total=quantity*249'
    LOOP
        EXECUTE format('ALTER TABLE public.orders DROP CONSTRAINT %I', legacy_constraint);
    END LOOP;
END $$;
