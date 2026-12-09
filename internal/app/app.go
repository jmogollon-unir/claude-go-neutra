// Package app ensambla las capas de la aplicación.
package app

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"time"

	"ticketflow/internal/config"
	"ticketflow/internal/fixtures"
	"ticketflow/internal/handlers"
	"ticketflow/internal/mail"
	"ticketflow/internal/repositories"
	"ticketflow/internal/services"
)

// App es una instancia lista para servir peticiones.
type App struct {
	Handler http.Handler
	Mail    *mail.MemorySender
	db      *sql.DB
}

// Options permite ajustar la construcción, sobre todo en las pruebas.
type Options struct {
	Config config.Config
	Logger *slog.Logger
	// HashIterations es el coste de PBKDF2; 0 usa services.DefaultIterations.
	HashIterations int
}

// New crea la base de datos, carga las fixtures y construye el enrutador.
func New(ctx context.Context, opts Options) (*App, error) {
	if opts.HashIterations == 0 {
		opts.HashIterations = services.DefaultIterations
	}
	db, err := repositories.Open(ctx)
	if err != nil {
		return nil, err
	}
	a, err := build(ctx, db, opts)
	if err != nil {
		db.Close()
		return nil, err
	}
	return a, nil
}

func build(ctx context.Context, db *sql.DB, opts Options) (*App, error) {
	hasher := services.PasswordHasher{Iterations: opts.HashIterations}
	users := repositories.NewUsers(db)

	organizations := repositories.NewOrganizations(db)
	tickets := repositories.NewTickets(db)

	loader := fixtures.Loader{
		Organizations: organizations,
		Users:         users,
		Tickets:       tickets,
		Hasher:        hasher,
	}
	if err := loader.Load(ctx, opts.Config.FixturesDir); err != nil {
		return nil, err
	}

	sender := &mail.MemorySender{}
	if opts.Config.MailLog {
		sender.Logger = opts.Logger
	}
	audit := repositories.NewAudit(db)
	notificationRepo := repositories.NewNotifications(db)
	notifications := services.NewNotifications(notificationRepo, sender, opts.Config.BaseURL, opts.Logger)
	auth, err := services.NewAuth(services.AuthConfig{
		Audit:        audit,
		Users:        users,
		Sessions:     repositories.NewSessions(db),
		ResetCodes:   repositories.NewResetCodes(db),
		Mailer:       sender,
		Hasher:       hasher,
		TokenTTL:     opts.Config.TokenTTL,
		ResetCodeTTL: opts.Config.ResetCodeTTL,
		Now:          time.Now,
		Logger:       opts.Logger,
	})
	if err != nil {
		return nil, err
	}

	members := services.NewMembers(services.MembersConfig{
		Users:         users,
		Organizations: organizations,
		Invitations:   repositories.NewInvitations(db),
		Notifications: notificationRepo,
		Mailer:        sender,
		Hasher:        hasher,
		InviteTTL:     opts.Config.InviteTTL,
		BaseURL:       opts.Config.BaseURL,
		Now:           time.Now,
	})

	return &App{
		Handler: handlers.New(handlers.Config{
			Auth:          auth,
			Organizations: services.NewOrganizations(organizations, time.Now),
			Members:       members,
			Tickets:       services.NewTickets(tickets, users, notifications, time.Now),
			Audit:         services.NewAudit(audit, time.Now),
			Notifications: notifications,
			Logger:        opts.Logger,
			CookieSecure:  opts.Config.CookieSecure,
		}),
		Mail: sender,
		db:   db,
	}, nil
}

// Close libera la base de datos.
func (a *App) Close() error { return a.db.Close() }
