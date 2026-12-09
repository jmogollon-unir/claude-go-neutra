package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"ticketflow/internal/models"
)

// Users gestiona la persistencia de usuarios.
type Users struct{ db *sql.DB }

// NewUsers crea el repositorio.
func NewUsers(db *sql.DB) *Users { return &Users{db: db} }

const userColumns = `u.id, u.organization_id, u.email, u.name, u.password_hash, u.role, u.created_at`

func scanUser(row *sql.Row) (models.User, error) {
	var (
		u       models.User
		orgID   sql.Null[int64]
		created int64
	)
	err := row.Scan(&u.ID, &orgID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &created)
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
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO users (id, organization_id, email, name, password_hash, role, created_at)
		 VALUES (NULLIF(?, 0), ?, ?, ?, ?, ?, ?)`,
		u.ID, u.OrganizationID, u.Email, u.Name, u.PasswordHash, u.Role, toMillis(u.CreatedAt))
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	if err != nil {
		return fmt.Errorf("crear usuario: %w", err)
	}
	u.ID, err = res.LastInsertId()
	return err
}

// ByEmail busca un usuario por su correo normalizado.
func (r *Users) ByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ?`, email))
}
