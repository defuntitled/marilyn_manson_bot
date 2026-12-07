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
	for _, command := range []string{"/list", "/add", "/close", "/debt"} {
		bot.Handle(command, h.command(command))
	}
}
