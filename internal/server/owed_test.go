package server

import (
	"context"
	"strings"
	"testing"
	"time"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
)

type owedDebts struct {
	repository.DebtRepository
	userID   int64
	nickname string
	balances []model.CreditorBalance
}

func (d *owedDebts) ListOwed(_ context.Context, userID int64, nickname string) ([]model.CreditorBalance, error) {
	d.userID, d.nickname = userID, nickname
	return d.balances, nil
}

func TestOwedCommandAndButton(t *testing.T) {
	debts := &owedDebts{balances: []model.CreditorBalance{
		{CollectorID: 11, Amount: 150}, {CollectorID: 12, Amount: 70}, {CollectorID: 13, Amount: 20},
	}}
	f := &testTelegram{receiptFixture: receiptFixture{t: t}, profiles: map[string]tele.Chat{
		"11": {Username: "Anna"}, "12": {FirstName: "A & B"},
	}}
	f.registerBot(debts, false)
	m := tele.Message{ID: 1, Sender: &tele.User{ID: 8, Username: "Alex"}, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: 8}}
	f.command(m, "/help")
	button := sentMenu(t, f.last("sendMessage")).ReplyKeyboard[0][1].Text
	if button != "Кому я должен" {
		t.Fatal(button)
	}
	for _, cmd := range []string{button, "/owe"} {
		got := f.command(m, cmd)
		want := "Вы должны:\n" +
			"<a href=\"tg://user?id=11\">@Anna</a> 150 RUB\n" +
			"<a href=\"tg://user?id=12\">A &amp; B</a> 70 RUB\n" +
			"<a href=\"tg://user?id=13\">ID 13</a> 20 RUB\n"
		if got != want || debts.userID != m.Sender.ID || debts.nickname != "@alex" || f.last("sendMessage")["parse_mode"] != "HTML" {
			t.Fatal(got, debts)
		}
	}
	debts.balances = nil
	if got := f.command(m, "/owe"); got != "Долгов нет" {
		t.Fatal(got)
	}
	m.Sender.Username = ""
	if got := f.command(m, "/owe"); !strings.Contains(got, "По чекам долгов нет") || debts.nickname != "" {
		t.Fatal(got, debts)
	}
	debts.userID = 0
	if got := f.command(m, "/owe @alex"); !strings.Contains(got, "без аргументов") || debts.userID != 0 {
		t.Fatal(got)
	}
	m.Chat = &tele.Chat{ID: -15, Type: tele.ChatSuperGroup}
	m.ThreadID = 30
	if got := f.command(m, "/owe@bill_bot"); !strings.Contains(got, "личном чате") || debts.userID != 0 {
		t.Fatal(got)
	}
	if _, ok := f.last("sendMessage")["message_thread_id"]; ok {
		t.Fatal("sent the private-chat hint to an ordinary reply chain as a forum topic")
	}
}

func TestCreditorProfileLookupsStop(t *testing.T) {
	balances := []model.CreditorBalance{{CollectorID: 11, Amount: 100}, {CollectorID: 12, Amount: 50}}
	check := func(entries []model.DebtListEntry) {
		t.Helper()
		if len(entries) != 2 || entries[0].Nickname != "ID 11" || entries[1].Nickname != "ID 12" || entries[1].Amount != 50 {
			t.Fatal(entries)
		}
	}
	calls := 0
	check(creditorEntries(context.Background(), balances, func(id int64) (*tele.Chat, error) {
		calls++
		return nil, tele.FloodError{RetryAfter: 30}
	}))
	if calls != 1 {
		t.Fatal("continued to query Telegram after rate limiting")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	done := make(chan []model.DebtListEntry, 1)
	go func() {
		done <- creditorEntries(ctx, balances, func(id int64) (*tele.Chat, error) {
			cancel()
			<-release
			return nil, nil
		})
	}()
	select {
	case entries := <-done:
		check(entries)
	case <-time.After(time.Second):
		t.Fatal("a stalled profile lookup delayed the list after cancellation")
	}
}
