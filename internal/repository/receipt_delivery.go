package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"marilyn_manson_bot/internal/model"
)

// Delivery holds the fenced reservation for a single Telegram operation.
type Delivery struct {
	model.Receipt
	ReplyID, Part, Offset, Attempt int
	Version                        int64
}

func (d Delivery) IsAck() bool { return d.ReplyID == 0 }

func (d Delivery) IsEdit() bool { return d.ReplyID != 0 && d.Part == 0 }

// A send without a recorded response is ambiguous after a crash. Retrying an
// edit is safe because it always targets the persisted chat and message ID.
func (r *Receipts) ClaimDelivery(ctx context.Context) (*Delivery, error) {
	var result *Delivery
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var d Delivery
		var state string
		err := tx.QueryRow(ctx, nextReceiptDelivery).Scan(&d.ID, &d.Status, &d.OwnerID, &d.ChatID, &d.MessageID, &d.ThreadID, &d.Revision, &d.ReplyID, &d.Part, &d.Offset, &d.Attempt, &d.Version, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if state == "sending" || d.Attempt >= 3 {
			_, err = tx.Exec(ctx, failReceiptDelivery, d.ID)
			return err
		}
		state = "sending"
		if d.IsEdit() {
			state = "editing"
		}
		if !d.IsAck() && d.Status == "recognized" {
			d.Items, err = readItems(ctx, tx, d.ID)
			if err != nil {
				return err
			}
		}
		d.Attempt++
		d.Version++
		_, err = tx.Exec(ctx, reserveReceiptDelivery, d.ID, state, d.Attempt, d.Version)
		result = &d
		return err
	})
	return result, err
}

type DeliveryResult struct {
	ReplyID, NextPart, NextOffset int
	Done, Failed                  bool
	RetryAfter                    time.Duration
}

func (r *Receipts) FinishDelivery(ctx context.Context, d Delivery, result DeliveryResult) error {
	state := "wait"
	attempts := 0
	switch {
	case result.Failed:
		state = "failed"
	case result.Done:
		state = "done"
	case result.RetryAfter > 0:
		attempts = d.Attempt
		if d.IsAck() {
			state = "ack"
		}
		if attempts >= 3 {
			state = "failed"
		}
	}
	_, err := r.pool.Exec(ctx, finishReceiptDelivery,
		d.ID, d.Version, state, result.ReplyID, result.NextPart, attempts, result.RetryAfter, result.NextOffset)
	return err
}
