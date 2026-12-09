package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Errores de la gestión de tickets.
var (
	ErrTicketClosed  = errors.New("el ticket está cerrado")
	ErrTicketChanged = errors.New("el ticket se ha modificado desde que se abrió")
)

// Límites de los tickets y de los listados.
const (
	MaxTitleLen       = 200
	MaxDescriptionLen = 5000
	MaxCategoryLen    = 50
	MaxTags           = 10
	MaxTagLen         = 30
	DefaultPerPage    = 20
	MaxPerPage        = 100
	maxPage           = 1_000_000
	maxSearchLen      = 200
	maxSearchTerms    = 10
)

// Tickets implementa las reglas de gestión de tickets.
type Tickets struct {
	repo      *repositories.Tickets
	users     *repositories.Users
	now       func() time.Time
	maxExport int
}

// NewTickets crea el servicio.
func NewTickets(repo *repositories.Tickets, users *repositories.Users, now func() time.Time) *Tickets {
	return &Tickets{repo: repo, users: users, now: now, maxExport: MaxExportRows}
}

func (s *Tickets) timestamp() time.Time { return s.now().UTC().Truncate(time.Millisecond) }

// NewTicket son los datos de alta.
type NewTicket struct {
	// OrganizationID solo es obligatorio para el administrador global.
	OrganizationID *int64
	Title          string
	Description    string
	Priority       models.Priority // Vacía equivale a media.
	Category       string
	Tags           []string
}

// TicketChanges describe una modificación parcial: nil significa no cambiar.
type TicketChanges struct {
	Title       *string
	Description *string
	Priority    *models.Priority
	Category    *string
	Tags        *[]string
	Status      *models.Status
	// Assignee distingue no cambiar (nil) de dejar sin asignar (ID nil).
	Assignee *Assignment
	// IfUnmodifiedSince, si no es nil, rechaza el cambio cuando el ticket se ha
	// actualizado después de que el usuario lo leyera.
	IfUnmodifiedSince *time.Time
}

// Assignment es el agente que debe quedar asignado.
type Assignment struct{ ID *int64 }

func (c TicketChanges) changesContent() bool {
	return c.Title != nil || c.Description != nil || c.Priority != nil || c.Category != nil || c.Tags != nil
}

func (c TicketChanges) empty() bool {
	return !c.changesContent() && c.Status == nil && c.Assignee == nil
}

func normalizeDescription(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func normalizeTags(tags []string) []string {
	out := []string{}
	for _, tag := range tags {
		if tag = strings.ToLower(strings.TrimSpace(tag)); tag != "" {
			out = append(out, tag)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// normalizeTicket limpia y valida el contenido de un ticket.
func normalizeTicket(t *models.Ticket) error {
	t.Title = strings.TrimSpace(t.Title)
	t.Description = normalizeDescription(t.Description)
	t.Category = strings.ToLower(strings.TrimSpace(t.Category))
	t.Tags = normalizeTags(t.Tags)

	fields := map[string]string{}
	line := func(field, value string, max int, label string) {
		n := utf8.RuneCountInString(value)
		if n == 0 || n > max || strings.ContainsFunc(value, unicode.IsControl) {
			fields[field] = fmt.Sprintf("%s debe tener entre 1 y %d caracteres en una sola línea.", label, max)
		}
	}
	line("title", t.Title, MaxTitleLen, "El título")
	line("category", t.Category, MaxCategoryLen, "La categoría")

	n := utf8.RuneCountInString(t.Description)
	if n == 0 || n > MaxDescriptionLen || strings.ContainsFunc(t.Description, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	}) {
		fields["description"] = fmt.Sprintf("La descripción debe tener entre 1 y %d caracteres.", MaxDescriptionLen)
	}
	if !t.Priority.Valid() {
		fields["priority"] = "La prioridad debe ser low, medium, high o urgent."
	}
	validTags := len(t.Tags) <= MaxTags
	for _, tag := range t.Tags {
		// La coma separa etiquetas en formularios y consultas.
		if utf8.RuneCountInString(tag) > MaxTagLen || strings.ContainsRune(tag, ',') ||
			strings.ContainsFunc(tag, unicode.IsControl) {
			validTags = false
		}
	}
	if !validTags {
		fields["tags"] = fmt.Sprintf("Se admiten %d etiquetas de hasta %d caracteres, sin comas.", MaxTags, MaxTagLen)
	}
	return asError(fields)
}

// Create abre un ticket en la organización del actor.
func (s *Tickets) Create(ctx context.Context, actor models.User, in NewTicket) (models.Ticket, error) {
	t, err := s.repo.Create(ctx, actor.ID, func(actor models.User) (models.Ticket, error) {
		var orgID int64
		switch {
		case actor.Role == models.RoleGlobalAdmin:
			if in.OrganizationID == nil {
				return models.Ticket{}, &ValidationError{Fields: map[string]string{
					"organization_id": "Indica la organización del ticket."}}
			}
			orgID = *in.OrganizationID
		case actor.OrganizationID == nil:
			return models.Ticket{}, ErrForbidden
		case in.OrganizationID != nil && *in.OrganizationID != *actor.OrganizationID:
			return models.Ticket{}, ErrForbidden
		default:
			orgID = *actor.OrganizationID
		}

		now := s.timestamp()
		t := models.Ticket{
			OrganizationID: orgID, Title: in.Title, Description: in.Description, Priority: in.Priority,
			Status: models.StatusOpen, Category: in.Category, Tags: in.Tags, CreatorID: actor.ID,
			CreatedAt: now, UpdatedAt: now,
		}
		if t.Priority == "" {
			t.Priority = models.PriorityMedium
		}
		return t, normalizeTicket(&t)
	})
	return t, fromRepository(err)
}

// Get devuelve un ticket visible para el actor. Los ajenos se tratan como
// inexistentes para no revelar su existencia.
func (s *Tickets) Get(ctx context.Context, actor models.User, id int64) (models.Ticket, error) {
	t, err := s.repo.ByID(ctx, id)
	if err != nil {
		return models.Ticket{}, fromRepository(err)
	}
	if !actor.CanSeeTicket(t) {
		return models.Ticket{}, ErrNotFound
	}
	return t, nil
}

// Update aplica los cambios respetando los permisos de cada campo.
func (s *Tickets) Update(ctx context.Context, actor models.User, id int64, c TicketChanges) (models.Ticket, error) {
	if c.empty() {
		return models.Ticket{}, &ValidationError{Fields: map[string]string{"body": "Indica al menos un campo."}}
	}
	t, err := s.repo.Update(ctx, actor.ID, id,
		func(actor models.User, t *models.Ticket, user repositories.UserLookup) error {
			if !actor.CanSeeTicket(*t) {
				return ErrNotFound
			}
			if c.IfUnmodifiedSince != nil && !t.UpdatedAt.Equal(*c.IfUnmodifiedSince) {
				return ErrTicketChanged
			}
			if !actor.IsStaff() {
				if c.Status != nil || c.Assignee != nil {
					return ErrForbidden
				}
				if t.Status == models.StatusClosed {
					return ErrTicketClosed
				}
			}
			if c.Title != nil {
				t.Title = *c.Title
			}
			if c.Description != nil {
				t.Description = *c.Description
			}
			if c.Priority != nil {
				t.Priority = *c.Priority
			}
			if c.Category != nil {
				t.Category = *c.Category
			}
			if c.Tags != nil {
				t.Tags = *c.Tags
			}
			if c.changesContent() {
				if err := normalizeTicket(t); err != nil {
					return err
				}
			}
			if c.Status != nil {
				if !c.Status.Valid() {
					return &ValidationError{Fields: map[string]string{
						"status": "El estado debe ser open, in_progress, on_hold, resolved o closed."}}
				}
				switch {
				case *c.Status != models.StatusClosed:
					t.ClosedAt = nil
				case t.Status != models.StatusClosed:
					at := s.timestamp()
					t.ClosedAt = &at
				}
				t.Status = *c.Status
			}
			if c.Assignee != nil {
				if err := assign(t, c.Assignee.ID, user); err != nil {
					return err
				}
			}
			t.UpdatedAt = s.timestamp()
			return nil
		})
	return t, fromRepository(err)
}

// assign valida que el nuevo asignado sea un agente activo de la organización.
// Mantener el actual no se revalida: puede ser un agente ya dado de baja.
func assign(t *models.Ticket, id *int64, user repositories.UserLookup) error {
	if id == nil || (t.AssigneeID != nil && *t.AssigneeID == *id) {
		t.AssigneeID = id
		return nil
	}
	agent, err := user(*id)
	if err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return err
	}
	if err != nil || agent.Role != models.RoleAgent || !agent.Active || !agent.BelongsTo(t.OrganizationID) {
		return &ValidationError{Fields: map[string]string{
			"assignee_id": "Debe ser un agente activo de la organización del ticket."}}
	}
	t.AssigneeID = id
	return nil
}

// Delete elimina un ticket. Reservado a los administradores.
func (s *Tickets) Delete(ctx context.Context, actor models.User, id int64) error {
	return fromRepository(s.repo.Delete(ctx, actor.ID, id, func(actor models.User, t models.Ticket) error {
		if !actor.CanSeeTicket(t) {
			return ErrNotFound
		}
		if !actor.CanManageUsersOf(t.OrganizationID) {
			return ErrForbidden
		}
		return nil
	}))
}

// TicketQuery son los criterios de búsqueda indicados por el cliente.
type TicketQuery struct {
	Text           string
	Status         models.Status
	Priority       models.Priority
	Category       string
	Tag            string
	AssigneeID     *int64
	Unassigned     bool
	OrganizationID *int64
	CreatedFrom    *time.Time // Inclusive.
	CreatedBefore  *time.Time // Exclusivo.
	Sort           string     // Vacío equivale a created_at.
	Dir            string     // asc o desc; vacío equivale a desc.
	Page           int        // 0 equivale a 1.
	PerPage        int        // 0 equivale a DefaultPerPage.
}

// TicketPage es una página de resultados.
type TicketPage struct {
	Tickets    []models.Ticket `json:"tickets"`
	Page       int             `json:"page"`
	PerPage    int             `json:"per_page"`
	Total      int             `json:"total"`
	TotalPages int             `json:"total_pages"`
}

// filter valida los criterios y les añade la visibilidad del actor. visible es
// false si el actor no puede ver ningún ticket.
func (q TicketQuery) filter(actor models.User) (f repositories.TicketFilter, visible bool, err error) {
	fields := map[string]string{}
	terms := strings.Fields(q.Text)
	if utf8.RuneCountInString(q.Text) > maxSearchLen || len(terms) > maxSearchTerms {
		fields["q"] = fmt.Sprintf("La búsqueda admite %d caracteres y %d palabras.", maxSearchLen, maxSearchTerms)
	}
	if q.Status != "" && !q.Status.Valid() {
		fields["status"] = "Estado desconocido."
	}
	if q.Priority != "" && !q.Priority.Valid() {
		fields["priority"] = "Prioridad desconocida."
	}
	if q.CreatedFrom != nil && q.CreatedBefore != nil && !q.CreatedFrom.Before(*q.CreatedBefore) {
		fields["created_to"] = "El final del rango es anterior al inicio."
	}
	if err := asError(fields); err != nil {
		return f, false, err
	}

	f = repositories.TicketFilter{
		Terms: terms, Status: q.Status, Priority: q.Priority,
		Category:   strings.ToLower(strings.TrimSpace(q.Category)),
		Tag:        strings.ToLower(strings.TrimSpace(q.Tag)),
		AssigneeID: q.AssigneeID, Unassigned: q.Unassigned, OrganizationID: q.OrganizationID,
		CreatedFrom: q.CreatedFrom, CreatedBefore: q.CreatedBefore,
	}
	if actor.Role != models.RoleGlobalAdmin {
		if actor.OrganizationID == nil {
			return f, false, nil
		}
		f.ScopeOrganizationID = actor.OrganizationID
		if !actor.IsStaff() {
			f.ScopeCreatorID = &actor.ID
		}
	}
	return f, true, nil
}

// normalizeSort aplica la ordenación por defecto y valida la indicada.
func (q *TicketQuery) normalizeSort(fields map[string]string) {
	if q.Sort == "" {
		q.Sort = "created_at"
	}
	if q.Dir == "" {
		q.Dir = "desc"
	}
	if !repositories.IsSortField(q.Sort) {
		fields["sort"] = "Campos admitidos: " + strings.Join(repositories.SortFields(), ", ") + "."
	}
	if q.Dir != "asc" && q.Dir != "desc" {
		fields["dir"] = "Debe ser asc o desc."
	}
}

// List busca, filtra, ordena y pagina los tickets visibles para el actor.
func (s *Tickets) List(ctx context.Context, actor models.User, q TicketQuery) (TicketPage, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.PerPage == 0 {
		q.PerPage = DefaultPerPage
	}
	fields := map[string]string{}
	q.normalizeSort(fields)
	if q.Page < 1 || q.Page > maxPage {
		fields["page"] = fmt.Sprintf("Debe estar entre 1 y %d.", maxPage)
	}
	if q.PerPage < 1 || q.PerPage > MaxPerPage {
		fields["per_page"] = fmt.Sprintf("Debe estar entre 1 y %d.", MaxPerPage)
	}
	if err := asError(fields); err != nil {
		return TicketPage{}, err
	}
	filter, visible, err := q.filter(actor)
	if err != nil {
		return TicketPage{}, err
	}
	page := TicketPage{Tickets: []models.Ticket{}, Page: q.Page, PerPage: q.PerPage}
	if !visible {
		return page, nil
	}
	page.Tickets, page.Total, err = s.repo.List(ctx, filter, q.Sort, q.Dir == "desc", q.PerPage, (q.Page-1)*q.PerPage)
	if err != nil {
		return TicketPage{}, err
	}
	page.TotalPages = (page.Total + q.PerPage - 1) / q.PerPage
	return page, nil
}

// CountByStatus cuenta los tickets visibles por estado, con los mismos filtros
// que List. Incluye los estados sin tickets.
func (s *Tickets) CountByStatus(ctx context.Context, actor models.User, q TicketQuery) (map[models.Status]int, error) {
	filter, visible, err := q.filter(actor)
	if err != nil {
		return nil, err
	}
	if !visible {
		counts := map[models.Status]int{}
		for _, status := range models.Statuses {
			counts[status] = 0
		}
		return counts, nil
	}
	return s.repo.CountByStatus(ctx, filter)
}

// Agents devuelve los agentes activos de una organización, para asignar y
// filtrar. Solo para el personal de esa organización.
func (s *Tickets) Agents(ctx context.Context, actor models.User, organizationID int64) ([]models.User, error) {
	if !actor.IsStaff() || (actor.Role != models.RoleGlobalAdmin && !actor.BelongsTo(organizationID)) {
		return nil, ErrForbidden
	}
	members, err := s.users.ListByOrganization(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(members, func(u models.User) bool {
		return u.Role != models.RoleAgent || !u.Active
	}), nil
}
