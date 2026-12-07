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
