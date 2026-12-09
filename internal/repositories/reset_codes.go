package repositories

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ticketflow/internal/models"
)

// ResetCodes gestiona los códigos de recuperación de contraseña.
type ResetCodes struct{ db *sql.DB }

// NewResetCodes crea el repositorio.
func NewResetCodes(db *sql.DB) *ResetCodes { return &ResetCodes{db: db} }

// Replace guarda un código para el usuario e invalida el anterior. Devuelve
// ErrNotFound si el usuario ya no tiene acceso.
func (r *ResetCodes) Replace(ctx context.Context, userID int64, codeHash []byte, expiresAt, now time.Time) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO password_reset_codes (user_id, code_hash, attempts, expires_at)
			 SELECT u.id, ?, 0, ? FROM users u WHERE u.id = ? AND `+canSignIn+`
			 ON CONFLICT (user_id) DO UPDATE SET
			     code_hash = excluded.code_hash, attempts = 0, expires_at = excluded.expires_at`,
			codeHash, toMillis(expiresAt), userID)
		if err != nil {
			return fmt.Errorf("guardar código de recuperación: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("guardar código de recuperación: %w", err)
		} else if n == 0 {
			return ErrNotFound
		}
		return auditOwnAccount(ctx, tx, userID, models.ActionPasswordResetRequested, now)
	})
}

// Consume canjea el código y, en la misma transacción, cambia la contraseña y
// cierra todas las sesiones del usuario. Devuelve false si el código no es
// válido, ha caducado o superó maxAttempts; en ese caso cuenta un intento.
func (r *ResetCodes) Consume(ctx context.Context, userID int64, codeHash []byte,
	newPasswordHash string, now time.Time, maxAttempts int) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("consumir código: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`DELETE FROM password_reset_codes
		 WHERE user_id = ? AND code_hash = ? AND expires_at > ? AND attempts < ?`,
		userID, codeHash, toMillis(now), maxAttempts)
	if err != nil {
		return false, fmt.Errorf("consumir código: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("consumir código: %w", err)
	}
	if n == 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE password_reset_codes SET attempts = attempts + 1 WHERE user_id = ?`, userID); err != nil {
			return false, fmt.Errorf("registrar intento: %w", err)
		}
		return false, tx.Commit()
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ? WHERE id = ?`, newPasswordHash, userID); err != nil {
		return false, fmt.Errorf("actualizar contraseña: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return false, fmt.Errorf("cerrar sesiones: %w", err)
	}
	if err := auditOwnAccount(ctx, tx, userID, models.ActionPasswordReset, now); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("consumir código: %w", err)
	}
	return true, nil
}
