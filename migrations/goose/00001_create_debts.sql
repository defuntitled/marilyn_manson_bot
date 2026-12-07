-- +goose Up
-- +goose StatementBegin
DO $baseline$
BEGIN
    IF to_regclass('public.debts') IS NULL THEN
        CREATE TABLE public.debts (
            debt_id text PRIMARY KEY,
            amount integer,
            currency text,
            debtor_id text NOT NULL,
            collector_id bigint NOT NULL,
            status integer NOT NULL,
            created_ts timestamptz NOT NULL,
            updated_ts timestamptz NOT NULL,
            version integer NOT NULL
        );
        CREATE UNIQUE INDEX debtor_collector_status__idx
            ON public.debts (debtor_id, collector_id, status) WHERE status = 1;
        RETURN;
    END IF;

    LOCK TABLE public.debts IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (
        WITH expected(name, typ, required) AS (VALUES
            ('debt_id', 'text'::regtype, true), ('amount', 'integer', false),
            ('currency', 'text', false), ('debtor_id', 'text', true),
            ('collector_id', 'bigint', true), ('status', 'integer', true),
            ('created_ts', 'timestamptz', true), ('updated_ts', 'timestamptz', true),
            ('version', 'integer', true)
        ), actual AS (
            SELECT attname::text AS name, atttypid, attnotnull, attgenerated, attidentity
            FROM pg_attribute WHERE attrelid = 'public.debts'::regclass
              AND attnum > 0 AND NOT attisdropped
        )
        SELECT 1 FROM expected FULL JOIN actual USING (name)
        WHERE typ IS DISTINCT FROM atttypid OR required IS DISTINCT FROM attnotnull
           OR attgenerated <> '' OR attidentity <> ''
    ) THEN
        RAISE EXCEPTION 'Legacy public.debts columns differ from migrations/init_table.sql';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = 'public.debts'::regclass
          AND contype = 'p' AND pg_get_constraintdef(oid) = 'PRIMARY KEY (debt_id)'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index
        WHERE indrelid = 'public.debts'::regclass
          AND indexrelid = to_regclass('public.debtor_collector_status__idx')
          AND indisunique AND indisvalid AND indimmediate AND indnkeyatts = 3
          AND pg_get_indexdef(indexrelid, 1, true) = 'debtor_id'
          AND pg_get_indexdef(indexrelid, 2, true) = 'collector_id'
          AND pg_get_indexdef(indexrelid, 3, true) = 'status'
          AND pg_get_expr(indpred, indrelid) = '(status = 1)'
    ) THEN
        RAISE EXCEPTION 'Legacy public.debts primary key or active-debt unique index differs from baseline';
    END IF;
END;
$baseline$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE public.debts;
