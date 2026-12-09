package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"ticketflow/internal/models"
)

// Notifications gestiona las notificaciones.
type Notifications struct{ db *sql.DB }

// NewNotifications crea el repositorio.
func NewNotifications(db *sql.DB) *Notifications { return &Notifications{db: db} }

// insertForUser guarda la notificación de n.UserID si todavía tiene acceso. Se
// llama dentro de la transacción del cambio que la origina. Devuelve false si el
// destinatario no debe recibirla.
func insertForUser(ctx context.Context, q querier, n *models.Notification) (bool, error) {
	err := q.QueryRowContext(ctx,
		`INSERT INTO notifications (user_id, email, type, ticket_id, subject, message, created_at)
		 SELECT u.id, u.email, ?, ?, ?, ?, ? FROM users u WHERE u.id = ? AND `+canSignIn+`
		 RETURNING id, email`,
		n.Type, n.TicketID, n.Subject, n.Message, toMillis(n.CreatedAt), n.UserID).Scan(&n.ID, &n.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("guardar notificación: %w", err)
	}
	return true, nil
}

// MarkDelivered anota que el correo se envió.
func (r *Notifications) MarkDelivered(ctx context.Context, id int64) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE notifications SET delivered = 1 WHERE id = ?`, id); err != nil {
		return fmt.Errorf("marcar notificación: %w", err)
	}
	return nil
}

// ListByUser devuelve las notificaciones del usuario, de la más reciente a la
// más antigua, y el total.
func (r *Notifications) ListByUser(ctx context.Context, userID int64, limit, offset int) ([]models.Notification, int, error) {
	list := []models.Notification{}
	total := 0
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM notifications WHERE user_id = ?`, userID).Scan(&total); err != nil {
			return fmt.Errorf("contar notificaciones: %w", err)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, type, ticket_id, subject, message, created_at, delivered
			 FROM notifications WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
		if err != nil {
			return fmt.Errorf("listar notificaciones: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				n       models.Notification
				ticket  sql.Null[int64]
				created int64
			)
			if err := rows.Scan(&n.ID, &n.Type, &ticket, &n.Subject, &n.Message, &created, &n.Delivered); err != nil {
				return fmt.Errorf("listar notificaciones: %w", err)
			}
			n.TicketID, n.CreatedAt = optional(ticket), fromMillis(created)
			list = append(list, n)
		}
		return rows.Err()
	})
	return list, total, err
}
