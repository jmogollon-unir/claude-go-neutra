package services

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Notifications envía y consulta las notificaciones.
type Notifications struct {
	repo    *repositories.Notifications
	mailer  mail.Sender
	baseURL string
	logger  *slog.Logger
}

// NewNotifications crea el servicio.
func NewNotifications(repo *repositories.Notifications, mailer mail.Sender, baseURL string,
	logger *slog.Logger) *Notifications {
	return &Notifications{repo: repo, mailer: mailer, baseURL: baseURL, logger: logger}
}

// Deliver envía notificaciones ya guardadas. El cambio que las origina ya está
// confirmado, así que un fallo se registra y no se propaga.
func (s *Notifications) Deliver(ctx context.Context, pending []models.Notification) {
	ctx = context.WithoutCancel(ctx) // Aunque el cliente corte la petición.
	for _, n := range pending {
		body := n.Message
		if n.TicketID != nil {
			body += "\n" + s.baseURL + "/app/tickets/" + strconv.FormatInt(*n.TicketID, 10)
		}
		err := s.mailer.Send(ctx, mail.Message{To: n.Email, Subject: n.Subject, Body: body})
		if err == nil {
			err = s.repo.MarkDelivered(ctx, n.ID)
		}
		if err != nil {
			s.logger.ErrorContext(ctx, "no se pudo entregar la notificación", "notification_id", n.ID, "error", err)
		}
	}
}

// NotificationPage es una página de notificaciones.
type NotificationPage struct {
	Notifications []models.Notification `json:"notifications"`
	Page          int                   `json:"page"`
	PerPage       int                   `json:"per_page"`
	Total         int                   `json:"total"`
	TotalPages    int                   `json:"total_pages"`
}

// List devuelve las notificaciones del propio usuario.
func (s *Notifications) List(ctx context.Context, actor models.User, page, perPage int) (NotificationPage, error) {
	fields := map[string]string{}
	normalizePaging(&page, &perPage, fields)
	if err := asError(fields); err != nil {
		return NotificationPage{}, err
	}
	result := NotificationPage{Page: page, PerPage: perPage}
	var err error
	result.Notifications, result.Total, err = s.repo.ListByUser(ctx, actor.ID, perPage, (page-1)*perPage)
	if err != nil {
		return NotificationPage{}, err
	}
	result.TotalPages = totalPages(result.Total, perPage)
	return result, nil
}

// ticketNotifications decide a quién avisar de un cambio. Nadie recibe aviso de
// lo que ha hecho él mismo.
func ticketNotifications(now time.Time) func(models.User, models.Ticket, models.Ticket) []models.Notification {
	return func(actor models.User, prev, t models.Ticket) []models.Notification {
		var out []models.Notification
		add := func(userID int64, kind models.NotificationType, subject, message string) {
			if userID != actor.ID {
				out = append(out, models.Notification{UserID: &userID, Type: kind, TicketID: &t.ID,
					Subject: subject, Message: message, CreatedAt: now})
			}
		}
		if t.AssigneeID != nil && (prev.AssigneeID == nil || *prev.AssigneeID != *t.AssigneeID) {
			add(*t.AssigneeID, models.NotificationAssigned,
				fmt.Sprintf("Ticket #%d asignado", t.ID),
				fmt.Sprintf("Se te ha asignado el ticket #%d, «%s».", t.ID, t.Title))
		}
		if prev.Status != t.Status {
			subject := fmt.Sprintf("Ticket #%d: %s", t.ID, t.Status.Label())
			message := fmt.Sprintf("El ticket #%d, «%s», ha pasado de «%s» a «%s».",
				t.ID, t.Title, prev.Status.Label(), t.Status.Label())
			add(t.CreatorID, models.NotificationStatus, subject, message)
			if t.AssigneeID != nil && *t.AssigneeID != t.CreatorID {
				add(*t.AssigneeID, models.NotificationStatus, subject, message)
			}
		}
		return out
	}
}
