package config

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	Token             string        `yaml:"-" env:"TELEGRAM_TOKEN"`
	PoolerTimeout     int           `yaml:"pooler_timeout" env:"POLLER_TIMEOUT"`
	PgConnectURL      string        `yaml:"-" env:"PG_CONNECT_STRING"`
	LogLevel          string        `yaml:"log_level" env:"LOG_LEVEL"`
	OCRBaseURL        string        `yaml:"ocr_base_url"`
	OCRPollInterval   time.Duration `yaml:"ocr_poll_interval"`
	OCRRequestTimeout time.Duration `yaml:"ocr_request_timeout"`
	OCRAttemptTimeout time.Duration `yaml:"ocr_attempt_timeout"`
}

func NewConfig() (*Config, error) {
	if _, err := os.Stat("/config.yaml"); errors.Is(err, os.ErrNotExist) {
		return readConfig("config/config.yaml")
	}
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
	if cfg.OCRBaseURL != "" {
		u, err := url.Parse(cfg.OCRBaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("invalid ocr_base_url")
		}
		if cfg.OCRPollInterval <= 0 || cfg.OCRRequestTimeout <= 0 || cfg.OCRAttemptTimeout <= cfg.OCRPollInterval || cfg.OCRAttemptTimeout < cfg.OCRRequestTimeout || cfg.OCRAttemptTimeout > 24*time.Hour {
			return nil, errors.New("invalid OCR polling interval or timeout")
		}
	}
	return cfg, nil
}
