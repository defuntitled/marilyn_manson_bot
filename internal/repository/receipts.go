package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"marilyn_manson_bot/internal/model"
)

type Receipts struct{ pool *pgxpool.Pool }

func NewReceipts(pool *pgxpool.Pool) *Receipts { return &Receipts{pool: pool} }

// Submit inserts both records or neither. Redelivered Telegram messages reuse
// the original request, including its acknowledgement and its owner.
func (r *Receipts) Submit(ctx context.Context, s model.ReceiptSource) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		id := uuid.NewString()
		tag, err := tx.Exec(ctx, insertReceipt, id, s.OwnerID, s.ChatID, s.MessageID, s.ThreadID, s.FileID, s.PhotoMessageID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, enqueueReceipt, id)
		return err
	})
}

func (r *Receipts) List(ctx context.Context, owner int64) ([]model.Receipt, error) {
	rows, err := r.pool.Query(ctx, listOwnerReceipts, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Receipt, error) {
		var rec model.Receipt
		err := row.Scan(&rec.ID, &rec.Status)
		return rec, err
	})
}

func (r *Receipts) Get(ctx context.Context, owner int64, id string) (*model.Receipt, error) {
	return r.readReceipt(ctx, getOwnerReceipt, id, owner)
}

// Shared is only called after verifying the private share token.
func (r *Receipts) Shared(ctx context.Context, id string) (*model.Receipt, error) {
	return r.readReceipt(ctx, getSharedReceipt, id)
}

// ForButton reloads the view after a verified callback. Group views belong to
// their source chat. Signed private views are issued to the owner or via Shared.
func (r *Receipts) ForButton(ctx context.Context, id string, chat, user int64) (*model.Receipt, error) {
	return r.readReceipt(ctx, getButtonReceipt, id, chat, user)
}

func scanReceipt(row pgx.Row) (*model.Receipt, error) {
	var rec model.Receipt
	err := row.Scan(&rec.ID, &rec.Status, &rec.OwnerID, &rec.ChatID, &rec.ThreadID, &rec.Revision)
	return &rec, err
}

func (r *Receipts) readReceipt(ctx context.Context, query string, args ...any) (*model.Receipt, error) {
	var rec *model.Receipt
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		rec, err = scanReceipt(tx.QueryRow(ctx, query, args...))
		if err != nil {
			return err
		}
		if rec.Status == "recognized" {
			rec.Items, err = readItems(ctx, tx, rec.ID)
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return rec, err
}

type itemQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readItems(ctx context.Context, db itemQuerier, id string) ([]model.ReceiptItem, error) {
	rows, err := db.Query(ctx, getReceiptItems, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[model.ReceiptItem])
}

type ReceiptJob struct {
	ID, FileID string
	Attempt    int
}

func (r *Receipts) Claim(ctx context.Context, lease time.Duration) (*ReceiptJob, error) {
	var claimed *ReceiptJob
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Serialize selection even when the queue has no leased row to lock.
		var locked bool
		if err := tx.QueryRow(ctx, lockReceiptQueue).Scan(&locked); err != nil || !locked {
			return err
		}
		var job ReceiptJob
		var active bool
		err := tx.QueryRow(ctx, nextReceiptJob).Scan(&job.ID, &job.FileID, &job.Attempt, &active)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || active {
			return err
		}
		if job.Attempt == 3 {
			return finishReceipt(ctx, tx, job.ID, "failed", "attempts_exhausted")
		}
		job.Attempt++
		if _, err = tx.Exec(ctx, leaseReceiptJob, job.ID, job.Attempt, lease); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, markReceiptProcessing, job.ID); err != nil {
			return err
		}
		claimed = &job
		return nil
	})
	return claimed, err
}

// Resolve fences old results with the attempt number and database lease.
func (r *Receipts) Resolve(ctx context.Context, job ReceiptJob, items []model.ReceiptItem, code string, retry bool) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var valid bool
		err := tx.QueryRow(ctx, checkReceiptLease, job.ID, job.Attempt).Scan(&valid)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || !valid {
			return err
		}
		if code != "" {
			if retry && job.Attempt < 3 {
				backoff := time.Second << (job.Attempt - 1)
				if _, err = tx.Exec(ctx, retryReceiptJob, job.ID, backoff); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, markReceiptPending, job.ID)
				return err
			}
			return finishReceipt(ctx, tx, job.ID, "failed", code)
		}
		if len(items) == 0 {
			return errors.New("empty recognition result")
		}
		for i, item := range items {
			if _, err = tx.Exec(ctx, insertReceiptItem, job.ID, i+1, item.Name, item.PriceMinor); err != nil {
				return err
			}
		}
		return finishReceipt(ctx, tx, job.ID, "recognized", "")
	})
}

func finishReceipt(ctx context.Context, tx pgx.Tx, id, status, code string) error {
	// A waiting delivery becomes eligible through status in the same commit.
	if _, err := tx.Exec(ctx, setReceiptOutcome, id, status, code); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, deleteReceiptJob, id)
	return err
}
