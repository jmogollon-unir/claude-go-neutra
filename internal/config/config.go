// Package config lee la configuración de la aplicación desde variables de entorno.
package config

import (
	"fmt"
	"strconv"
	"time"
)

// Config reúne todos los parámetros configurables de TicketFlow.
type Config struct {
	Addr         string
	FixturesDir  string
	TokenTTL     time.Duration
	ResetCodeTTL time.Duration
	CookieSecure bool
	MailLog      bool
}

// Load construye la configuración a partir de getenv (normalmente os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:         "127.0.0.1:8080",
		FixturesDir:  "fixtures",
		TokenTTL:     8 * time.Hour,
		ResetCodeTTL: 15 * time.Minute,
	}
	if v := getenv("TICKETFLOW_ADDR"); v != "" {
		cfg.Addr = v
	}
	if v := getenv("TICKETFLOW_FIXTURES_DIR"); v != "" {
		cfg.FixturesDir = v
	}

	durations := []struct {
		name string
		dst  *time.Duration
	}{
		{"TICKETFLOW_TOKEN_TTL", &cfg.TokenTTL},
		{"TICKETFLOW_RESET_CODE_TTL", &cfg.ResetCodeTTL},
	}
	for _, d := range durations {
		v := getenv(d.name)
		if v == "" {
			continue
		}
		parsed, err := time.ParseDuration(v)
		if err != nil || parsed <= 0 {
			return Config{}, fmt.Errorf("%s: duración positiva no válida %q", d.name, v)
		}
		*d.dst = parsed
	}

	booleans := []struct {
		name string
		dst  *bool
	}{
		{"TICKETFLOW_COOKIE_SECURE", &cfg.CookieSecure},
		{"TICKETFLOW_MAIL_LOG", &cfg.MailLog},
	}
	for _, b := range booleans {
		v := getenv(b.name)
		if v == "" {
			continue
		}
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("%s: booleano no válido %q", b.name, v)
		}
		*b.dst = parsed
	}
	return cfg, nil
}
