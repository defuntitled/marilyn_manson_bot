package repository

import (
	"context"
	"errors"

	"marilyn_manson_bot/internal/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrConflict = errors.New("debt changed concurrently")

type DebtRepository interface {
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
	rows, err := r.pool.Query(ctx, addDebt, d.DebtId, d.Amount, d.Currency, d.DebtorId,
		d.CollectorId, d.Status, d.CreatedTs, d.UpdatedTs, d.Version)
	if err != nil {
		return nil, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByName[model.Debt])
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
