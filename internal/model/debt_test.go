package model

import "testing"

func TestDebtSetPaid(t *testing.T) {
	d := NewDebt("@alex", 17, 100)
	if d.Status != 1 || d.Status.String() != "active" || d.Version != 1 || d.Currency != "RUB" {
		t.Fatalf("unexpected new debt: %+v", d)
	}
	d.SetPaid()
	if d.Status != 2 || d.Status.String() != "paid" || d.Amount != 100 {
		t.Fatalf("unexpected paid debt: %+v", d)
	}
}
