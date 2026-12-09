package handlers

import (
	"net/http"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

func (h *Handler) webAudit(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	if !actor.CanManageUsers() {
		h.webError(w, r, actor, services.ErrForbidden)
		return
	}
	values := r.URL.Query()
	view := &templates.AuditList{Filters: map[string]string{}, Actions: models.Actions}
	for _, name := range auditParams {
		view.Filters[name] = values.Get(name)
	}
	page := templates.Page{Title: "Auditoría", User: &actor, Wide: true, Audit: view}
	var err error
	if page.Organizations, err = h.organizationsFor(r.Context(), actor); err != nil {
		h.webError(w, r, actor, err)
		return
	}

	status := http.StatusOK
	var result services.AuditPage
	q, err := parseAuditQuery(values)
	if err == nil {
		result, err = h.audit.List(r.Context(), actor, q)
	}
	if fields, invalid := isValidation(err); invalid {
		status, page.Error, page.Fields = http.StatusUnprocessableEntity, "Revisa los criterios de búsqueda.", fields
	} else if err != nil {
		h.webError(w, r, actor, err)
		return
	}
	view.Entries, view.Total, view.Page, view.TotalPages = result.Entries, result.Total, result.Page, result.TotalPages
	view.PrevURL, view.NextURL = pageLinks("/app/audit", values, result.Page, result.TotalPages)
	h.render(w, status, "audit.html", page)
}
