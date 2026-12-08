package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/repository"
)

const helpText = `Отправьте фото чека. Выберите свою позицию под результатом. Для личного чека перешлите участникам сообщение со ссылкой.

/list — кто должен вам. В группе видны начисления по чекам этой группы.
/owe — кому и сколько должны вы. Доступно в ЛС.
/add @nickname 100 — записать 100 RUB.
/debt @nickname — узнать сумму.
/close @nickname — погасить долг.
/delete @nickname — запросить удаление ручного долга.
/receipt — список ваших чеков.
/receipt <ID> — открыть чек.
/item <ID> <номер> <цена в рублях> <название> — исправить позицию до первого выбора.
/cancel <ID> — отменить чек до первого выбора.`

func isPrivateUser(m *tele.Message) bool {
	return m != nil && m.Chat != nil && m.Sender != nil && !m.Sender.IsBot && m.SenderChat == nil && m.Chat.Type == tele.ChatPrivate && m.Chat.ID == m.Sender.ID && m.Sender.ID > 0
}

func (ui receiptUI) start(repo *repository.Receipts) tele.HandlerFunc {
	return func(c tele.Context) error {
		m := c.Message()
		if m == nil {
			return nil
		}
		args := strings.Fields(m.Text)
		if len(args) == 1 {
			return ui.showCommandMenu(c)
		}
		if !isPrivateUser(m) || len(args) != 2 {
			return c.Reply("Откройте ссылку на чек в личном чате с ботом.")
		}
		raw, ok := ui.open("share", args[1], 16)
		if !ok {
			return c.Reply("Ссылка на чек недействительна.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rec, err := repo.Shared(ctx, uuid.UUID(raw).String())
		if err != nil {
			return c.Reply("Не удалось открыть чек. Попробуйте ещё раз.")
		}
		if rec == nil {
			return c.Reply("Чек недоступен.")
		}
		return ui.reply(c, *rec)
	}
}

func settlementMessage(err error) string {
	for _, e := range []error{repository.ErrUnavailable, repository.ErrCancelled, repository.ErrTaken, repository.ErrStale, repository.ErrUsername, repository.ErrAmount, repository.ErrLocked} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "22003" {
		return repository.ErrAmount.Error()
	}
	return "Не удалось выполнить операцию. Проверьте чек и повторите."
}

func (ui receiptUI) choose(repo *repository.Receipts) tele.HandlerFunc {
	return func(c tele.Context) error {
		cb := c.Callback()
		if cb == nil {
			return nil
		}
		m := cb.Message
		key, ok := messagePage(m)
		if !ok || m.ID <= 0 || m.Unixtime == 0 || m.Sender == nil || m.Sender.ID != ui.botID || m.Origin != nil || m.IsForwarded() || cb.Sender == nil || cb.Sender.IsBot || cb.Sender.ID <= 0 {
			return c.RespondText("Кнопка недоступна")
		}
		if m.Chat.Type != tele.ChatGroup && m.Chat.Type != tele.ChatSuperGroup && (m.Chat.Type != tele.ChatPrivate || m.Chat.ID != cb.Sender.ID) {
			return c.RespondText("Кнопка недоступна")
		}
		data, ok := ui.open(key.scope(), cb.Data, 20)
		if !ok {
			return c.RespondText("Кнопка недоступна")
		}
		item := uuid.UUID(data[:16]).String()
		revision := int32(binary.BigEndian.Uint32(data[16:]))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := repo.ChooseItem(ctx, key.receipt, item, revision, cb.Sender.ID, cb.Sender.Username)
		msg := "Записал"
		if err != nil {
			msg = settlementMessage(err)
		}
		answerErr := c.RespondText(msg)
		if err != nil && !errors.Is(err, repository.ErrStale) && !errors.Is(err, repository.ErrTaken) {
			return answerErr
		}

		rec, readErr := repo.ForButton(ctx, key.receipt, key.chat, cb.Sender.ID)
		if readErr != nil || rec == nil {
			return errors.Join(answerErr, readErr)
		}
		if !errors.Is(err, repository.ErrStale) {
			markup := ui.remainingButtons(m, key, *rec)
			_, editErr := c.Bot().Raw("editMessageReplyMarkup", map[string]any{"chat_id": key.chat, "message_id": m.ID, "reply_markup": markup})
			if errors.Is(editErr, tele.ErrMessageNotModified) || errors.Is(editErr, tele.ErrSameMessageContent) {
				editErr = nil
			}
			return errors.Join(answerErr, editErr)
		}
		for _, p := range ui.pages(*rec, key.chat, key.thread) {
			if !slices.Contains(p.items, item) {
				continue
			}
			return errors.Join(answerErr, sendReceiptPage(c.Bot(), m, p))
		}
		return answerErr
	}
}

func (ui receiptUI) correct(repo *repository.Receipts, command string) tele.HandlerFunc {
	return func(c tele.Context) error {
		m := c.Message()
		if !isPrivateUser(m) {
			return c.Reply("Используйте команду в личном чате с ботом")
		}
		args := strings.Fields(m.Text)
		usage := "Используйте /cancel <ID чека>"
		if command == "/item" {
			usage = "Используйте /item <ID чека> <номер> <цена в рублях> <название>"
		}
		if len(args) < 2 {
			return c.Reply(usage)
		}
		id, err := uuid.Parse(args[1])
		if err != nil {
			return c.Reply(usage)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if command == "/cancel" {
			if len(args) != 2 {
				return c.Reply(usage)
			}
			if err := repo.Cancel(ctx, m.Sender.ID, id.String()); err != nil {
				return c.Reply(settlementMessage(err))
			}
			return c.Reply("Чек отменён")
		}
		if len(args) < 5 {
			return c.Reply(usage)
		}
		pos, err := strconv.ParseUint(args[2], 10, 31)
		rub, priceErr := strconv.ParseUint(args[3], 10, 31)
		name := strings.Join(args[4:], " ")
		if err != nil || pos == 0 || priceErr != nil || rub == 0 || utf8.RuneCountInString(name) > 256 {
			return c.Reply(usage)
		}
		if err := repo.CorrectItem(ctx, m.Sender.ID, id.String(), int(pos), int64(rub)*100, name); err != nil {
			return c.Reply(settlementMessage(err))
		}
		rec, err := repo.Get(ctx, m.Sender.ID, id.String())
		if err != nil || rec == nil {
			return c.Reply(fmt.Sprintf("Позиция исправлена. Откройте /receipt %s", id))
		}
		return ui.reply(c, *rec)
	}
}
