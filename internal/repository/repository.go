package repository

import (
	"context"
	"errors"
	"strings"

	"marilyn_manson_bot/internal/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrConflict = errors.New("debt changed concurrently")

var ErrReceiptLinked = errors.New("debt contains receipt items")

type DebtRepository interface {
	ListActive(context.Context, int64, int64) ([]model.DebtListEntry, error)
	ListOwed(ctx context.Context, debtorID int64, nickname string) ([]model.CreditorBalance, error)
	DeleteManual(context.Context, int64, string) error
	GetDebtsByCollector(context.Context, int64) ([]model.Debt, error)
	GetDebtByCollectorAndDebtor(context.Context, int64, string) (*model.Debt, error)
	AddDebt(context.Context, *model.Debt) (*model.Debt, error)
	CloseDebt(ctx context.Context, collector int64, debtID string, version int) error
}

type debtRepository struct {
	pool *pgxpool.Pool
}

func NewDebtRepo(pool *pgxpool.Pool) *debtRepository {
	return &debtRepository{pool: pool}
}

func (r *debtRepository) GetDebtsByCollector(ctx context.Context, collector int64) ([]model.Debt, error) {
	rows, err := r.pool.Query(ctx, listDebts, collector)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[model.Debt])
}

func (r *debtRepository) GetDebtByCollectorAndDebtor(ctx context.Context, collector int64, debtor string) (*model.Debt, error) {
	rows, err := r.pool.Query(ctx, findDebt, collector, debtor)
	if err != nil {
		return nil, err
	}
	debt, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByName[model.Debt])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return debt, err
}

func (r *debtRepository) AddDebt(ctx context.Context, d *model.Debt) (*model.Debt, error) {
	return addActiveDebt(ctx, r.pool, d)
}

func addActiveDebt(ctx context.Context, db itemQuerier, d *model.Debt) (*model.Debt, error) {
	rows, err := db.Query(ctx, addDebt, d.DebtId, d.Amount, d.Currency, d.DebtorId,
		d.CollectorId, d.Status, d.CreatedTs, d.UpdatedTs, d.Version)
	if err != nil {
		return nil, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByName[model.Debt])
}

func (r *debtRepository) ListActive(ctx context.Context, owner, chat int64) ([]model.DebtListEntry, error) {
	query := listPrivateActive
	args := []any{owner}
	if chat != owner {
		query = listGroupActive
		args = append(args, chat)
	}
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[model.DebtListEntry])
}

func (r *debtRepository) ListOwed(ctx context.Context, debtorID int64, nickname string) ([]model.CreditorBalance, error) {
	rows, err := r.pool.Query(ctx, listOwed, debtorID, nickname)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[model.CreditorBalance])
}

func (r *debtRepository) DeleteManual(ctx context.Context, owner int64, id string) error {
	query := deleteManualDebt
	if digest, ok := strings.CutPrefix(id, "~"); ok {
		query = deleteLegacyDebt
		id = digest
	}
	tag, err := r.pool.Exec(ctx, query, owner, id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001") && pgErr.ConstraintName == "receipt_items_debt_id_fkey" {
		return ErrReceiptLinked
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func (r *debtRepository) CloseDebt(ctx context.Context, collector int64, debtID string, version int) error {
	tag, err := r.pool.Exec(ctx, closeDebt, collector, debtID, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
