package server

import (
	"errors"
	"time"

	"marilyn_manson_bot/config"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/logger"

	tele "gopkg.in/telebot.v4"
)

func New(cfg *config.Config, repo repository.DebtRepository, log logger.Logger) (*tele.Bot, error) {
	bot, err := tele.NewBot(tele.Settings{
		Token:  cfg.Token,
		Poller: &tele.LongPoller{Timeout: time.Duration(cfg.PoolerTimeout) * time.Second},
		OnError: func(error, tele.Context) {
			log.Error("Telegram request failed", nil)
		},
	})
	if err != nil {
		return nil, errors.New("could not initialize Telegram bot; check token and connectivity")
	}
	register(bot, handlers{repo: repo, log: log})
	return bot, nil
}

func register(bot *tele.Bot, h handlers) {
	bot.Handle("/hello", func(c tele.Context) error { return c.Send("Venom!") })
	for _, command := range []string{"/list", "/owe", "/add", "/close", "/debt", "/delete", "/delete_confirm"} {
		bot.Handle(command, h.command(command))
	}
	bot.Handle(&confirmDeleteButton, func(c tele.Context) error { return h.confirmDelete(c, bot.Me.ID) })
}

func RegisterReceipts(bot *tele.Bot, repo *repository.Receipts, enabled bool) {
	ui := botReceiptUI(bot)
	bot.Handle("/receipt", receiptLookup(repo, ui))
	bot.Handle("/start", ui.start(repo))
	bot.Handle("/help", ui.showCommandMenu)
	for _, row := range privateMenu {
		for _, action := range row {
			bot.Handle(action.label, func(c tele.Context) error { return action.selectAction(bot, c) })
		}
	}
	bot.Handle(tele.OnText, func(c tele.Context) error { return menuReply(bot, c) })
	bot.Handle(tele.OnCallback, ui.choose(repo))
	for _, cmd := range []string{"/item", "/cancel"} {
		bot.Handle(cmd, ui.correct(repo, cmd))
	}
	if enabled {
		handle := receiptSubmit(repo, bot.Me.Username)
		bot.Handle(tele.OnPhoto, handle)
		bot.Handle(tele.OnReply, handle)
	}
}
