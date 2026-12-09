package services

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// InvitationPath es la página del panel donde se acepta una invitación.
const InvitationPath = "/app/invitations/accept"

// MembersConfig reúne las dependencias de la gestión de usuarios.
type MembersConfig struct {
	Users         *repositories.Users
	Organizations *repositories.Organizations
	Invitations   *repositories.Invitations
	Notifications *repositories.Notifications
	Mailer        mail.Sender
	Hasher        PasswordHasher
	InviteTTL     time.Duration
	BaseURL       string
	Now           func() time.Time
}

// Members gestiona los usuarios de las organizaciones y sus invitaciones.
type Members struct{ cfg MembersConfig }

// NewMembers crea el servicio.
func NewMembers(cfg MembersConfig) *Members { return &Members{cfg: cfg} }

func validateOrganizationRole(role models.Role, fields map[string]string) {
	if !role.InOrganization() {
		fields["role"] = "El rol debe ser org_admin, agent o client."
	}
}

// List devuelve los usuarios de una organización.
func (s *Members) List(ctx context.Context, actor models.User, organizationID int64) ([]models.User, error) {
	if !actor.CanManageUsersOf(organizationID) {
		return nil, ErrForbidden
	}
	if _, err := s.cfg.Organizations.ByID(ctx, organizationID); err != nil {
		return nil, fromRepository(err)
	}
	return s.cfg.Users.ListByOrganization(ctx, organizationID)
}

// Invite envía por correo un enlace de un solo uso para unirse a la organización.
func (s *Members) Invite(ctx context.Context, actor models.User, organizationID int64,
	email string, role models.Role) (models.Invitation, error) {
	if !actor.CanManageUsersOf(organizationID) {
		return models.Invitation{}, ErrForbidden
	}
	email = NormalizeEmail(email)
	fields := map[string]string{}
	validateEmail(email, fields)
	validateOrganizationRole(role, fields)
	if err := asError(fields); err != nil {
		return models.Invitation{}, err
	}

	raw := make([]byte, tokenBytes)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.cfg.Now()
	inv := models.Invitation{
		OrganizationID: organizationID,
		Email:          email,
		Role:           role,
		TokenHash:      digest(token),
		InvitedBy:      actor.ID,
		ExpiresAt:      now.Add(s.cfg.InviteTTL).UTC().Truncate(time.Millisecond),
	}
	notification := models.Notification{Type: models.NotificationInvited, Subject: "Invitación a TicketFlow"}
	if err := s.cfg.Invitations.Create(ctx, &inv, &notification, now); err != nil {
		if errors.Is(err, repositories.ErrDuplicate) {
			return models.Invitation{}, ErrAccountExists
		}
		return models.Invitation{}, fromRepository(err)
	}

	link := s.cfg.BaseURL + InvitationPath + "?" + url.Values{"token": {token}}.Encode()
	err := s.cfg.Mailer.Send(ctx, mail.Message{
		To:      email,
		Subject: "Invitación a TicketFlow",
		Body: fmt.Sprintf("Te han invitado a unirte a %s en TicketFlow como %s.\n"+
			"Acepta la invitación en: %s\nEl enlace solo puede usarse una vez y caduca el %s.",
			inv.OrganizationName, strings.ToLower(role.Label()), link,
			inv.ExpiresAt.Format("02/01/2006 15:04 UTC")),
	})
	if err != nil {
		return models.Invitation{}, fmt.Errorf("enviar invitación: %w", err)
	}
	if err := s.cfg.Notifications.MarkDelivered(context.WithoutCancel(ctx), notification.ID); err != nil {
		return models.Invitation{}, err
	}
	return inv, nil
}

// Invitation devuelve los datos de una invitación vigente sin consumirla.
func (s *Members) Invitation(ctx context.Context, token string) (models.Invitation, error) {
	inv, err := s.cfg.Invitations.ByToken(ctx, digest(token), s.cfg.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return models.Invitation{}, ErrInvalidInvitation
	}
	return inv, err
}

// Accept consume la invitación y da acceso al usuario.
func (s *Members) Accept(ctx context.Context, token, name, password string) (models.User, error) {
	// Se comprueba antes para no derivar contraseñas con tokens inventados.
	if _, err := s.Invitation(ctx, token); err != nil {
		return models.User{}, err
	}
	name = strings.TrimSpace(name)
	fields := map[string]string{}
	validateName(name, fields)
	validatePassword(password, fields)
	if err := asError(fields); err != nil {
		return models.User{}, err
	}
	hash, err := s.cfg.Hasher.Hash(password)
	if err != nil {
		return models.User{}, err
	}
	u, err := s.cfg.Invitations.Accept(ctx, digest(token), name, hash, s.cfg.Now())
	if errors.Is(err, repositories.ErrNotFound) || errors.Is(err, repositories.ErrDuplicate) {
		return models.User{}, ErrInvalidInvitation
	}
	return u, err
}

// checkTarget valida permisos para modificar a otro usuario de la organización.
func checkTarget(actor models.User, organizationID, userID int64) error {
	if !actor.CanManageUsersOf(organizationID) {
		return ErrForbidden
	}
	if actor.ID == userID {
		return ErrSelfModification
	}
	return nil
}

// ChangeRole cambia el rol de un usuario de la organización.
func (s *Members) ChangeRole(ctx context.Context, actor models.User, organizationID, userID int64,
	role models.Role) (models.User, error) {
	if err := checkTarget(actor, organizationID, userID); err != nil {
		return models.User{}, err
	}
	fields := map[string]string{}
	validateOrganizationRole(role, fields)
	if err := asError(fields); err != nil {
		return models.User{}, err
	}
	u, err := s.cfg.Users.SetRole(ctx, actor.ID, organizationID, userID, role, s.cfg.Now())
	return u, fromRepository(err)
}

// Deactivate impide el acceso de un usuario y cierra sus sesiones.
func (s *Members) Deactivate(ctx context.Context, actor models.User, organizationID, userID int64) (models.User, error) {
	return s.setActive(ctx, actor, organizationID, userID, false)
}

// Reactivate devuelve el acceso a un usuario desactivado.
func (s *Members) Reactivate(ctx context.Context, actor models.User, organizationID, userID int64) (models.User, error) {
	return s.setActive(ctx, actor, organizationID, userID, true)
}

func (s *Members) setActive(ctx context.Context, actor models.User, organizationID, userID int64, active bool) (models.User, error) {
	if err := checkTarget(actor, organizationID, userID); err != nil {
		return models.User{}, err
	}
	u, err := s.cfg.Users.SetActive(ctx, actor.ID, organizationID, userID, active, s.cfg.Now())
	return u, fromRepository(err)
}
