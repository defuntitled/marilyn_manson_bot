package repository

import (
	"context"
	"errors"
	"math"

	"github.com/jackc/pgx/v5"
	"marilyn_manson_bot/internal/model"
)

var (
	ErrUnavailable = errors.New("Чек или позиция недоступны")
	ErrCancelled   = errors.New("Чек отменён")
	ErrTaken       = errors.New("Позиция уже выбрана")
	ErrStale       = errors.New("Цена или название изменились. Проверьте обновлённую позицию")
	ErrUsername    = errors.New("Задайте публичный username в Telegram и повторите выбор")
	ErrAmount      = errors.New("Сумма должна помещаться в допустимый диапазон целых рублей")
	ErrLocked      = errors.New("В чеке уже выбрали позицию")
)

func (r *Receipts) edit(ctx context.Context, owner int64, id string, change func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rec, err := scanReceipt(tx.QueryRow(ctx, lockReceipt, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		if owner != rec.OwnerID {
			return ErrUnavailable
		}
		if err := recognized(rec); err != nil {
			return err
		}
		var claimed bool
		if err := tx.QueryRow(ctx, receiptHasChoices, id).Scan(&claimed); err != nil {
			return err
		}
		if claimed {
			return ErrLocked
		}
		return change(tx)
	})
}

func (r *Receipts) Cancel(ctx context.Context, owner int64, id string) error {
	return r.edit(ctx, owner, id, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, cancelReceipt, id)
		return err
	})
}

func (r *Receipts) CorrectItem(ctx context.Context, owner int64, id string, pos int, price int64, name string) error {
	return r.edit(ctx, owner, id, func(tx pgx.Tx) error {
		if price <= 0 || price%100 != 0 || price/100 > math.MaxInt32 {
			return ErrAmount
		}
		tag, err := tx.Exec(ctx, correctReceiptItem, id, pos, price, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrUnavailable
		}
		var total int64
		if err = tx.QueryRow(ctx, validateReceiptTotal, id).Scan(&total); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, bumpReceiptRevision, id)
		return err
	})
}

func recognized(r *model.Receipt) error {
	switch r.Status {
	case "recognized":
		return nil
	case "cancelled":
		return ErrCancelled
	default:
		return ErrUnavailable
	}
}

// ChooseItem serializes changes to one receipt. The debt and its source item
// commit together, so even a retry after payment cannot book the price again.
func (r *Receipts) ChooseItem(ctx context.Context, receiptID, itemID string, revision int32, user int64, username string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rec, err := scanReceipt(tx.QueryRow(ctx, lockReceipt, receiptID))
		if errors.Is(err, pgx.ErrNoRows) || user <= 0 {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		if err = recognized(rec); err != nil {
			return err
		}
		var price int64
		var taken bool
		err = tx.QueryRow(ctx, selectClaimItem, receiptID, itemID).Scan(&price, &taken)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		if taken {
			return ErrTaken
		}
		if rec.Revision != revision {
			return ErrStale
		}

		var debtID *string
		if user != rec.OwnerID {
			label, ok := model.NormalizeNickname("@" + username)
			if !ok {
				return ErrUsername
			}
			if price <= 0 || price%100 != 0 || price/100 > math.MaxInt32 {
				return ErrAmount
			}
			debt, err := addActiveDebt(ctx, tx, model.NewDebt(label, rec.OwnerID, int(price/100)))
			if err != nil {
				return err
			}
			debtID = &debt.DebtId
		}
		_, err = tx.Exec(ctx, saveClaim, receiptID, itemID, user, debtID)
		return err
	})
}
