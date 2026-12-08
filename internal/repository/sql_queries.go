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

const listPrivateActive = `SELECT d.debtor_id,d.amount,
 ARRAY(SELECT DISTINCT i.claimed_by_telegram_id FROM public.receipt_items i
       WHERE i.debt_id=d.debt_id ORDER BY i.claimed_by_telegram_id)
 FROM public.debts d WHERE d.collector_id=$1 AND d.status=1 ORDER BY d.debtor_id`
const listGroupActive = `SELECT (array_agg(d.debtor_id ORDER BY d.created_ts DESC,d.debt_id))[1] AS label,
 (sum(i.price_minor)/100)::bigint, ARRAY[i.claimed_by_telegram_id]
 FROM public.receipts r JOIN public.receipt_items i ON i.receipt_id=r.id
 JOIN public.debts d ON d.debt_id=i.debt_id
 WHERE r.owner_telegram_id=$1 AND r.chat_id=$2 AND d.collector_id=$1 AND d.status=1
 GROUP BY i.claimed_by_telegram_id ORDER BY label,i.claimed_by_telegram_id`

// Receipt claims follow the Telegram account across nickname changes. Only the
// remainder of a matching nickname's active balance comes from manual entries.
const listOwed = `WITH portions AS (
    SELECT d.collector_id, i.price_minor / 100 AS amount
    FROM public.receipt_items i JOIN public.debts d ON d.debt_id = i.debt_id
    WHERE i.claimed_by_telegram_id = $1 AND d.status = 1
    UNION ALL
    SELECT d.collector_id, d.amount - COALESCE((
        SELECT SUM(i.price_minor) / 100 FROM public.receipt_items i WHERE i.debt_id = d.debt_id
    ), 0) AS amount
    FROM public.debts d WHERE d.debtor_id = $2 AND d.status = 1
)
SELECT collector_id, SUM(amount)::bigint AS total FROM portions
WHERE collector_id <> $1 AND amount > 0
GROUP BY collector_id ORDER BY total DESC, collector_id`

const deleteLegacyDebt = `DELETE FROM public.debts WHERE collector_id=$1 AND status=1
 AND encode(sha256(convert_to(debt_id,'UTF8')),'hex')=$2`
const deleteManualDebt = `DELETE FROM public.debts WHERE collector_id=$1 AND debt_id=$2 AND status=1`

const insertReceipt = `
INSERT INTO public.receipts(id,owner_telegram_id,chat_id,telegram_message_id,message_thread_id,file_id,photo_message_id)
VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7::integer,0))
ON CONFLICT DO NOTHING`

const nextReceiptJob = `
SELECT j.receipt_id::text,r.file_id,j.attempts,COALESCE(j.lease_until>clock_timestamp(),false)
FROM public.receipt_jobs j JOIN public.receipts r ON r.id=j.receipt_id
WHERE j.lease_until IS NOT NULL OR j.ready_at<=clock_timestamp()
ORDER BY (j.lease_until IS NOT NULL) DESC, j.ready_at,j.receipt_id
LIMIT 1 FOR UPDATE OF j`

const nextReceiptDelivery = `
SELECT id::text,CASE WHEN cancelled_at IS NULL THEN status ELSE 'cancelled' END,owner_telegram_id,chat_id,telegram_message_id,message_thread_id,revision,
       bot_reply_message_id,next_part,published_items,delivery_attempts,delivery_version,delivery_state
FROM public.receipts
WHERE deliver_at<=clock_timestamp()
  AND (delivery_state IN ('ack','sending','editing')
       OR (delivery_state='wait' AND status IN ('failed','recognized')))
ORDER BY deliver_at,id
LIMIT 1 FOR UPDATE SKIP LOCKED`

const enqueueReceipt = `
INSERT INTO public.receipt_jobs(receipt_id) VALUES ($1)`

const listOwnerReceipts = `
SELECT id::text,CASE WHEN cancelled_at IS NULL THEN status ELSE 'cancelled' END FROM public.receipts
WHERE owner_telegram_id=$1
ORDER BY created_at DESC,id`

const receiptFields = `id::text,CASE WHEN cancelled_at IS NULL THEN status ELSE 'cancelled' END,
    owner_telegram_id,chat_id,message_thread_id,revision`
const getOwnerReceipt = "SELECT " + receiptFields + " FROM public.receipts WHERE id=$1 AND owner_telegram_id=$2"
const getSharedReceipt = "SELECT " + receiptFields + " FROM public.receipts WHERE id=$1 AND chat_id=owner_telegram_id AND status='recognized' AND cancelled_at IS NULL"
const getButtonReceipt = "SELECT " + receiptFields + ` FROM public.receipts WHERE id=$1
 AND (chat_id=$2 OR ($2=$3 AND (owner_telegram_id=$3 OR chat_id=owner_telegram_id)))`
const lockReceipt = "SELECT " + receiptFields + " FROM public.receipts WHERE id=$1 FOR UPDATE"

const getReceiptItems = `
SELECT name,price_minor,id::text,COALESCE(claimed_by_telegram_id,0) FROM public.receipt_items
WHERE receipt_id=$1
ORDER BY position`

const selectClaimItem = `SELECT price_minor, claimed_by_telegram_id IS NOT NULL
 FROM public.receipt_items WHERE receipt_id=$1 AND id=$2`
const saveClaim = `UPDATE public.receipt_items SET claimed_by_telegram_id=$3, debt_id=$4
 WHERE receipt_id=$1 AND id=$2`

const receiptHasChoices = `SELECT EXISTS(SELECT 1 FROM public.receipt_items WHERE receipt_id=$1 AND claimed_by_telegram_id IS NOT NULL)`
const correctReceiptItem = `UPDATE public.receipt_items SET name=$4,price_minor=$3 WHERE receipt_id=$1 AND position=$2`
const validateReceiptTotal = `SELECT sum(price_minor)::bigint FROM public.receipt_items WHERE receipt_id=$1`
const bumpReceiptRevision = `UPDATE public.receipts SET revision=revision+1 WHERE id=$1`
const cancelReceipt = `UPDATE public.receipts SET cancelled_at=now(), revision=revision+1 WHERE id=$1`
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
next_part=$5,published_items=$8,delivery_attempts=$6,deliver_at=now()+$7::interval
WHERE id=$1 AND delivery_version=$2 AND delivery_state IN ('sending','editing')`
