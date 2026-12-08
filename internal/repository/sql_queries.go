package repository

const debtColumns = `debt_id, amount, currency, debtor_id, collector_id, status, created_ts, updated_ts, version`

const (
	listDebts = `SELECT ` + debtColumns + ` FROM public.debts
        WHERE collector_id = $1 AND status = 1 ORDER BY debtor_id`
	findDebt = `SELECT ` + debtColumns + ` FROM public.debts
        WHERE collector_id = $1 AND debtor_id = $2 AND status = 1`
	addDebt = `INSERT INTO public.debts (` + debtColumns + `)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
        ON CONFLICT (debtor_id, collector_id, status) WHERE status = 1
        DO UPDATE SET amount = debts.amount + EXCLUDED.amount,
                      version = debts.version + 1, updated_ts = now()
        RETURNING ` + debtColumns
	closeDebt = `UPDATE public.debts SET status = 2, version = version + 1, updated_ts = now()
        WHERE collector_id = $1 AND debt_id = $2 AND version = $3 AND status = 1`
)

const insertReceipt = `
INSERT INTO public.receipts(id,owner_telegram_id,chat_id,telegram_message_id,message_thread_id,file_id)
VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT (chat_id,telegram_message_id) DO NOTHING`

const nextReceiptJob = `
SELECT j.receipt_id::text,r.file_id,j.attempts,COALESCE(j.lease_until>clock_timestamp(),false)
FROM public.receipt_jobs j JOIN public.receipts r ON r.id=j.receipt_id
WHERE j.lease_until IS NOT NULL OR j.ready_at<=clock_timestamp()
ORDER BY (j.lease_until IS NOT NULL) DESC, j.ready_at,j.receipt_id
LIMIT 1 FOR UPDATE OF j`

const nextReceiptDelivery = `
SELECT id::text,status,owner_telegram_id,chat_id,telegram_message_id,message_thread_id,
       bot_reply_message_id,next_part,delivery_attempts,delivery_version,delivery_state
FROM public.receipts
WHERE deliver_at<=clock_timestamp()
  AND (delivery_state IN ('ack','sending','editing')
       OR (delivery_state='wait' AND status IN ('failed','recognized')))
ORDER BY deliver_at,id
LIMIT 1 FOR UPDATE SKIP LOCKED`

const enqueueReceipt = `
INSERT INTO public.receipt_jobs(receipt_id) VALUES ($1)`

const listOwnerReceipts = `
SELECT id::text,status FROM public.receipts
WHERE owner_telegram_id=$1
ORDER BY created_at DESC,id`

const getOwnerReceipt = `
SELECT id::text,status FROM public.receipts WHERE id=$1 AND owner_telegram_id=$2`

const getReceiptItems = `
SELECT name,price_minor FROM public.receipt_items
WHERE receipt_id=$1
ORDER BY position`

const lockReceiptQueue = `
SELECT pg_try_advisory_xact_lock(811745093)`

const leaseReceiptJob = `
UPDATE public.receipt_jobs SET attempts=$2,lease_until=clock_timestamp()+$3::interval
WHERE receipt_id=$1`

const markReceiptProcessing = `
UPDATE public.receipts SET status='processing',updated_at=now() WHERE id=$1`

const checkReceiptLease = `
SELECT attempts=$2 AND COALESCE(lease_until>clock_timestamp(),false) FROM public.receipt_jobs
WHERE receipt_id=$1
FOR UPDATE`

const retryReceiptJob = `
UPDATE public.receipt_jobs SET lease_until=NULL,ready_at=now()+$2::interval
WHERE receipt_id=$1`

const markReceiptPending = `
UPDATE public.receipts SET status='pending',updated_at=now() WHERE id=$1`

const insertReceiptItem = `
INSERT INTO public.receipt_items(receipt_id,position,name,price_minor) VALUES($1,$2,$3,$4)`

const setReceiptOutcome = `
UPDATE public.receipts SET status=$2,error_code=NULLIF($3,''),updated_at=now()
WHERE id=$1`

const deleteReceiptJob = `
DELETE FROM public.receipt_jobs WHERE receipt_id=$1`

const failReceiptDelivery = `
UPDATE public.receipts SET delivery_state='failed' WHERE id=$1`

const reserveReceiptDelivery = `
UPDATE public.receipts SET delivery_state=$2,delivery_attempts=$3,delivery_version=$4,deliver_at=now()+interval '2 minutes'
WHERE id=$1`

const finishReceiptDelivery = `
UPDATE public.receipts SET delivery_state=$3,bot_reply_message_id=$4,
next_part=$5,delivery_attempts=$6,deliver_at=now()+$7::interval
WHERE id=$1 AND delivery_version=$2 AND delivery_state IN ('sending','editing')`
