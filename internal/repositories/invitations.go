package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ticketflow/internal/models"
)

// Invitations gestiona las invitaciones pendientes.
type Invitations struct{ db *sql.DB }

// NewInvitations crea el repositorio.
func NewInvitations(db *sql.DB) *Invitations { return &Invitations{db: db} }

// attachable indica si una cuenta existente puede incorporarse a una
// organización: solo los clientes activos que aún no pertenecen a ninguna.
func attachable(u models.User) bool {
	return u.Active && u.OrganizationID == nil && u.Role == models.RoleClient
}

func userByEmail(ctx context.Context, q querier, email string) (models.User, error) {
	return scanUser(q.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ?`, email))
}

// Create guarda la invitación, sustituyendo la anterior para el mismo correo y
// organización, y completa inv.OrganizationName. Devuelve ErrDuplicate si el
// correo pertenece a una cuenta que no se puede incorporar. n es la
// notificación de la invitación: no debe contener el enlace.
func (r *Invitations) Create(ctx context.Context, inv *models.Invitation, n *models.Notification,
	now time.Time) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, inv.InvitedBy, inv.OrganizationID); err != nil {
			return err
		}
		if err := requireActiveOrganization(ctx, tx, inv.OrganizationID); err != nil {
			return err
		}
		u, err := userByEmail(ctx, tx, inv.Email)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return err
		case !attachable(u):
			return ErrDuplicate
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM invitations WHERE expires_at <= ?`, toMillis(now)); err != nil {
			return fmt.Errorf("purgar invitaciones: %w", err)
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO invitations (organization_id, email, role, token_hash, invited_by, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT (organization_id, email) DO UPDATE SET
			     role = excluded.role, token_hash = excluded.token_hash,
			     invited_by = excluded.invited_by, expires_at = excluded.expires_at`,
			inv.OrganizationID, inv.Email, inv.Role, inv.TokenHash, inv.InvitedBy, toMillis(inv.ExpiresAt))
		if err != nil {
			return fmt.Errorf("guardar invitación: %w", err)
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT name FROM organizations WHERE id = ?`, inv.OrganizationID).Scan(&inv.OrganizationName); err != nil {
			return fmt.Errorf("leer organización: %w", err)
		}
		// Sin usuario hasta que se acepte: quien haya registrado ese correo no
		// ha demostrado que sea suyo.
		n.Message = fmt.Sprintf("Te han invitado a unirte a %s como %s.", inv.OrganizationName, inv.Role.Label())
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO notifications (email, type, subject, message, created_at)
			 VALUES (?, ?, ?, ?, ?) RETURNING id`,
			inv.Email, n.Type, n.Subject, n.Message, toMillis(now)).Scan(&n.ID); err != nil {
			return fmt.Errorf("guardar notificación: %w", err)
		}
		return insertAudit(ctx, tx, models.AuditRecord{At: now, ActorID: &inv.InvitedBy,
			OrganizationID: &inv.OrganizationID, Action: models.ActionUserInvite, EntityType: models.EntityOrganization,
			EntityID: inv.OrganizationID, Data: map[string]any{"email": inv.Email, "role": inv.Role}})
	})
}

// ByToken devuelve una invitación vigente: no caducada, de una organización
// activa y cuyo autor sigue autorizado a invitar en ella.
func (r *Invitations) ByToken(ctx context.Context, tokenHash []byte, now time.Time) (models.Invitation, error) {
	var inv models.Invitation
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		var err error
		inv, err = validInvitation(ctx, tx, tokenHash, now)
		return err
	})
	return inv, err
}

func validInvitation(ctx context.Context, tx *sql.Tx, tokenHash []byte, now time.Time) (models.Invitation, error) {
	var (
		inv     models.Invitation
		expires int64
	)
	err := tx.QueryRowContext(ctx,
		`SELECT i.organization_id, o.name, i.email, i.role, i.invited_by, i.expires_at
		 FROM invitations i JOIN organizations o ON o.id = i.organization_id
		 WHERE i.token_hash = ? AND i.expires_at > ? AND o.active = 1`, tokenHash, toMillis(now)).
		Scan(&inv.OrganizationID, &inv.OrganizationName, &inv.Email, &inv.Role, &inv.InvitedBy, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Invitation{}, ErrNotFound
	}
	if err != nil {
		return models.Invitation{}, fmt.Errorf("leer invitación: %w", err)
	}
	if err := requireManager(ctx, tx, inv.InvitedBy, inv.OrganizationID); err != nil {
		if errors.Is(err, ErrForbidden) {
			return models.Invitation{}, ErrNotFound
		}
		return models.Invitation{}, err
	}
	inv.ExpiresAt = fromMillis(expires)
	return inv, nil
}

// Accept consume la invitación y crea la cuenta o incorpora la existente, con el
// nombre y la contraseña nuevos. Reemplazar la contraseña es imprescindible: el
// registro no verifica el correo, así que quien creó la cuenta previa podría no
// ser quien recibe la invitación.
func (r *Invitations) Accept(ctx context.Context, tokenHash []byte, name, passwordHash string, now time.Time) (models.User, error) {
	var u models.User
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		inv, err := validInvitation(ctx, tx, tokenHash, now)
		if err != nil {
			return err
		}
		u, err = userByEmail(ctx, tx, inv.Email)
		switch {
		case errors.Is(err, ErrNotFound):
			u = models.User{OrganizationID: &inv.OrganizationID, Email: inv.Email, Name: name,
				PasswordHash: passwordHash, Role: inv.Role, CreatedAt: fromMillis(toMillis(now))}
			if err := insertUser(ctx, tx, &u); err != nil {
				return err
			}
		case err != nil:
			return err
		case !attachable(u):
			return ErrDuplicate
		default:
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET organization_id = ?, role = ?, name = ?, password_hash = ? WHERE id = ?`,
				inv.OrganizationID, inv.Role, name, passwordHash, u.ID); err != nil {
				return fmt.Errorf("incorporar usuario: %w", err)
			}
			if err := revokeCredentials(ctx, tx, u.ID); err != nil {
				return fmt.Errorf("revocar accesos previos: %w", err)
			}
			u.OrganizationID, u.Role, u.Name, u.PasswordHash = &inv.OrganizationID, inv.Role, name, passwordHash
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM invitations WHERE email = ?`, inv.Email); err != nil {
			return fmt.Errorf("consumir invitación: %w", err)
		}
		// Aceptar demuestra que el correo es suyo.
		if _, err := tx.ExecContext(ctx,
			`UPDATE notifications SET user_id = ? WHERE user_id IS NULL AND email = ?`, u.ID, inv.Email); err != nil {
			return fmt.Errorf("vincular notificaciones: %w", err)
		}
		return insertAudit(ctx, tx, models.AuditRecord{At: now, ActorID: &u.ID, OrganizationID: &inv.OrganizationID,
			Action: models.ActionInvitationAccepted, EntityType: models.EntityUser, EntityID: u.ID,
			Data: map[string]any{"email": inv.Email, "role": inv.Role, "invited_by": inv.InvitedBy}})
	})
	if err != nil {
		return models.User{}, err
	}
	return u, nil
}
