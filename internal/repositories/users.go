package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ticketflow/internal/models"
)

// Users gestiona la persistencia de usuarios.
type Users struct{ db *sql.DB }

// NewUsers crea el repositorio.
func NewUsers(db *sql.DB) *Users { return &Users{db: db} }

const userColumns = `u.id, u.organization_id, u.email, u.name, u.password_hash, u.role, u.active, u.created_at`

type scanner interface{ Scan(dest ...any) error }

func scanUser(row scanner) (models.User, error) {
	var (
		u       models.User
		orgID   sql.Null[int64]
		created int64
	)
	err := row.Scan(&u.ID, &orgID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.Active, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	if err != nil {
		return models.User{}, fmt.Errorf("leer usuario: %w", err)
	}
	if orgID.Valid {
		u.OrganizationID = &orgID.V
	}
	u.CreatedAt = fromMillis(created)
	return u, nil
}

// Create inserta el usuario. Devuelve ErrDuplicate si el correo ya existe.
func (r *Users) Create(ctx context.Context, u *models.User) error {
	return insertUser(ctx, r.db, u)
}

// Register crea la cuenta de quien se registra y lo audita.
func (r *Users) Register(ctx context.Context, u *models.User) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := insertUser(ctx, tx, u); err != nil {
			return err
		}
		return insertAudit(ctx, tx, models.AuditRecord{
			At: u.CreatedAt, ActorID: &u.ID, OrganizationID: u.OrganizationID, Action: models.ActionRegister,
			EntityType: models.EntityUser, EntityID: u.ID, Data: map[string]any{"email": u.Email, "role": u.Role}})
	})
}

func insertUser(ctx context.Context, q querier, u *models.User) error {
	res, err := q.ExecContext(ctx,
		`INSERT INTO users (id, organization_id, email, name, password_hash, role, created_at)
		 VALUES (NULLIF(?, 0), ?, ?, ?, ?, ?, ?)`,
		u.ID, u.OrganizationID, u.Email, u.Name, u.PasswordHash, u.Role, toMillis(u.CreatedAt))
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	if err != nil {
		return fmt.Errorf("crear usuario: %w", err)
	}
	u.Active = true
	u.ID, err = res.LastInsertId()
	return err
}

// ActiveByEmail busca un usuario que tenga acceso a la plataforma.
func (r *Users) ActiveByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ? AND `+canSignIn, email))
}

// ListByOrganization devuelve los usuarios de una organización por nombre.
func (r *Users) ListByOrganization(ctx context.Context, organizationID int64) ([]models.User, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.organization_id = ? ORDER BY u.name, u.id`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listar usuarios: %w", err)
	}
	defer rows.Close()
	users := []models.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// ActiveAgents devuelve, como filas sin actividad, los agentes activos de las
// organizaciones activas; si organizationID no es nil, solo los de esa.
func (r *Users) ActiveAgents(ctx context.Context, organizationID *int64) ([]models.MonthlyRow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT o.id, o.name, u.id, u.name FROM users u JOIN organizations o ON o.id = u.organization_id
		 WHERE u.role = 'agent' AND u.active = 1 AND o.active = 1 AND (?1 IS NULL OR o.id = ?1)`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listar agentes: %w", err)
	}
	defer rows.Close()
	var out []models.MonthlyRow
	for rows.Next() {
		var (
			row models.MonthlyRow
			id  int64
		)
		if err := rows.Scan(&row.OrganizationID, &row.OrganizationName, &id, &row.AgentName); err != nil {
			return nil, fmt.Errorf("listar agentes: %w", err)
		}
		row.AgentID = &id
		out = append(out, row)
	}
	return out, rows.Err()
}

// SetRole cambia el rol de un miembro de la organización.
func (r *Users) SetRole(ctx context.Context, actorID, organizationID, userID int64, role models.Role,
	now time.Time) (models.User, error) {
	return r.updateMember(ctx, actorID, organizationID, userID, now, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, userID)
		return err
	})
}

// SetActive desactiva o reactiva a un miembro. Al desactivarlo se eliminan sus
// sesiones y códigos, de modo que una reactivación no los recupera.
func (r *Users) SetActive(ctx context.Context, actorID, organizationID, userID int64, active bool,
	now time.Time) (models.User, error) {
	return r.updateMember(ctx, actorID, organizationID, userID, now, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET active = ? WHERE id = ?`, active, userID); err != nil {
			return err
		}
		if active {
			return nil
		}
		return revokeCredentials(ctx, tx, userID)
	})
}

func revokeCredentials(ctx context.Context, q querier, userID int64) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM password_reset_codes WHERE user_id = ?`, userID)
	return err
}

// updateMember aplica change a un miembro tras comprobar, en la misma
// transacción, los permisos del actor y el estado de la organización. Si deja de
// ser un agente activo, sus tickets sin resolver quedan sin asignar.
func (r *Users) updateMember(ctx context.Context, actorID, organizationID, userID int64,
	now time.Time, change func(*sql.Tx) error) (models.User, error) {
	var u models.User
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := requireManager(ctx, tx, actorID, organizationID); err != nil {
			return err
		}
		if err := requireActiveOrganization(ctx, tx, organizationID); err != nil {
			return err
		}
		const byMember = `SELECT ` + userColumns + ` FROM users u WHERE u.id = ? AND u.organization_id = ?`
		prev, err := scanUser(tx.QueryRowContext(ctx, byMember, userID, organizationID))
		if err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return fmt.Errorf("actualizar usuario: %w", err)
		}
		u, err = scanUser(tx.QueryRowContext(ctx, byMember, userID, organizationID))
		if err != nil {
			return err
		}
		if err := auditMember(ctx, tx, actorID, organizationID, prev, u, now); err != nil {
			return err
		}
		if u.Active && u.Role == models.RoleAgent {
			return nil
		}
		return releaseTickets(ctx, tx, actorID, organizationID, userID, now)
	})
	return u, err
}

func auditMember(ctx context.Context, q querier, actorID, organizationID int64,
	prev, u models.User, now time.Time) error {
	record := models.AuditRecord{At: now, ActorID: &actorID, OrganizationID: &organizationID,
		EntityType: models.EntityUser, EntityID: u.ID, Data: map[string]any{"email": u.Email}}
	switch {
	case prev.Role != u.Role:
		record.Action = models.ActionRoleChange
		record.Data["role"] = models.Change{From: prev.Role, To: u.Role}
	case prev.Active && !u.Active:
		record.Action = models.ActionUserDeactivate
	case !prev.Active && u.Active:
		record.Action = models.ActionUserReactivate
	default:
		return nil // Sin cambios que registrar.
	}
	return insertAudit(ctx, q, record)
}

// releaseTickets deja sin asignar los tickets pendientes del usuario.
func releaseTickets(ctx context.Context, tx *sql.Tx, actorID, organizationID, userID int64, now time.Time) error {
	rows, err := tx.QueryContext(ctx,
		`UPDATE tickets SET assignee_id = NULL, updated_at = ?
		 WHERE assignee_id = ? AND status NOT IN ('resolved', 'closed') RETURNING id`, toMillis(now), userID)
	if err != nil {
		return fmt.Errorf("liberar tickets: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("liberar tickets: %w", err)
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("liberar tickets: %w", err)
	}
	for _, id := range ids {
		if err := insertAudit(ctx, tx, models.AuditRecord{
			At: now, ActorID: &actorID, OrganizationID: &organizationID, Action: models.ActionTicketAssign,
			EntityType: models.EntityTicket, EntityID: id,
			Data: map[string]any{"assignee_id": models.Change{From: userID, To: nil}, "automatic": true},
		}); err != nil {
			return err
		}
	}
	return nil
}

// ByEmail busca un usuario por su correo normalizado.
func (r *Users) ByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ?`, email))
}
