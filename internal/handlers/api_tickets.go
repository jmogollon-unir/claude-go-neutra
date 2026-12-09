package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

type createTicketRequest struct {
	OrganizationID *int64          `json:"organization_id"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	Priority       models.Priority `json:"priority"`
	Category       string          `json:"category"`
	Tags           []string        `json:"tags"`
}

type updateTicketRequest struct {
	Title       *string          `json:"title"`
	Description *string          `json:"description"`
	Priority    *models.Priority `json:"priority"`
	Category    *string          `json:"category"`
	Tags        *[]string        `json:"tags"`
}

type statusRequest struct {
	Status models.Status `json:"status"`
}

type assigneeRequest struct {
	// Obligatorio; null deja el ticket sin asignar.
	AssigneeID json.RawMessage `json:"assignee_id"`
}

type countsResponse struct {
	Counts map[models.Status]int `json:"counts"`
	Total  int                   `json:"total"`
}

// ticketQuery lee los criterios de la URL. Si falla, ya ha escrito la respuesta.
func (h *Handler) ticketQuery(w http.ResponseWriter, r *http.Request, allowed []string) (services.TicketQuery, bool) {
	// r.URL.Query() descartaría en silencio los pares mal formados.
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_query", "La cadena de consulta no es válida.")
		return services.TicketQuery{}, false
	}
	q, err := parseTicketQuery(values, allowed)
	if err != nil {
		h.serviceError(w, r, err)
		return q, false
	}
	return q, true
}

func (h *Handler) apiListTickets(w http.ResponseWriter, r *http.Request) {
	q, ok := h.ticketQuery(w, r, listParams)
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	page, err := h.tickets.List(r.Context(), actor, q)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, page)
}

func (h *Handler) apiCountTickets(w http.ResponseWriter, r *http.Request) {
	q, ok := h.ticketQuery(w, r, filterParams)
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	counts, err := h.tickets.CountByStatus(r.Context(), actor, q)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	res := countsResponse{Counts: counts}
	for _, n := range counts {
		res.Total += n
	}
	h.writeJSON(w, http.StatusOK, res)
}

func (h *Handler) apiCreateTicket(w http.ResponseWriter, r *http.Request) {
	var req createTicketRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	actor, _ := UserFromContext(r.Context())
	t, err := h.tickets.Create(r.Context(), actor, services.NewTicket(req))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, t)
}

func (h *Handler) apiGetTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "ticketID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	t, err := h.tickets.Get(r.Context(), actor, id)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, t)
}

func (h *Handler) changeTicket(w http.ResponseWriter, r *http.Request, changes services.TicketChanges) {
	id, ok := h.pathID(w, r, "ticketID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	t, err := h.tickets.Update(r.Context(), actor, id, changes)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, t)
}

func (h *Handler) apiUpdateTicket(w http.ResponseWriter, r *http.Request) {
	var req updateTicketRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	h.changeTicket(w, r, services.TicketChanges{Title: req.Title, Description: req.Description,
		Priority: req.Priority, Category: req.Category, Tags: req.Tags})
}

func (h *Handler) apiChangeStatus(w http.ResponseWriter, r *http.Request) {
	var req statusRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	h.changeTicket(w, r, services.TicketChanges{Status: &req.Status})
}

func (h *Handler) apiAssignTicket(w http.ResponseWriter, r *http.Request) {
	var req assigneeRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	var assignment services.Assignment
	if req.AssigneeID == nil || json.Unmarshal(req.AssigneeID, &assignment.ID) != nil {
		h.serviceError(w, r, &services.ValidationError{Fields: map[string]string{
			"assignee_id": "Indica el identificador del agente o null."}})
		return
	}
	h.changeTicket(w, r, services.TicketChanges{Assignee: &assignment})
}

func (h *Handler) apiDeleteTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "ticketID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	if err := h.tickets.Delete(r.Context(), actor, id); err != nil {
		h.serviceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
