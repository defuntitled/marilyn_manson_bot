package repository

import (
	"context"
	"errors"
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"marilyn_manson_bot/internal/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TEST_DATABASE_URL points to a disposable database with both Goose migrations applied.
func testPool(t *testing.T, size int32) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	cfg.MaxConns = size
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, ctx
}

func TestConcurrentAddAndClose(t *testing.T) {
	pool, ctx := testPool(t, 4)
	repo := NewDebtRepo(pool)
	// Unique label for this run, including when tests share a database.
	label := "@t" + uuid.NewString()[:8]
	const owner int64 = 101
	t.Cleanup(func() {
		_, err := pool.Exec(ctx, "DELETE FROM public.debts WHERE debtor_id=$1 AND collector_id=$2", label, owner)
		if err != nil {
			t.Error(err)
		}
	})
	const writers = 12
	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.AddDebt(ctx, model.NewDebt(label, owner, 10))
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := repo.GetDebtByCollectorAndDebtor(ctx, owner, label)
	if err != nil || d == nil || d.Amount != writers*10 || d.Version != writers {
		t.Fatalf("unexpected total: %+v, %v", d, err)
	}
	for _, attempt := range []struct {
		owner   int64
		version int
	}{{owner + 1, d.Version}, {owner, d.Version - 1}} {
		if err := repo.CloseDebt(ctx, attempt.owner, d.DebtId, attempt.version); !errors.Is(err, ErrConflict) {
			t.Fatalf("expected a close conflict, got %v", err)
		}
	}
	if _, err := repo.AddDebt(ctx, model.NewDebt(label, owner, math.MaxInt32)); err == nil {
		t.Fatal("accepted an overflowing total")
	}
	if err := repo.CloseDebt(ctx, owner, d.DebtId, d.Version); err != nil {
		t.Fatal(err)
	}
	var amount, status, version int
	if err := pool.QueryRow(ctx, "SELECT amount, status, version FROM public.debts WHERE debt_id=$1", d.DebtId).Scan(&amount, &status, &version); err != nil {
		t.Fatal(err)
	}
	if amount != writers*10 || status != 2 || version != writers+1 {
		t.Fatalf("paid row: amount=%d status=%d version=%d", amount, status, version)
	}
	if err := repo.CloseDebt(ctx, owner, d.DebtId, version); !errors.Is(err, ErrConflict) {
		t.Fatalf("second close: %v", err)
	}
	next, err := repo.AddDebt(ctx, model.NewDebt(label, owner, 5))
	if err != nil || next.DebtId == d.DebtId || next.Amount != 5 || next.Version != 1 {
		t.Fatalf("new active debt: %+v, %v", next, err)
	}
}

func TestCommitFailureReleasesOnlyConnection(t *testing.T) {
	pool, ctx := testPool(t, 1)
	repo := NewDebtRepo(pool)
	// A deferred trigger raises only at commit, after INSERT ... RETURNING.
	// The trigger is limited to this fixture and removed in cleanup.
	d := model.NewDebt("@commitfailure", int64(uuid.New().ID())+1, 1)
	name := "fail_commit_" + d.DebtId[:8]
	_, err := pool.Exec(ctx, "CREATE FUNCTION public."+name+`() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'test deferred failure'; END; $$`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := pool.Exec(ctx, "DROP FUNCTION public."+name+"() CASCADE")
		if err != nil {
			t.Error(err)
		}
	})
	_, err = pool.Exec(ctx, "CREATE CONSTRAINT TRIGGER "+name+
		" AFTER INSERT ON public.debts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.debt_id = '"+
		d.DebtId+"') EXECUTE FUNCTION public."+name+"()")
	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.AddDebt(ctx, d)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "P0001" {
		t.Fatalf("expected deferred commit error, got %v", err)
	}
	if err := repo.CloseDebt(ctx, d.CollectorId, d.DebtId, d.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict after rollback, got %v", err)
	}
	debt, err := repo.GetDebtByCollectorAndDebtor(ctx, d.CollectorId, d.DebtorId)
	if err != nil || debt != nil {
		t.Fatalf("failed transaction visible or connection unavailable: %+v, %v", debt, err)
	}
}
