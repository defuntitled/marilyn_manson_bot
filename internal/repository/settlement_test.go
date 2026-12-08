package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"marilyn_manson_bot/internal/model"
)

type claimFixture struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	receipts *Receipts
	owner    int64
}

func claims(t *testing.T) claimFixture {
	t.Helper()
	pool, ctx := testPool(t, 6)
	f := claimFixture{ctx, pool, NewReceipts(pool), int64(uuid.New().ID()) + 100}
	t.Cleanup(func() {
		for _, q := range []string{"DELETE FROM receipts WHERE owner_telegram_id=$1", "DELETE FROM debts WHERE collector_id=$1"} {
			if _, err := pool.Exec(ctx, q, f.owner); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}
func (f claimFixture) receipt(t *testing.T, chat int64, prices ...int64) (string, []string) {
	t.Helper()
	id := uuid.NewString()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO receipts(id,owner_telegram_id,chat_id,telegram_message_id,file_id,status,delivery_state)
 VALUES ($1,$2,$3,$4,'file','recognized','done')`, id, f.owner, chat, int(uuid.New().ID()>>1))
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for i, p := range prices {
		var item string
		err = f.pool.QueryRow(f.ctx, "INSERT INTO receipt_items(receipt_id,position,name,price_minor) VALUES($1,$2,'Чай',$3) RETURNING id::text", id, i+1, p).Scan(&item)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	return id, items
}

func TestClaimAndManualAdd(t *testing.T) {
	f := claims(t)
	r := NewDebtRepo(f.pool)
	id, items := f.receipt(t, -f.owner, 9000, 9000, 9000)
	add := func(amount int) error {
		_, err := r.AddDebt(f.ctx, model.NewDebt("@boris", f.owner, amount))
		return err
	}
	if err := add(100); err != nil {
		t.Fatal(err)
	}
	choose := func(i int, user int64) error { return f.receipts.ChooseItem(f.ctx, id, items[i], 1, user, "Boris") }
	if err := choose(0, f.owner+1); err != nil {
		t.Fatal(err)
	}
	current := func(want int) *model.Debt {
		t.Helper()
		d, err := r.GetDebtByCollectorAndDebtor(f.ctx, f.owner, "@boris")
		if err != nil || d == nil || d.Amount != want {
			t.Fatalf("want %d got %+v %v", want, d, err)
		}
		return d
	}
	current(190)
	results := make(chan error, 3)
	go func() { results <- add(10) }()
	for _, u := range []int64{f.owner + 1, f.owner + 2} {
		go func(user int64) { results <- choose(1, user) }(u)
	}
	duplicates := 0
	for i := 0; i < 3; i++ {
		if err := <-results; errors.Is(err, ErrTaken) {
			duplicates++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if duplicates != 1 {
		t.Fatal("expected one winner")
	}
	if err := choose(2, f.owner); err != nil {
		t.Fatal(err)
	}
	d := current(290)
	if err := r.CloseDebt(f.ctx, f.owner, d.DebtId, d.Version); err != nil {
		t.Fatal(err)
	}
	if err := NewReceipts(f.pool).ChooseItem(f.ctx, id, items[0], 1, f.owner+1, "Boris"); !errors.Is(err, ErrTaken) {
		t.Fatal(err)
	}
	if ds, err := r.GetDebtsByCollector(f.ctx, f.owner); err != nil || len(ds) != 0 {
		t.Fatal(ds, err)
	}
}

func TestClaimRollback(t *testing.T) {
	f := claims(t)
	r := NewDebtRepo(f.pool)
	id, items := f.receipt(t, -f.owner, 9000, 91, math.MaxInt32*100+100)
	choose := func(i int, label string) error {
		return f.receipts.ChooseItem(f.ctx, id, items[i], 1, f.owner+1, label)
	}
	for _, tc := range []struct {
		i     int
		label string
		want  error
	}{{0, "", ErrUsername}, {1, "alice", ErrAmount}, {2, "alice", ErrAmount}} {
		if err := choose(tc.i, tc.label); !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
	if _, err := r.AddDebt(f.ctx, model.NewDebt("@boris", f.owner, math.MaxInt32)); err != nil {
		t.Fatal(err)
	}
	if err := choose(0, "boris"); err == nil {
		t.Fatal("accepted overflow")
	}
	// Fail only this fixture's row after the debt upsert.
	constraint := "reject_" + uuid.NewString()[:8]
	_, err := f.pool.Exec(f.ctx, fmt.Sprintf("ALTER TABLE receipt_items ADD CONSTRAINT %s CHECK (id <> '%s' OR claimed_by_telegram_id IS NULL) NOT VALID", constraint, items[0]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := f.pool.Exec(f.ctx, "ALTER TABLE receipt_items DROP CONSTRAINT "+constraint); err != nil {
			t.Error(err)
		}
	})
	if err := choose(0, "alice"); err == nil {
		t.Fatal("expected item failure")
	}
	rec, err := f.receipts.Get(f.ctx, f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range rec.Items {
		if it.ClaimedBy != 0 {
			t.Fatal(it)
		}
	}
	ds, err := r.GetDebtsByCollector(f.ctx, f.owner)
	if err != nil || len(ds) != 1 || ds[0].Amount != math.MaxInt32 {
		t.Fatal(ds, err)
	}
}
