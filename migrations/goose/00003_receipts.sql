-- +goose Up
CREATE TABLE public.receipts (
    id UUID PRIMARY KEY,
    owner_telegram_id BIGINT NOT NULL,
    chat_id BIGINT NOT NULL,
    telegram_message_id BIGINT NOT NULL,
    message_thread_id BIGINT NOT NULL DEFAULT 0,
    file_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','processing','recognized','failed')),
    error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    bot_reply_message_id BIGINT NOT NULL DEFAULT 0,
    delivery_state TEXT NOT NULL DEFAULT 'ack' CHECK (delivery_state IN ('ack','wait','sending','editing','done','failed')),
    next_part INTEGER NOT NULL DEFAULT 0,
    delivery_version BIGINT NOT NULL DEFAULT 0,
    delivery_attempts INTEGER NOT NULL DEFAULT 0,
    deliver_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (chat_id, telegram_message_id)
);
CREATE INDEX receipts_owner_created ON public.receipts (owner_telegram_id, created_at DESC);
CREATE INDEX receipts_delivery ON public.receipts (deliver_at) WHERE delivery_state IN ('ack','wait','sending','editing');

CREATE TABLE public.receipt_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    receipt_id UUID NOT NULL REFERENCES public.receipts ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position > 0),
    name TEXT NOT NULL CHECK (name <> ''),
    price_minor BIGINT NOT NULL CHECK (price_minor > 0),
    UNIQUE (receipt_id, position)
);

CREATE TABLE public.receipt_jobs (
    receipt_id UUID PRIMARY KEY REFERENCES public.receipts ON DELETE CASCADE,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 3),
    ready_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ
);
CREATE INDEX receipt_jobs_ready ON public.receipt_jobs (ready_at);
CREATE UNIQUE INDEX receipt_jobs_one_active ON public.receipt_jobs ((true)) WHERE lease_until IS NOT NULL;

-- +goose Down
DROP TABLE public.receipt_jobs, public.receipt_items, public.receipts;
