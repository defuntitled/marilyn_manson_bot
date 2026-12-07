package config

import (
	"errors"
	"os"
	"strings"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	Token         string `yaml:"-" env:"TELEGRAM_TOKEN"`
	PoolerTimeout int    `yaml:"pooler_timeout" env:"POLLER_TIMEOUT"`
	PgConnectURL  string `yaml:"-" env:"PG_CONNECT_STRING"`
	LogLevel      string `yaml:"log_level" env:"LOG_LEVEL"`
}

func NewConfig() (*Config, error) {
	return readConfig("/config.yaml")
}

func readConfig(path string) (*Config, error) {
	cfg := &Config{PoolerTimeout: 10, LogLevel: "info"}
	err := cleanenv.ReadConfig(path, cfg)
	if errors.Is(err, os.ErrNotExist) {
		err = cleanenv.ReadEnv(cfg)
	}
	if err != nil {
		return nil, errors.New("invalid bot configuration")
	}

	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("set TELEGRAM_TOKEN in the environment")
	}
	if strings.TrimSpace(cfg.PgConnectURL) == "" {
		return nil, errors.New("set PG_CONNECT_STRING in the environment")
	}
	if cfg.PoolerTimeout < 1 || cfg.PoolerTimeout > 50 {
		return nil, errors.New("poller timeout must be between 1 and 50 seconds")
	}
	return cfg, nil
}
