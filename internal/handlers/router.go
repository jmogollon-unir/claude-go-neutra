// Package handlers expone la API REST (/api/v1) y el panel web (/app).
package handlers

import (
	"log/slog"
	"net/http"

	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// Config reúne las dependencias de la capa HTTP.
type Config struct {
	Auth         *services.Auth
	Logger       *slog.Logger
	CookieSecure bool
}

// Handler atiende las peticiones HTTP.
type Handler struct {
	auth         *services.Auth
	logger       *slog.Logger
	cookieSecure bool
}

// New construye el enrutador completo de la aplicación.
func New(cfg Config) http.Handler {
	h := &Handler{auth: cfg.Auth, logger: cfg.Logger, cookieSecure: cfg.CookieSecure}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/register", h.apiRegister)
	mux.HandleFunc("POST /api/v1/auth/login", h.apiLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", h.requireToken(h.apiLogout))
	mux.HandleFunc("GET /api/v1/auth/me", h.requireToken(h.apiMe))
	mux.HandleFunc("POST /api/v1/auth/password/forgot", h.apiForgotPassword)
	mux.HandleFunc("POST /api/v1/auth/password/reset", h.apiResetPassword)

	// El panel usa cookies, así que se protege frente a CSRF. La API solo
	// admite el token en la cabecera Authorization y no lo necesita.
	web := http.NewServeMux()
	web.HandleFunc("GET /app", h.webHome)
	web.HandleFunc("GET /app/{$}", h.webHome)
	web.HandleFunc("GET /app/register", h.webRegisterForm)
	web.HandleFunc("POST /app/register", h.webRegister)
	web.HandleFunc("GET /app/login", h.webLoginForm)
	web.HandleFunc("POST /app/login", h.webLogin)
	web.HandleFunc("POST /app/logout", h.webLogout)
	web.HandleFunc("GET /app/forgot", h.webForgotForm)
	web.HandleFunc("POST /app/forgot", h.webForgot)
	web.HandleFunc("GET /app/reset", h.webResetForm)
	web.HandleFunc("POST /app/reset", h.webReset)
	web.Handle("GET /app/static/", http.StripPrefix("/app/static/", http.FileServerFS(templates.Static())))

	protected := http.NewCrossOriginProtection().Handler(web)
	mux.Handle("/app", protected)
	mux.Handle("/app/", protected)
	mux.Handle("GET /{$}", http.RedirectHandler("/app/", http.StatusSeeOther))

	return h.observe(mux)
}
