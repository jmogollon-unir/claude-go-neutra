package config

import (
	"testing"
	"time"
)

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:8080" || cfg.TokenTTL != 8*time.Hour || cfg.ResetCodeTTL != 15*time.Minute {
		t.Fatalf("valores por defecto inesperados: %+v", cfg)
	}
	if cfg.CookieSecure || cfg.MailLog {
		t.Fatalf("los indicadores deben estar desactivados: %+v", cfg)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"TICKETFLOW_ADDR":           ":9000",
		"TICKETFLOW_TOKEN_TTL":      "30m",
		"TICKETFLOW_RESET_CODE_TTL": "5m",
		"TICKETFLOW_COOKIE_SECURE":  "true",
		"TICKETFLOW_MAIL_LOG":       "1",
		"TICKETFLOW_FIXTURES_DIR":   "/tmp/f",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Addr: ":9000", FixturesDir: "/tmp/f", TokenTTL: 30 * time.Minute,
		ResetCodeTTL: 5 * time.Minute, CookieSecure: true, MailLog: true}
	if cfg != want {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadInvalid(t *testing.T) {
	for name, value := range map[string]string{
		"TICKETFLOW_TOKEN_TTL":      "mañana",
		"TICKETFLOW_RESET_CODE_TTL": "-1m",
		"TICKETFLOW_COOKIE_SECURE":  "quizá",
	} {
		if _, err := Load(env(map[string]string{name: value})); err == nil {
			t.Errorf("%s=%q debería fallar", name, value)
		}
	}
}
