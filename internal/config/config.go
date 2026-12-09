// Package config lee la configuración de la aplicación desde variables de entorno.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ticketflow/internal/logging"
)

// Config reúne todos los parámetros configurables de TicketFlow.
type Config struct {
	Addr         string
	FixturesDir  string
	TokenTTL     time.Duration
	ResetCodeTTL time.Duration
	CookieSecure bool
	MailLog      bool
	InviteTTL    time.Duration
	LogFormat    string // "json" o "text".
	LogLevel     slog.Level
	// BaseURL es la dirección pública usada en los enlaces enviados por correo.
	BaseURL string
}

// Load construye la configuración a partir de getenv (normalmente os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:         "127.0.0.1:8080",
		FixturesDir:  "fixtures",
		TokenTTL:     8 * time.Hour,
		ResetCodeTTL: 15 * time.Minute,
		InviteTTL:    72 * time.Hour,
		LogFormat:    logging.FormatJSON,
		LogLevel:     slog.LevelInfo,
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
		{"TICKETFLOW_INVITE_TTL", &cfg.InviteTTL},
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

	if v := getenv("TICKETFLOW_LOG_FORMAT"); v != "" {
		if v != logging.FormatJSON && v != logging.FormatText {
			return Config{}, fmt.Errorf("TICKETFLOW_LOG_FORMAT: se espera json o text, no %q", v)
		}
		cfg.LogFormat = v
	}
	if v := getenv("TICKETFLOW_LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("TICKETFLOW_LOG_LEVEL: nivel no válido %q", v)
		}
	}

	base, err := baseURL(getenv("TICKETFLOW_BASE_URL"), cfg.Addr)
	if err != nil {
		return Config{}, err
	}
	cfg.BaseURL = base
	return cfg, nil
}

// baseURL valida la dirección configurada o la deduce de la de escucha. Nunca se
// toma de la cabecera Host, que controla quien hace la petición.
func baseURL(value, addr string) (string, error) {
	if value == "" {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return "", fmt.Errorf("TICKETFLOW_ADDR: dirección no válida %q", addr)
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
			host = "localhost"
		}
		return "http://" + net.JoinHostPort(host, port), nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("TICKETFLOW_BASE_URL: se espera http(s)://host[:puerto], no %q", value)
	}
	return u.Scheme + "://" + u.Host, nil
}
