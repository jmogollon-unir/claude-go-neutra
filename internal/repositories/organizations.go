package repositories

import (
	"context"
	"database/sql"
	"fmt"

	"ticketflow/internal/models"
)

// Organizations gestiona la persistencia de organizaciones.
type Organizations struct{ db *sql.DB }

// NewOrganizations crea el repositorio.
func NewOrganizations(db *sql.DB) *Organizations { return &Organizations{db: db} }

// Create inserta la organización. Si o.ID es 0, SQLite asigna el identificador.
func (r *Organizations) Create(ctx context.Context, o *models.Organization) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO organizations (id, name, created_at) VALUES (NULLIF(?, 0), ?, ?)`,
		o.ID, o.Name, toMillis(o.CreatedAt))
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	if err != nil {
		return fmt.Errorf("crear organización: %w", err)
	}
	o.ID, err = res.LastInsertId()
	return err
}
