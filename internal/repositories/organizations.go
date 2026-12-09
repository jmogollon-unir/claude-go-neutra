package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ticketflow/internal/models"
)

// Organizations gestiona la persistencia de organizaciones.
type Organizations struct{ db *sql.DB }

// NewOrganizations crea el repositorio.
func NewOrganizations(db *sql.DB) *Organizations { return &Organizations{db: db} }

// Create inserta la organización. Si o.ID es 0, SQLite asigna el identificador.
func (r *Organizations) Create(ctx context.Context, o *models.Organization) error {
	return insertOrganization(ctx, r.db, o)
}

func insertOrganization(ctx context.Context, q querier, o *models.Organization) error {
	res, err := q.ExecContext(ctx,
		`INSERT INTO organizations (id, name, created_at) VALUES (NULLIF(?, 0), ?, ?)`,
		o.ID, o.Name, toMillis(o.CreatedAt))
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	if err != nil {
		return fmt.Errorf("crear organización: %w", err)
	}
	o.Active = true
	o.ID, err = res.LastInsertId()
	return err
}

// Add crea una organización por orden de actorID y lo audita.
func (r *Organizations) Add(ctx context.Context, actorID int64, o *models.Organization) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := insertOrganization(ctx, tx, o); err != nil {
			return err
		}
		return insertAudit(ctx, tx, models.AuditRecord{At: o.CreatedAt, ActorID: &actorID, OrganizationID: &o.ID,
			Action: models.ActionOrganizationCreate, EntityType: models.EntityOrganization, EntityID: o.ID,
			Data: map[string]any{"name": o.Name}})
	})
}

const organizationColumns = `id, name, active, created_at`

func scanOrganization(row scanner) (models.Organization, error) {
	var (
		o       models.Organization
		created int64
	)
	err := row.Scan(&o.ID, &o.Name, &o.Active, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Organization{}, ErrNotFound
	}
	if err != nil {
		return models.Organization{}, fmt.Errorf("leer organización: %w", err)
	}
	o.CreatedAt = fromMillis(created)
	return o, nil
}

// ByID busca una organización.
func (r *Organizations) ByID(ctx context.Context, id int64) (models.Organization, error) {
	return scanOrganization(r.db.QueryRowContext(ctx,
		`SELECT `+organizationColumns+` FROM organizations WHERE id = ?`, id))
}

// List devuelve todas las organizaciones ordenadas por nombre.
func (r *Organizations) List(ctx context.Context) ([]models.Organization, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+organizationColumns+` FROM organizations ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("listar organizaciones: %w", err)
	}
	defer rows.Close()
	orgs := []models.Organization{}
	for rows.Next() {
		o, err := scanOrganization(rows)
		if err != nil {
			return nil, err
		}
		orgs = append(orgs, o)
	}
	return orgs, rows.Err()
}

// Deactivate desactiva la organización y anula las sesiones, los códigos de
// recuperación y las invitaciones pendientes ligados a ella.
func (r *Organizations) Deactivate(ctx context.Context, actorID, id int64, now time.Time) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		err := requireActiveOrganization(ctx, tx, id)
		if errors.Is(err, ErrInactive) {
			return nil // Ya estaba desactivada: no hay cambio que registrar.
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE organizations SET active = 0 WHERE id = ?`, id); err != nil {
			return fmt.Errorf("desactivar organización: %w", err)
		}
		for _, q := range []string{
			`DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE organization_id = ?)`,
			`DELETE FROM password_reset_codes WHERE user_id IN (SELECT id FROM users WHERE organization_id = ?)`,
			`DELETE FROM invitations WHERE organization_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return fmt.Errorf("revocar accesos de la organización: %w", err)
			}
		}
		return insertAudit(ctx, tx, models.AuditRecord{At: now, ActorID: &actorID, OrganizationID: &id,
			Action: models.ActionOrganizationDeactivate, EntityType: models.EntityOrganization, EntityID: id})
	})
}
