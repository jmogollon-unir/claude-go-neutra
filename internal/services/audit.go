package services

import (
	"context"
	"fmt"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// normalizePaging aplica los valores por defecto y valida la paginación.
func normalizePaging(page, perPage *int, fields map[string]string) {
	if *page == 0 {
		*page = 1
	}
	if *perPage == 0 {
		*perPage = DefaultPerPage
	}
	if *page < 1 || *page > maxPage {
		fields["page"] = fmt.Sprintf("Debe estar entre 1 y %d.", maxPage)
	}
	if *perPage < 1 || *perPage > MaxPerPage {
		fields["per_page"] = fmt.Sprintf("Debe estar entre 1 y %d.", MaxPerPage)
	}
}

func totalPages(total, perPage int) int { return (total + perPage - 1) / perPage }

// Audit consulta el registro de auditoría y anota las acciones sin escritura.
type Audit struct {
	repo *repositories.Audit
	now  func() time.Time
}

// NewAudit crea el servicio.
func NewAudit(repo *repositories.Audit, now func() time.Time) *Audit {
	return &Audit{repo: repo, now: now}
}

// AuditQuery son los criterios de consulta.
type AuditQuery struct {
	Action         models.Action
	ActorID        *int64
	ActorEmail     string
	EntityType     string
	EntityID       *int64
	OrganizationID *int64
	From           *time.Time // Inclusive.
	Before         *time.Time // Exclusivo.
	Page, PerPage  int
}

// AuditPage es una página de entradas.
type AuditPage struct {
	Entries    []models.AuditEntry `json:"entries"`
	Page       int                 `json:"page"`
	PerPage    int                 `json:"per_page"`
	Total      int                 `json:"total"`
	TotalPages int                 `json:"total_pages"`
}

// List devuelve el registro: completo para el administrador global y el de su
// organización para el administrador de organización.
func (s *Audit) List(ctx context.Context, actor models.User, q AuditQuery) (AuditPage, error) {
	if !actor.CanManageUsers() {
		return AuditPage{}, ErrForbidden
	}
	fields := map[string]string{}
	normalizePaging(&q.Page, &q.PerPage, fields)
	if q.Action != "" && !q.Action.Valid() {
		fields["action"] = "Acción desconocida."
	}
	switch q.EntityType {
	case "", models.EntityUser, models.EntityOrganization, models.EntityTicket:
	default:
		fields["entity_type"] = "Debe ser user, organization o ticket."
	}
	if q.From != nil && q.Before != nil && !q.From.Before(*q.Before) {
		fields["to"] = "El final del rango es anterior al inicio."
	}
	if err := asError(fields); err != nil {
		return AuditPage{}, err
	}
	filter := repositories.AuditFilter{
		Action: q.Action, ActorID: q.ActorID, ActorEmail: NormalizeEmail(q.ActorEmail),
		EntityType: q.EntityType, EntityID: q.EntityID, OrganizationID: q.OrganizationID,
		From: q.From, Before: q.Before,
	}
	if actor.Role != models.RoleGlobalAdmin {
		if actor.OrganizationID == nil {
			return AuditPage{}, ErrForbidden
		}
		filter.ScopeOrganizationID = actor.OrganizationID
	}
	page := AuditPage{Page: q.Page, PerPage: q.PerPage}
	var err error
	page.Entries, page.Total, err = s.repo.List(ctx, filter, q.PerPage, (q.Page-1)*q.PerPage)
	if err != nil {
		return AuditPage{}, err
	}
	page.TotalPages = totalPages(page.Total, q.PerPage)
	return page, nil
}

// RecordExport anota una exportación. Si falla, no debe entregarse el archivo.
func (s *Audit) RecordExport(ctx context.Context, actor models.User, action models.Action, data map[string]any) error {
	return s.repo.Record(ctx, models.AuditRecord{
		At: s.now(), ActorID: &actor.ID, OrganizationID: actor.OrganizationID, Action: action,
		EntityType: models.EntityUser, EntityID: actor.ID, Data: data,
	})
}
