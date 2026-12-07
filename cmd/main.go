package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"

	"marilyn_manson_bot/config"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/internal/server"
	"marilyn_manson_bot/pkg/logger"
	"marilyn_manson_bot/pkg/postgres"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.NewConfig()
	if err != nil {
		return err
	}
	botLog, err := logger.NewLogrusLogger(cfg.LogLevel)
	if err != nil {
		return errors.New("invalid log level")
	}
	pg, err := postgres.New(ctx, cfg.PgConnectURL)
	if err != nil {
		return err
	}
	defer pg.Close()
	bot, err := server.New(cfg, repository.NewDebtRepo(pg), botLog)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		bot.Stop()
	}()
	botLog.Info("starting Telegram polling", nil)
	bot.Start()
	return nil
}
