package repository

import (
	"errors"
	"marilyn_manson_bot/internal/model"
	"testing"
)

func TestReceiptListsAndManualDeletion(t *testing.T) {
	f := claims(t)
	d := NewDebtRepo(f.pool)
	boris := f.owner + 7
	manual, err := d.AddDebt(f.ctx, model.NewDebt("@boris", f.owner, 100))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteManual(f.ctx, boris, manual.DebtId); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	selectFor := func(chat, price, user int64, nick string) {
		t.Helper()
		id, items := f.receipt(t, chat, price*100)
		if err := f.receipts.ChooseItem(f.ctx, id, items[0], 1, user, nick); err != nil {
			t.Fatal(err)
		}
	}
	selectFor(-f.owner, 90, boris, "Boris")
	if err := d.DeleteManual(f.ctx, f.owner, manual.DebtId); !errors.Is(err, ErrReceiptLinked) {
		t.Fatal(err)
	}
	selectFor(-f.owner, 40, boris, "Boris")
	selectFor(-f.owner-1, 60, boris, "Boris")
	// A second Telegram account later uses the same public nickname.
	selectFor(-f.owner, 5, boris+1, "Boris")
	all, err := d.ListActive(f.ctx, f.owner, f.owner)
	if err != nil || len(all) != 1 || all[0].Amount != 295 || len(all[0].Participants) != 2 {
		t.Fatal(all, err)
	}
	first, err := d.ListActive(f.ctx, f.owner, -f.owner)
	if err != nil || len(first) != 2 || first[0].Amount != 130 || first[0].Participants[0] != boris || first[1].Amount != 5 || first[1].Participants[0] != boris+1 {
		t.Fatal(first, err)
	}
	second, err := d.ListActive(f.ctx, f.owner, -f.owner-1)
	if err != nil || len(second) != 1 || second[0].Amount != 60 {
		t.Fatal(second, err)
	}
	active, err := d.GetDebtByCollectorAndDebtor(f.ctx, f.owner, "@boris")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CloseDebt(f.ctx, f.owner, active.DebtId, active.Version); err != nil {
		t.Fatal(err)
	}
	newDebt, err := d.AddDebt(f.ctx, model.NewDebt("@boris", f.owner, 1))
	if err != nil {
		t.Fatal(err)
	}
	after, err := d.ListActive(f.ctx, f.owner, -f.owner)
	if err != nil || len(after) != 0 {
		t.Fatal(after, err)
	}
	if err := d.DeleteManual(f.ctx, f.owner, newDebt.DebtId); err != nil {
		t.Fatal(err)
	}
	after, err = d.ListActive(f.ctx, f.owner, f.owner)
	if err != nil || len(after) != 0 {
		t.Fatal(after, err)
	}
}

func TestEditAndClaimSerialize(t *testing.T) {
	f := claims(t)
	for _, cancel := range []bool{false, true} {
		id, items := f.receipt(t, -f.owner, 9000)
		edit := func(owner int64) error {
			if cancel {
				return f.receipts.Cancel(f.ctx, owner, id)
			}
			return f.receipts.CorrectItem(f.ctx, owner, id, 1, 8000, "Кофе")
		}
		if err := edit(f.owner + 1); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- edit(f.owner) }()
		choice := f.receipts.ChooseItem(f.ctx, id, items[0], 1, f.owner+1, "guest")
		change := <-result
		if choice == nil {
			if !errors.Is(change, ErrLocked) {
				t.Fatal(change)
			}
		} else if change != nil || (cancel && !errors.Is(choice, ErrCancelled)) || (!cancel && !errors.Is(choice, ErrStale)) {
			t.Fatal(change, choice)
		}
	}
	id, items := f.receipt(t, f.owner, 9000)
	if err := f.receipts.Cancel(f.ctx, f.owner, id); err != nil {
		t.Fatal(err)
	}
	if r, err := f.receipts.Shared(f.ctx, id); r != nil || err != nil {
		t.Fatal(r, err)
	}
	if err := f.receipts.ChooseItem(f.ctx, id, items[0], 1, f.owner+1, "Boris"); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
	if err := f.receipts.CorrectItem(f.ctx, f.owner, id, 1, 8000, "Кофе"); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
}
