package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"ticketflow/internal/models"
)

// Sessions gestiona los tokens de acceso emitidos.
type Sessions struct{ db *sql.DB }

// NewSessions crea el repositorio.
func NewSessions(db *sql.DB) *Sessions { return &Sessions{db: db} }

// Create guarda la sesión solo si el usuario tiene acceso y su contraseña sigue
// siendo la verificada (passwordHash). Así, un inicio de sesión concurrente con
// una desactivación o un cambio de contraseña no deja viva ninguna sesión.
// Devuelve ErrNotFound si no se cumplen las condiciones.
func (r *Sessions) Create(ctx context.Context, s models.Session, passwordHash string) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
			 SELECT ?, u.id, ?, ? FROM users u WHERE u.id = ? AND u.password_hash = ? AND `+canSignIn,
			s.TokenHash, toMillis(s.CreatedAt), toMillis(s.ExpiresAt), s.UserID, passwordHash)
		if err != nil {
			return fmt.Errorf("crear sesión: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("crear sesión: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return auditOwnAccount(ctx, tx, s.UserID, models.ActionLogin, s.CreatedAt)
	})
}

// auditOwnAccount registra una acción de un usuario sobre su propia cuenta.
func auditOwnAccount(ctx context.Context, q querier, userID int64, action models.Action, at time.Time) error {
	var org sql.Null[int64]
	if err := q.QueryRowContext(ctx, `SELECT organization_id FROM users WHERE id = ?`, userID).Scan(&org); err != nil {
		return fmt.Errorf("auditar %s: %w", action, err)
	}
	return insertAudit(ctx, q, models.AuditRecord{At: at, ActorID: &userID, OrganizationID: optional(org),
		Action: action, EntityType: models.EntityUser, EntityID: userID})
}

// UserByToken devuelve el propietario de una sesión no expirada en el instante now.
func (r *Sessions) UserByToken(ctx context.Context, tokenHash []byte, now time.Time) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ? AND `+canSignIn, tokenHash, toMillis(now)))
}

// Delete elimina una sesión. No es un error que no exista.
func (r *Sessions) Delete(ctx context.Context, tokenHash []byte, now time.Time) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		var userID int64
		err := tx.QueryRowContext(ctx,
			`DELETE FROM sessions WHERE token_hash = ? RETURNING user_id`, tokenHash).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("eliminar sesión: %w", err)
		}
		return auditOwnAccount(ctx, tx, userID, models.ActionLogout, now)
	})
}

// DeleteExpired purga las sesiones caducadas.
func (r *Sessions) DeleteExpired(ctx context.Context, now time.Time) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, toMillis(now)); err != nil {
		return fmt.Errorf("purgar sesiones: %w", err)
	}
	return nil
}
