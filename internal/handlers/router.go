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
	Auth          *services.Auth
	Organizations *services.Organizations
	Members       *services.Members
	Tickets       *services.Tickets
	Audit         *services.Audit
	Notifications *services.Notifications
	Logger        *slog.Logger
	CookieSecure  bool
}

// Handler atiende las peticiones HTTP.
type Handler struct {
	auth          *services.Auth
	orgs          *services.Organizations
	members       *services.Members
	tickets       *services.Tickets
	audit         *services.Audit
	notifications *services.Notifications
	logger        *slog.Logger
	cookieSecure  bool
}

// New construye el enrutador completo de la aplicación.
func New(cfg Config) http.Handler {
	h := &Handler{auth: cfg.Auth, orgs: cfg.Organizations, members: cfg.Members, tickets: cfg.Tickets,
		audit: cfg.Audit, notifications: cfg.Notifications,
		logger: cfg.Logger, cookieSecure: cfg.CookieSecure}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/register", h.apiRegister)
	mux.HandleFunc("POST /api/v1/auth/login", h.apiLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", h.requireToken(h.apiLogout))
	mux.HandleFunc("GET /api/v1/auth/me", h.requireToken(h.apiMe))
	mux.HandleFunc("POST /api/v1/auth/password/forgot", h.apiForgotPassword)
	mux.HandleFunc("POST /api/v1/auth/password/reset", h.apiResetPassword)

	mux.HandleFunc("GET /api/v1/organizations", h.requireToken(h.apiListOrganizations))
	mux.HandleFunc("POST /api/v1/organizations", h.requireToken(h.apiCreateOrganization))
	mux.HandleFunc("GET /api/v1/organizations/{orgID}", h.requireToken(h.apiGetOrganization))
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/deactivate", h.requireToken(h.apiDeactivateOrganization))

	const users = "/api/v1/organizations/{orgID}/users"
	mux.HandleFunc("GET "+users, h.requireToken(h.apiListUsers))
	mux.HandleFunc("PUT "+users+"/{userID}/role", h.requireToken(h.apiChangeRole))
	mux.HandleFunc("POST "+users+"/{userID}/deactivate", h.requireToken(h.apiDeactivateUser))
	mux.HandleFunc("POST "+users+"/{userID}/reactivate", h.requireToken(h.apiReactivateUser))
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/invitations", h.requireToken(h.apiInvite))
	mux.HandleFunc("POST /api/v1/invitations/accept", h.apiAcceptInvitation)

	const ticket = "/api/v1/tickets/{ticketID}"
	mux.HandleFunc("GET /api/v1/tickets", h.requireToken(h.apiListTickets))
	mux.HandleFunc("POST /api/v1/tickets", h.requireToken(h.apiCreateTicket))
	mux.HandleFunc("GET /api/v1/tickets/counts", h.requireToken(h.apiCountTickets))
	mux.HandleFunc("GET /api/v1/tickets/export", h.requireToken(h.apiDownload(h.ticketExport)))
	mux.HandleFunc("GET /api/v1/reports/monthly", h.requireToken(h.apiMonthlyReport))
	mux.HandleFunc("GET /api/v1/reports/monthly/export", h.requireToken(h.apiDownload(h.monthlyExport)))
	mux.HandleFunc("GET "+ticket, h.requireToken(h.apiGetTicket))
	mux.HandleFunc("PATCH "+ticket, h.requireToken(h.apiUpdateTicket))
	mux.HandleFunc("DELETE "+ticket, h.requireToken(h.apiDeleteTicket))
	mux.HandleFunc("PUT "+ticket+"/status", h.requireToken(h.apiChangeStatus))
	mux.HandleFunc("PUT "+ticket+"/assignee", h.requireToken(h.apiAssignTicket))

	mux.HandleFunc("GET /api/v1/audit", h.requireToken(h.apiAudit))
	mux.HandleFunc("GET /api/v1/notifications", h.requireToken(h.apiNotifications))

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
	web.HandleFunc("GET /app/tickets", h.webTickets)
	web.HandleFunc("POST /app/tickets", h.webCreateTicket)
	web.HandleFunc("GET /app/tickets/new", h.webNewTicket)
	web.HandleFunc("GET /app/tickets/{ticketID}", h.webEditTicket)
	web.HandleFunc("POST /app/tickets/{ticketID}", h.webUpdateTicket)
	web.HandleFunc("GET /app/export", h.webExport)
	web.HandleFunc("GET /app/export/tickets", h.webDownload(h.ticketExport, restoreTicketExport))
	web.HandleFunc("GET /app/export/monthly", h.webDownload(h.monthlyExport, restoreMonthlyExport))
	web.HandleFunc("GET /app/audit", h.webAudit)
	web.HandleFunc("GET /app/users", h.webUsers)
	web.HandleFunc("POST /app/users/invite", h.webInvite)
	web.HandleFunc("GET "+services.InvitationPath, h.webAcceptForm)
	web.HandleFunc("POST "+services.InvitationPath, h.webAccept)
	web.Handle("GET /app/static/", http.StripPrefix("/app/static/", http.FileServerFS(templates.Static())))

	protected := http.NewCrossOriginProtection().Handler(web)
	mux.Handle("/app", protected)
	mux.Handle("/app/", protected)
	mux.Handle("GET /{$}", http.RedirectHandler("/app/", http.StatusSeeOther))

	return h.observe(mux)
}
