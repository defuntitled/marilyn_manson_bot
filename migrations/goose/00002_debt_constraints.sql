-- +goose Up
LOCK TABLE public.debts IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $validate$
BEGIN
    IF EXISTS (SELECT 1 FROM public.debts WHERE amount IS NULL OR amount <= 0
               OR currency IS DISTINCT FROM 'RUB' OR status NOT IN (1, 2) OR version < 1) THEN
        RAISE EXCEPTION 'Invalid legacy debt: inspect amount (>0), currency (RUB), status (1/2), and version (>=1)';
    END IF;
    IF EXISTS (SELECT 1 FROM public.debts WHERE debtor_id COLLATE "C" !~ '^@[A-Za-z][A-Za-z0-9_]{0,31}$') THEN
        RAISE EXCEPTION 'Invalid legacy debtor nickname: resolve labels before upgrading';
    END IF;
    IF EXISTS (SELECT 1 FROM public.debts WHERE status = 1
               GROUP BY collector_id, lower(debtor_id COLLATE "C") HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'Active legacy nicknames collide for the same owner after normalization';
    END IF;
END;
$validate$;
-- +goose StatementEnd

UPDATE public.debts SET debtor_id = lower(debtor_id COLLATE "C")
WHERE debtor_id <> lower(debtor_id COLLATE "C");

ALTER TABLE public.debts
    ALTER COLUMN amount SET NOT NULL,
    ALTER COLUMN currency SET NOT NULL,
    ADD CONSTRAINT debts_amount_positive CHECK (amount > 0),
    ADD CONSTRAINT debts_currency_rub CHECK (currency = 'RUB'),
    ADD CONSTRAINT debts_status_valid CHECK (status IN (1, 2)),
    ADD CONSTRAINT debts_version_positive CHECK (version >= 1),
    ADD CONSTRAINT debts_nickname_valid CHECK (debtor_id COLLATE "C" ~ '^@[a-z][a-z0-9_]{0,31}$');

-- +goose Down
ALTER TABLE public.debts
    DROP CONSTRAINT debts_nickname_valid,
    DROP CONSTRAINT debts_version_positive,
    DROP CONSTRAINT debts_status_valid,
    DROP CONSTRAINT debts_currency_rub,
    DROP CONSTRAINT debts_amount_positive,
    ALTER COLUMN currency DROP NOT NULL,
    ALTER COLUMN amount DROP NOT NULL;
