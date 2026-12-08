-- +goose Up
ALTER TABLE public.receipts
    ADD COLUMN photo_message_id INTEGER CHECK (photo_message_id > 0),
    ADD COLUMN published_items INTEGER NOT NULL DEFAULT 0 CHECK (published_items >= 0),
    ADD COLUMN revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0),
    ADD COLUMN cancelled_at TIMESTAMPTZ;
CREATE UNIQUE INDEX receipts_group_photo ON public.receipts (chat_id, photo_message_id)
    WHERE photo_message_id IS NOT NULL;
ALTER TABLE public.receipt_items
    ADD COLUMN claimed_by_telegram_id BIGINT CHECK (claimed_by_telegram_id > 0),
    ADD COLUMN debt_id TEXT REFERENCES public.debts(debt_id) ON DELETE RESTRICT,
    ADD CONSTRAINT claim_has_participant CHECK (debt_id IS NULL OR claimed_by_telegram_id IS NOT NULL);
CREATE INDEX receipt_items_debt ON public.receipt_items (debt_id) WHERE debt_id IS NOT NULL;

-- +goose Down
-- +goose StatementBegin
DO $guard$
BEGIN
    LOCK TABLE public.receipts, public.receipt_items IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM public.receipt_items WHERE claimed_by_telegram_id IS NOT NULL)
       OR EXISTS (SELECT FROM public.receipts WHERE revision > 1 OR cancelled_at IS NOT NULL) THEN
        RAISE EXCEPTION 'Receipt choices or corrections exist: roll back the application and retain schema version 4';
    END IF;
END;
$guard$;
-- +goose StatementEnd
ALTER TABLE public.receipt_items DROP COLUMN debt_id, DROP COLUMN claimed_by_telegram_id;
ALTER TABLE public.receipts DROP COLUMN cancelled_at, DROP COLUMN revision, DROP COLUMN published_items, DROP COLUMN photo_message_id;
