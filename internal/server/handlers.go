package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	tele "gopkg.in/telebot.v4"
)

type handlers struct {
	repo repository.DebtRepository
	log  logger.Logger
}

func parseArgs(command, message string) (string, int, error) {
	fields := strings.Fields(message)
	var amount int
	switch command {
	case "/list":
		if len(fields) != 1 {
			return "", 0, errors.New("Используйте /list без аргументов")
		}
		return "", 0, nil
	case "/add":
		if len(fields) != 3 {
			return "", 0, errors.New("Используйте /add @nickname сумма")
		}
		n, err := strconv.ParseUint(fields[2], 10, 31)
		if err != nil || n == 0 {
			return "", 0, errors.New("Сумма должна быть целым числом от 1 до 2147483647 RUB")
		}
		amount = int(n)
	case "/debt", "/close", "/delete":
		if len(fields) != 2 {
			return "", 0, fmt.Errorf("Используйте %s @nickname", command)
		}
	case "/delete_confirm":
		if len(fields) != 2 {
			return "", 0, errors.New("Используйте /delete_confirm <ID долга>")
		}
		return fields[1], 0, nil
	default:
		return "", 0, errors.New("Неизвестная команда")
	}
	label, ok := model.NormalizeNickname(fields[1])
	if !ok {
		return "", 0, errors.New("Укажите @nickname из латинских букв, цифр и _, начиная с буквы")
	}
	return label, amount, nil
}

func (h handlers) command(command string) tele.HandlerFunc {
	return func(c tele.Context) error {
		msg := c.Message()
		if msg == nil || msg.Chat == nil {
			return nil
		}
		groupList := command == "/list" && (msg.Chat.Type == tele.ChatGroup || msg.Chat.Type == tele.ChatSuperGroup) && msg.Sender != nil && msg.Sender.ID > 0 && !msg.Sender.IsBot && msg.SenderChat == nil
		if !groupList && !isPrivateUser(msg) {
			return c.Reply("Используйте команду в личном чате с ботом")
		}
		debtor, amount, err := parseArgs(command, msg.Text)
		if err != nil {
			return c.Reply(err.Error())
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		owner := msg.Sender.ID
		switch command {
		case "/add":
			_, err = h.repo.AddDebt(ctx, model.NewDebt(debtor, owner, amount))
		case "/list":
			entries, err := h.repo.ListActive(ctx, owner, msg.Chat.ID)
			if err != nil {
				return h.failure(c, command, err)
			}
			for _, part := range debtListParts(entries) {
				if msg.ThreadID != 0 && receiptTopic(msg) == 0 {
					// Context.Reply inherits ordinary reply-chain IDs as forum topics.
					_, err = c.Bot().Reply(msg, part, tele.ModeHTML)
				} else {
					err = c.Reply(part, tele.ModeHTML)
				}
				if err != nil {
					return err
				}
			}
			return nil
		case "/delete_confirm":
			err = h.repo.DeleteManual(ctx, owner, debtor)
			if errors.Is(err, repository.ErrReceiptLinked) {
				return c.Reply("В долг входит позиция чека. Его можно погасить через /close.")
			}
			if err == nil {
				return c.Reply("Долг удалён")
			}
		case "/debt", "/close", "/delete":
			debt, readErr := h.repo.GetDebtByCollectorAndDebtor(ctx, owner, debtor)
			if readErr != nil {
				return h.failure(c, command, readErr)
			}
			if debt == nil {
				if command != "/debt" {
					return c.Reply("Нет такого долга")
				}
				return c.Reply("Долгов нет")
			}
			if command == "/delete" {
				return c.Reply(fmt.Sprintf("Удалить долг %s на %d RUB? Подтвердите: /delete_confirm %s", debt.DebtorId, debt.Amount, debt.DeleteReference()))
			}
			if command == "/debt" {
				return c.Reply(fmt.Sprintf("%s тебе должен %d %s", debt.DebtorId, debt.Amount, debt.Currency))
			}
			err = h.repo.CloseDebt(ctx, owner, debt.DebtId, debt.Version)
		}
		if err != nil {
			return h.failure(c, command, err)
		}
		return c.Reply("Записал")
	}
}

func (h handlers) failure(c tele.Context, command string, err error) error {
	if errors.Is(err, repository.ErrConflict) {
		return c.Reply("Долг изменился. Проверьте сумму и повторите команду")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22003" {
		return c.Reply("Превышен допустимый предел записи долга")
	}
	h.log.Error("debt operation failed", map[string]interface{}{"command": command})
	return c.Reply("Не удалось выполнить команду. Проверьте долг через /debt")
}

func receiptSubmit(repo *repository.Receipts, username string) tele.HandlerFunc {
	return func(c tele.Context) error {
		source, ok := receiptSource(c.Message(), username)
		if !ok {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := repo.Submit(ctx, source); err != nil {
			return c.Reply("Не удалось поставить чек в очередь. Попробуйте ещё раз.")
		}
		return nil
	}
}

type receiptReader interface {
	Get(context.Context, int64, string) (*model.Receipt, error)
	List(context.Context, int64) ([]model.Receipt, error)
}

func receiptLookup(repo receiptReader, ui receiptUI) tele.HandlerFunc {
	return func(c tele.Context) error {
		m := c.Message()
		if m == nil || m.Chat == nil {
			return nil
		}
		if m.Chat.Type != tele.ChatPrivate || m.Sender == nil || m.Sender.ID != m.Chat.ID {
			return c.Reply("Просмотр чеков доступен в личном чате с ботом.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		fields := strings.Fields(m.Text)
		var parts []string
		switch len(fields) {
		case 1:
			receipts, err := repo.List(ctx, m.Sender.ID)
			if err != nil {
				return c.Reply("Не удалось получить список чеков.")
			}
			if len(receipts) == 0 {
				return c.Reply("Чеков пока нет.")
			}
			var lines []string
			for _, r := range receipts {
				lines = append(lines, r.ID+" · "+receiptStatus(r.Status))
			}
			parts = messageParts(lines)
		case 2:
			id, err := uuid.Parse(fields[1])
			if err != nil {
				return c.Reply("Используйте /receipt <ID чека>")
			}
			r, err := repo.Get(ctx, m.Sender.ID, id.String())
			if err != nil {
				return c.Reply("Не удалось получить чек.")
			}
			if r == nil {
				return c.Reply("Чек не найден.")
			}
			return ui.reply(c, *r)
		default:
			return c.Reply("Используйте /receipt или /receipt <ID чека>")
		}
		for _, p := range parts {
			if err := c.Reply(p); err != nil {
				return err
			}
		}
		return nil
	}
}
