package handlers

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

var sortOptions = []templates.Option{
	{Value: "created_at", Label: "Fecha de creación"},
	{Value: "updated_at", Label: "Fecha de actualización"},
	{Value: "id", Label: "Número"},
	{Value: "title", Label: "Título"},
	{Value: "description", Label: "Descripción"},
	{Value: "priority", Label: "Prioridad"},
	{Value: "status", Label: "Estado"},
	{Value: "category", Label: "Categoría"},
	{Value: "tags", Label: "Etiquetas"},
	{Value: "organization", Label: "Organización"},
	{Value: "creator", Label: "Creador"},
	{Value: "assignee", Label: "Agente"},
}

// organizationsFor devuelve las organizaciones que puede elegir el
// administrador global; para el resto, ninguna.
func (h *Handler) organizationsFor(ctx context.Context, actor models.User) ([]models.Organization, error) {
	if !actor.CanManageOrganizations() {
		return nil, nil
	}
	return h.orgs.List(ctx, actor)
}

// agentOptions reúne los agentes activos de las organizaciones indicadas.
func (h *Handler) agentOptions(ctx context.Context, actor models.User, orgIDs ...int64) ([]templates.Option, error) {
	var options []templates.Option
	for _, id := range orgIDs {
		agents, err := h.tickets.Agents(ctx, actor, id)
		if err != nil {
			return nil, err
		}
		for _, a := range agents {
			options = append(options, templates.Option{Value: strconv.FormatInt(a.ID, 10), Label: a.Name})
		}
	}
	return options, nil
}

// pageLinks construye los enlaces de paginación conservando los criterios.
func pageLinks(path string, values url.Values, page, totalPages int) (prev, next string) {
	link := func(n int) string {
		v := maps.Clone(values)
		v.Set("page", strconv.Itoa(n))
		return path + "?" + v.Encode()
	}
	if page > 1 {
		// Desde una página fuera de rango se vuelve a la última con datos.
		prev = link(max(1, min(page-1, totalPages)))
	}
	if page < totalPages {
		next = link(page + 1)
	}
	return prev, next
}

// ticketControls prepara los desplegables y valores del formulario de filtros.
func (h *Handler) ticketControls(ctx context.Context, actor models.User, values url.Values) (templates.Page, error) {
	list := &templates.TicketList{
		Filters: map[string]string{}, Statuses: models.Statuses, Priorities: models.Priorities,
		SortOptions: sortOptions,
	}
	for _, name := range listParams {
		list.Filters[name] = values.Get(name)
	}
	page := templates.Page{Title: "Tickets", User: &actor, Wide: true, List: list}

	var err error
	if page.Organizations, err = h.organizationsFor(ctx, actor); err != nil {
		return page, err
	}
	if actor.IsStaff() {
		var orgIDs []int64
		if actor.OrganizationID != nil {
			orgIDs = []int64{*actor.OrganizationID}
		}
		for _, o := range page.Organizations {
			orgIDs = append(orgIDs, o.ID)
		}
		list.Agents, err = h.agentOptions(ctx, actor, orgIDs...)
	}
	return page, err
}

func (h *Handler) webTickets(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	page, err := h.ticketControls(r.Context(), actor, values)
	if err != nil {
		h.webError(w, r, actor, err)
		return
	}
	list := page.List
	// El enlace de exportación conserva los criterios, no la paginación.
	criteria := maps.Clone(values)
	criteria.Del("page")
	criteria.Del("per_page")
	list.ExportURL = "/app/export"
	if len(criteria) > 0 {
		list.ExportURL += "?" + criteria.Encode()
	}

	status := http.StatusOK
	var result services.TicketPage
	q, err := parseTicketQuery(values, listParams)
	if err == nil {
		result, err = h.tickets.List(r.Context(), actor, q)
	}
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		status, page.Error, page.Fields = http.StatusUnprocessableEntity, "Revisa los criterios de búsqueda.", ve.Fields
	case err != nil:
		h.webError(w, r, actor, err)
		return
	}
	list.Tickets, list.Total, list.Page, list.TotalPages = result.Tickets, result.Total, result.Page, result.TotalPages
	list.PrevURL, list.NextURL = pageLinks("/app/tickets", values, result.Page, result.TotalPages)
	h.render(w, status, "tickets.html", page)
}

// ticketForm completa las listas desplegables y los permisos del formulario.
func (h *Handler) ticketForm(ctx context.Context, actor models.User, page *templates.Page) error {
	form := page.Form
	form.Staff = actor.IsStaff()
	form.Statuses, form.Priorities = models.Statuses, models.Priorities

	orgs, err := h.organizationsFor(ctx, actor)
	if err != nil {
		return err
	}
	if form.Ticket == nil {
		for _, o := range orgs {
			if o.Active {
				page.Organizations = append(page.Organizations, o)
			}
		}
		form.Editable = actor.OrganizationID != nil || len(page.Organizations) > 0
		return nil
	}

	form.Editable = form.Staff || form.Ticket.Status != models.StatusClosed
	for _, o := range orgs {
		if o.ID == form.Ticket.OrganizationID && !o.Active {
			form.Editable = false
		}
	}
	if !form.Staff {
		return nil
	}
	if form.Agents, err = h.agentOptions(ctx, actor, form.Ticket.OrganizationID); err != nil {
		return err
	}
	// El asignado actual se ofrece aunque ya no sea un agente activo.
	if t := form.Ticket; t.AssigneeID != nil {
		current := templates.Option{Value: strconv.FormatInt(*t.AssigneeID, 10), Label: t.AssigneeName}
		found := false
		for _, a := range form.Agents {
			found = found || a.Value == current.Value
		}
		if !found {
			form.Agents = append(form.Agents, current)
		}
	}
	return nil
}

func (h *Handler) renderTicketForm(w http.ResponseWriter, r *http.Request, actor models.User,
	status int, page templates.Page) {
	page.User, page.Wide = &actor, true
	page.Title = "Nuevo ticket"
	if t := page.Form.Ticket; t != nil {
		page.Title = "Ticket #" + strconv.FormatInt(t.ID, 10)
	}
	if err := h.ticketForm(r.Context(), actor, &page); err != nil {
		h.webError(w, r, actor, err)
		return
	}
	h.render(w, status, "ticket_form.html", page)
}

func (h *Handler) webNewTicket(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	h.renderTicketForm(w, r, actor, http.StatusOK,
		templates.Page{Form: &templates.TicketForm{Priority: models.PriorityMedium}})
}

// storedForm rellena el formulario con los datos guardados.
func storedForm(t models.Ticket) *templates.TicketForm {
	form := &templates.TicketForm{
		Ticket: &t, Title: t.Title, Description: t.Description, Category: t.Category,
		Tags: strings.Join(t.Tags, ", "), Priority: t.Priority, Status: t.Status,
		Version: t.UpdatedAt.UnixMilli(),
	}
	if t.AssigneeID != nil {
		form.AssigneeID = strconv.FormatInt(*t.AssigneeID, 10)
	}
	return form
}

// ticketFromPath carga el ticket de la ruta. Si falla, ya ha respondido.
func (h *Handler) ticketFromPath(w http.ResponseWriter, r *http.Request, actor models.User) (models.Ticket, bool) {
	id, ok := positiveID(r.PathValue("ticketID"))
	if !ok {
		h.webError(w, r, actor, services.ErrNotFound)
		return models.Ticket{}, false
	}
	t, err := h.tickets.Get(r.Context(), actor, *id)
	if err != nil {
		h.webError(w, r, actor, err)
		return models.Ticket{}, false
	}
	return t, true
}

func (h *Handler) webEditTicket(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	t, ok := h.ticketFromPath(w, r, actor)
	if !ok {
		return
	}
	page := templates.Page{Form: storedForm(t)}
	switch {
	case r.URL.Query().Has("created"):
		page.Notice = "Ticket creado."
	case r.URL.Query().Has("saved"):
		page.Notice = "Cambios guardados."
	}
	h.renderTicketForm(w, r, actor, http.StatusOK, page)
}

// ticketError traduce un error al guardar a un estado y un mensaje en el
// formulario; ok es false si no es un error que el usuario pueda corregir.
func ticketError(err error, page *templates.Page) (status int, ok bool) {
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Fields = ve.Fields
		page.Error = "Revisa los campos indicados."
		return http.StatusUnprocessableEntity, true
	case errors.Is(err, services.ErrTicketClosed):
		page.Error = "El ticket está cerrado y no admite cambios."
	case errors.Is(err, services.ErrTicketChanged):
		page.Error = "Otra persona ha modificado el ticket. Recarga la página y repite tus cambios."
	case errors.Is(err, services.ErrOrganizationInactive):
		page.Error = "La organización está desactivada."
	default:
		return 0, false
	}
	return http.StatusConflict, true
}

func (h *Handler) webCreateTicket(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok || !h.parseForm(w, r) {
		return
	}
	f := r.PostForm
	form := &templates.TicketForm{
		Title: f.Get("title"), Description: f.Get("description"), Category: f.Get("category"),
		Tags: f.Get("tags"), Priority: models.Priority(f.Get("priority")),
	}
	var orgID *int64
	if id, valid := positiveID(f.Get("organization_id")); valid {
		orgID, form.OrganizationID = id, *id
	}
	t, err := h.tickets.Create(r.Context(), actor, services.NewTicket{
		OrganizationID: orgID, Title: form.Title, Description: form.Description,
		Priority: form.Priority, Category: form.Category, Tags: strings.Split(form.Tags, ","),
	})
	if err == nil {
		http.Redirect(w, r, "/app/tickets/"+strconv.FormatInt(t.ID, 10)+"?created=1", http.StatusSeeOther)
		return
	}
	page := templates.Page{Form: form}
	status, ok := ticketError(err, &page)
	if !ok {
		h.webError(w, r, actor, err)
		return
	}
	h.renderTicketForm(w, r, actor, status, page)
}

func (h *Handler) webUpdateTicket(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok || !h.parseForm(w, r) {
		return
	}
	t, ok := h.ticketFromPath(w, r, actor)
	if !ok {
		return
	}
	f := r.PostForm
	title, description, category := f.Get("title"), f.Get("description"), f.Get("category")
	priority, tags := models.Priority(f.Get("priority")), strings.Split(f.Get("tags"), ",")
	version, err := strconv.ParseInt(f.Get("version"), 10, 64)
	if err != nil {
		http.Error(w, "Formulario no válido.", http.StatusBadRequest)
		return
	}
	seen := time.UnixMilli(version)
	changes := services.TicketChanges{Title: &title, Description: &description, Category: &category,
		Priority: &priority, Tags: &tags, IfUnmodifiedSince: &seen}

	form := storedForm(t)
	form.Title, form.Description, form.Category = title, description, category
	form.Tags, form.Priority, form.Version = f.Get("tags"), priority, version
	if actor.IsStaff() {
		status := models.Status(f.Get("status"))
		var assignment services.Assignment
		if raw := f.Get("assignee_id"); raw != "" {
			id, valid := positiveID(raw)
			if !valid {
				http.Error(w, "Formulario no válido.", http.StatusBadRequest)
				return
			}
			assignment.ID = id
		}
		changes.Status, changes.Assignee = &status, &assignment
		form.Status, form.AssigneeID = status, f.Get("assignee_id")
	}

	_, err = h.tickets.Update(r.Context(), actor, t.ID, changes)
	if err == nil {
		http.Redirect(w, r, "/app/tickets/"+strconv.FormatInt(t.ID, 10)+"?saved=1", http.StatusSeeOther)
		return
	}
	page := templates.Page{Form: form}
	status, ok := ticketError(err, &page)
	if !ok {
		h.webError(w, r, actor, err)
		return
	}
	h.renderTicketForm(w, r, actor, status, page)
}
