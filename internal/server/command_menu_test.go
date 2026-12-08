package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
)

type menuDebts struct {
	repository.DebtRepository
	added               *model.Debt
	listOwner, listChat int64
	deleteOwner         int64
	deleted             string
}

func (d *menuDebts) AddDebt(_ context.Context, debt *model.Debt) (*model.Debt, error) {
	d.added = debt
	return debt, nil
}

func (d *menuDebts) ListActive(_ context.Context, owner, chat int64) ([]model.DebtListEntry, error) {
	d.listOwner, d.listChat = owner, chat
	return nil, nil
}

func (d *menuDebts) GetDebtByCollectorAndDebtor(_ context.Context, owner int64, debtor string) (*model.Debt, error) {
	debt := model.NewDebt(debtor, owner, 100)
	debt.DebtId = strings.Repeat("x", 100)
	return debt, nil
}

func (d *menuDebts) DeleteManual(_ context.Context, owner int64, id string) error {
	if d.deleted == id {
		return repository.ErrConflict
	}
	d.deleteOwner, d.deleted = owner, id
	return nil
}

func sentMenu(t *testing.T, message map[string]any) tele.ReplyMarkup {
	t.Helper()
	var menu tele.ReplyMarkup
	if err := json.Unmarshal([]byte(message["reply_markup"].(string)), &menu); err != nil {
		t.Fatal(err)
	}
	return menu
}

func TestCommandKeyboard(t *testing.T) {
	debts := &menuDebts{}
	f := &testTelegram{receiptFixture: receiptFixture{t: t}}
	f.registerBot(debts, false)
	owner := &tele.User{ID: 8}
	m := tele.Message{ID: 10, Sender: owner, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: owner.ID}}
	f.command(m, "/start")
	menu := sentMenu(t, f.last("sendMessage"))
	if !menu.IsPersistent || menu.ReplyKeyboard[0][0].Text != "Список долгов" {
		t.Fatal(menu)
	}
	if got := f.command(m, menu.ReplyKeyboard[0][0].Text); got != "Долгов нет" || debts.listChat != owner.ID {
		t.Fatal(got, debts)
	}
	prompt := f.command(m, "Добавить долг")
	if !sentMenu(t, f.last("sendMessage")).ForceReply {
		t.Fatal("expected a reply prompt")
	}
	m.ReplyTo = &tele.Message{ID: 11, Sender: owner, Chat: m.Chat, Text: prompt}
	m.Text = "@Alex 100"
	f.message(&m)
	if debts.added != nil || len(f.calls) != 0 {
		t.Fatal("accepted a prompt from another sender")
	}
	m.ReplyTo.Sender = f.bot.Me
	if got := f.command(m, m.Text); got != "Записал" || debts.added == nil || debts.added.CollectorId != owner.ID || debts.added.DebtorId != "@alex" || debts.added.Amount != 100 {
		t.Fatal(got, debts.added)
	}
	if !sentMenu(t, f.last("sendMessage")).IsPersistent || len(f.calls) != 1 {
		t.Fatal("expected the command keyboard on the result")
	}
	m.Chat = &tele.Chat{ID: -15, Type: tele.ChatSuperGroup}
	m.ReplyTo = nil
	m.ThreadID = 30 // An ordinary reply chain, not a forum topic.
	f.command(m, "/help@bill_bot")
	menu = sentMenu(t, f.last("sendMessage"))
	if len(menu.ReplyKeyboard) != 1 || !menu.Selective || len(menu.ReplyKeyboard[0]) != 2 || menu.ReplyKeyboard[0][0].Text != "/list@bill_bot" {
		t.Fatal(menu)
	}
	if _, ok := f.last("sendMessage")["message_thread_id"]; ok {
		t.Fatal("sent a group menu as a topic reply")
	}
	f.command(m, menu.ReplyKeyboard[0][0].Text)
	if debts.listOwner != owner.ID || debts.listChat != m.Chat.ID {
		t.Fatal(debts)
	}
}

func TestKeyboardDeleteConfirmation(t *testing.T) {
	debts := &menuDebts{}
	f := &testTelegram{receiptFixture: receiptFixture{t: t}}
	f.registerBot(debts, true)
	owner := &tele.User{ID: 8}
	m := tele.Message{ID: 10, Sender: owner, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: owner.ID}}
	prompt := f.command(m, "Удалить долг")
	m.ReplyTo = &tele.Message{ID: 11, Sender: f.bot.Me, Chat: m.Chat, Text: prompt}
	f.command(m, "@alex")
	confirmation := f.calls[0].payload
	button := sentMenu(t, confirmation).InlineKeyboard[0][0]
	if !sentMenu(t, f.last("sendMessage")).IsPersistent {
		t.Fatal("expected the command keyboard alongside the confirmation")
	}
	if button.Text != "Подтвердить удаление" || len(button.Data) > 64 || debts.deleted != "" {
		t.Fatal(button, debts)
	}
	message := &tele.Message{ID: 12, Sender: f.bot.Me, Chat: m.Chat, Text: confirmation["text"].(string)}
	press := func(sender *tele.User) {
		f.calls = nil
		f.bot.ProcessUpdate(tele.Update{Callback: &tele.Callback{ID: "click", Sender: sender, Message: message, Data: button.Data}})
	}
	press(&tele.User{ID: 42})
	if f.last("answerCallbackQuery")["text"] != "Кнопка недоступна" || debts.deleted != "" {
		t.Fatal("accepted confirmation from another user")
	}
	press(owner)
	if got := f.last("editMessageText")["text"]; got != "Долг удалён" || debts.deleteOwner != owner.ID || debts.deleted != strings.Repeat("x", 100) {
		t.Fatal(got, debts)
	}
	press(owner)
	if len(f.calls) != 1 || f.calls[0].method != "answerCallbackQuery" {
		t.Fatal("repeated confirmation changed the result", f.calls)
	}
}
