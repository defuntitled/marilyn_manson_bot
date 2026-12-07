package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/logger"

	"github.com/jackc/pgx/v5/pgconn"
	tele "gopkg.in/telebot.v4"
)

var nickname = regexp.MustCompile(`^@[A-Za-z][A-Za-z0-9_]{0,31}$`)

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
	case "/debt", "/close":
		if len(fields) != 2 {
			return "", 0, fmt.Errorf("Используйте %s @nickname", command)
		}
	default:
		return "", 0, errors.New("Неизвестная команда")
	}
	if !nickname.MatchString(fields[1]) {
		return "", 0, errors.New("Укажите @nickname из латинских букв, цифр и _, начиная с буквы")
	}
	return strings.ToLower(fields[1]), amount, nil
}

func (h handlers) command(command string) tele.HandlerFunc {
	return func(c tele.Context) error {
		msg := c.Message()
		if msg == nil || msg.Chat == nil {
			return nil
		}
		if msg.Chat.Type != tele.ChatPrivate || msg.Sender == nil || msg.Sender.ID <= 0 || msg.Sender.ID != msg.Chat.ID {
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
			debts, err := h.repo.GetDebtsByCollector(ctx, owner)
			if err != nil {
				return h.failure(c, command, err)
			}
			if len(debts) == 0 {
				return c.Reply("Долгов нет")
			}
			var list strings.Builder
			list.WriteString("Должны тебе:\n")
			for _, d := range debts {
				line := fmt.Sprintf("%s %d %s\n", d.DebtorId, d.Amount, d.Currency)
				if list.Len()+len(line) > 4096 {
					if err := c.Reply(list.String()); err != nil {
						return err
					}
					list.Reset()
				}
				list.WriteString(line)
			}
			return c.Reply(list.String())
		case "/debt", "/close":
			debt, readErr := h.repo.GetDebtByCollectorAndDebtor(ctx, owner, debtor)
			if readErr != nil {
				return h.failure(c, command, readErr)
			}
			if debt == nil {
				if command == "/close" {
					return c.Reply("Нет такого долга")
				}
				return c.Reply("Долгов нет")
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
