package server

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	tele "gopkg.in/telebot.v4"
)

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		cmd, text, label string
		amount           int
	}{
		{"/add", "/add@debtbot  @AlEx\t2147483647 ", "@alex", 2147483647},
		{"/list", "/list", "", 0}, {"/close", "/close @x", "@x", 0},
		{"/debt", "/debt @Test_1", "@test_1", 0},
	} {
		label, amount, err := parseArgs(tc.cmd, tc.text)
		if err != nil || label != tc.label || amount != tc.amount {
			t.Errorf("%q: %q, %d, %v", tc.text, label, amount, err)
		}
	}
	for _, msg := range []string{"/add", "/add @alex", "/add @alex 1 extra", "/add alex 1",
		"/add @ 1", "/add @bad-name 1", "/add @1person 1", "/add @" + strings.Repeat("x", 33) + " 1",
		"/add @alex 0", "/add @alex -2", "/add @alex 1.5", "/add @alex 2147483648",
		"/close @alex extra", "/debt", "/list @alex"} {
		if _, _, err := parseArgs(strings.Fields(msg)[0], msg); err == nil {
			t.Errorf("accepted %q", msg)
		}
	}
}

type replyContext struct {
	tele.Context
	message *tele.Message
	reply   string
}

func (c *replyContext) Message() *tele.Message { return c.message }
func (c *replyContext) Reply(v interface{}, opts ...interface{}) error {
	c.reply = v.(string)
	return nil
}

func runCommand(t *testing.T, h handlers, owner int64, chat tele.Chat, msg string) string {
	t.Helper()
	c := &replyContext{message: &tele.Message{Sender: &tele.User{ID: owner}, Chat: &chat, Text: msg}}
	if err := h.command(strings.Fields(msg)[0])(c); err != nil {
		t.Fatal(err)
	}
	return c.reply
}

func TestDebtPrivacyBeforeAccess(t *testing.T) {
	for _, msg := range []string{"/add @alex 100", "/list", "/debt @alex", "/close @alex"} {
		for _, chat := range []tele.Chat{{ID: -5, Type: tele.ChatGroup}, {ID: -6, Type: tele.ChatSuperGroup}, {ID: 99, Type: tele.ChatPrivate}} {
			if msg == "/list" && chat.Type != tele.ChatPrivate {
				continue
			}
			if reply := runCommand(t, handlers{}, 1, chat, msg); !strings.Contains(reply, "личном чате") {
				t.Errorf("%q in %s: %q", msg, chat.Type, reply)
			}
		}
	}
}

type failedWrite struct{ repository.DebtRepository }

func (failedWrite) AddDebt(context.Context, *model.Debt) (*model.Debt, error) {
	return nil, errors.New("private database detail")
}

type testLog struct{ logger.Logger }

func (testLog) Error(string, map[string]interface{}) {}

func TestFailedWriteReply(t *testing.T) {
	h := handlers{repo: failedWrite{}, log: testLog{}}
	reply := runCommand(t, h, 1, tele.Chat{Type: tele.ChatPrivate, ID: 1}, "/add @alex 1")
	if !strings.Contains(reply, "Не удалось") || strings.Contains(reply, "private") {
		t.Fatal(reply)
	}
}

func TestDebtCommandsTwoOwners(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run command integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	defer pool.Close()
	a, b := int64(uuid.New().ID())+1, int64(uuid.New().ID())+1
	defer func() {
		_, err := pool.Exec(ctx, "DELETE FROM public.debts WHERE collector_id IN ($1,$2)", a, b)
		if err != nil {
			t.Error(err)
		}
	}()
	h := handlers{repo: repository.NewDebtRepo(pool), log: testLog{}}
	for _, step := range []struct {
		owner      int64
		msg, reply string
	}{
		{a, "/add @Alex 100", "Записал"}, {a, "/add @alex 50", "Записал"},
		{b, "/list", "Долгов нет"}, {b, "/debt @alex", "Долгов нет"}, {b, "/close @alex", "Нет такого долга"},
		{b, "/add @alex 20", "Записал"}, {a, "/list", "Должны тебе:\n@alex 150 RUB\n"},
		{a, "/debt @alex", "@alex тебе должен 150 RUB"}, {a, "/add @alex 2147483647", "Превышен допустимый предел записи долга"},
		{a, "/debt @alex", "@alex тебе должен 150 RUB"}, {a, "/close @alex", "Записал"}, {a, "/list", "Долгов нет"},
		{b, "/debt @alex", "@alex тебе должен 20 RUB"},
	} {
		got := runCommand(t, h, step.owner, tele.Chat{ID: step.owner, Type: tele.ChatPrivate}, step.msg)
		if got != step.reply {
			t.Fatalf("%s: got %q, want %q", step.msg, got, step.reply)
		}
	}
}
