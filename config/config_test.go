package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsFromEnvironmentOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	legacy := "token: legacy-token\npg_connect_string: dbname=legacy\npooler_timeout: 7\nlog_level: debug\n"
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TELEGRAM_TOKEN", "PG_CONNECT_STRING", "POLLER_TIMEOUT", "LOG_LEVEL"} {
		t.Setenv(name, "") // Restore the caller's environment after testing unset variables.
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct{ missing, supplied, value string }{
		{"TELEGRAM_TOKEN", "PG_CONNECT_STRING", "dbname=env"},
		{"PG_CONNECT_STRING", "TELEGRAM_TOKEN", "env-token"},
	} {
		t.Run(tc.missing, func(t *testing.T) {
			t.Setenv(tc.supplied, tc.value)
			if _, err := readConfig(path); err == nil || !strings.Contains(err.Error(), tc.missing) {
				t.Fatalf("expected missing %s, got %v", tc.missing, err)
			}
		})
	}

	t.Setenv("TELEGRAM_TOKEN", "env-token")
	t.Setenv("PG_CONNECT_STRING", "dbname=env")
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "env-token" || cfg.PgConnectURL != "dbname=env" {
		t.Fatal("expected credentials from the environment")
	}
	if cfg.PoolerTimeout != 7 || cfg.LogLevel != "debug" {
		t.Fatal("expected polling timeout and log level from YAML")
	}
}

func TestOCRSettingsOnlyFromYAML(t *testing.T) {
	t.Setenv("TELEGRAM_TOKEN", "test")
	t.Setenv("PG_CONNECT_STRING", "dbname=test")
	for _, k := range []string{"OCR_BASE_URL", "OCR_POLL_INTERVAL", "OCR_REQUEST_TIMEOUT", "OCR_ATTEMPT_TIMEOUT"} {
		t.Setenv(k, "invalid")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("ocr_base_url: http://localhost:8000\nocr_poll_interval: 1s\nocr_request_timeout: 2s\nocr_attempt_timeout: 5s\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(path)
	if err != nil || cfg.OCRBaseURL != "http://localhost:8000" || cfg.OCRPollInterval.String() != "1s" || cfg.OCRRequestTimeout.String() != "2s" || cfg.OCRAttemptTimeout.String() != "5s" {
		t.Fatalf("unexpected OCR configuration: %v", err)
	}
	cfg, err = readConfig(filepath.Join(t.TempDir(), "missing"))
	if err != nil || cfg.OCRBaseURL != "" {
		t.Fatal("OCR must be disabled when YAML is missing")
	}
}
