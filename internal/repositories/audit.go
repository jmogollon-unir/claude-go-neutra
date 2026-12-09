package repositories

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ticketflow/internal/models"
)

// Audit gestiona el registro de auditoría.
type Audit struct{ db *sql.DB }

// NewAudit crea el repositorio.
func NewAudit(db *sql.DB) *Audit { return &Audit{db: db} }

// insertAudit añade una entrada. Quien modifica datos debe llamarla dentro de la
// misma transacción, para que no exista el cambio sin su registro.
func insertAudit(ctx context.Context, q querier, r models.AuditRecord) error {
	data := r.Data
	if data == nil {
		data = map[string]any{}
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("auditar %s: %w", r.Action, err)
	}
	_, err = q.ExecContext(ctx,
		`INSERT INTO audit_log (at, actor_id, actor_email, organization_id, action, entity_type, entity_id,
		     data, request_id)
		 VALUES (?1, ?2, COALESCE((SELECT email FROM users WHERE id = ?2), ''), ?3, ?4, ?5, NULLIF(?6, 0), ?7, ?8)`,
		toMillis(r.At), r.ActorID, r.OrganizationID, r.Action, r.EntityType, r.EntityID,
		string(encoded), models.RequestID(ctx))
	if err != nil {
		return fmt.Errorf("auditar %s: %w", r.Action, err)
	}
	return nil
}

// Record registra una acción que no modifica otros datos.
func (r *Audit) Record(ctx context.Context, record models.AuditRecord) error {
	return insertAudit(ctx, r.db, record)
}

// AuditFilter selecciona entradas. Los campos vacíos no filtran.
type AuditFilter struct {
	// ScopeOrganizationID limita lo visible, independientemente de los filtros.
	ScopeOrganizationID *int64
	Action              models.Action
	ActorID             *int64
	ActorEmail          string
	EntityType          string
	EntityID            *int64
	OrganizationID      *int64
	From                *time.Time // Inclusive.
	Before              *time.Time // Exclusivo.
}

func (f AuditFilter) where() (string, []any) {
	clauses := []string{"1 = 1"}
	var args []any
	add := func(clause string, value any) {
		clauses = append(clauses, clause)
		args = append(args, value)
	}
	if f.ScopeOrganizationID != nil {
		add("organization_id = ?", *f.ScopeOrganizationID)
	}
	if f.Action != "" {
		add("action = ?", f.Action)
	}
	if f.ActorID != nil {
		add("actor_id = ?", *f.ActorID)
	}
	if f.ActorEmail != "" {
		add("actor_email = ?", f.ActorEmail)
	}
	if f.EntityType != "" {
		add("entity_type = ?", f.EntityType)
	}
	if f.EntityID != nil {
		add("entity_id = ?", *f.EntityID)
	}
	if f.OrganizationID != nil {
		add("organization_id = ?", *f.OrganizationID)
	}
	if f.From != nil {
		add("at >= ?", toMillis(*f.From))
	}
	if f.Before != nil {
		add("at < ?", toMillis(*f.Before))
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// List devuelve las entradas de la más reciente a la más antigua y el total.
func (r *Audit) List(ctx context.Context, f AuditFilter, limit, offset int) ([]models.AuditEntry, int, error) {
	where, args := f.where()
	entries := []models.AuditEntry{}
	total := 0
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`+where, args...).Scan(&total); err != nil {
			return fmt.Errorf("contar auditoría: %w", err)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, at, actor_id, actor_email, organization_id, action, entity_type, entity_id, data, request_id
			 FROM audit_log`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
		if err != nil {
			return fmt.Errorf("consultar auditoría: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				e                    models.AuditEntry
				at                   int64
				actor, org, entityID sql.Null[int64]
				data                 string
			)
			if err := rows.Scan(&e.ID, &at, &actor, &e.ActorEmail, &org, &e.Action, &e.EntityType,
				&entityID, &data, &e.RequestID); err != nil {
				return fmt.Errorf("consultar auditoría: %w", err)
			}
			e.At, e.Data = fromMillis(at), json.RawMessage(data)
			e.ActorID, e.OrganizationID, e.EntityID = optional(actor), optional(org), optional(entityID)
			entries = append(entries, e)
		}
		return rows.Err()
	})
	return entries, total, err
}

func optional(n sql.Null[int64]) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.V
}
