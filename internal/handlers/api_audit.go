package handlers

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

var (
	pagingParams = []string{"page", "per_page"}
	auditParams  = append([]string{"action", "user_id", "user_email", "entity_type", "entity_id",
		"organization_id", "from", "to"}, pagingParams...)
)

// parseParams recorre los parámetros no vacíos y rechaza los desconocidos o
// repetidos. set devuelve false si el valor no es válido.
func parseParams(values url.Values, allowed []string, set func(name, value string) bool) error {
	fields := map[string]string{}
	for name, all := range values {
		switch {
		case !slices.Contains(allowed, name):
			fields[name] = "Parámetro desconocido."
		case len(all) > 1:
			fields[name] = "Indica el parámetro una sola vez."
		case all[0] != "" && !set(name, all[0]):
			fields[name] = "Valor no válido."
		}
	}
	if len(fields) > 0 {
		return &services.ValidationError{Fields: fields}
	}
	return nil
}

func positiveInt(s string, dst *int) bool {
	n, err := strconv.Atoi(s)
	*dst = n
	return err == nil && n > 0
}

func parseAuditQuery(values url.Values) (services.AuditQuery, error) {
	var q services.AuditQuery
	err := parseParams(values, auditParams, func(name, v string) bool {
		ok := true
		switch name {
		case "action":
			q.Action = models.Action(v)
		case "user_id":
			q.ActorID, ok = positiveID(v)
		case "user_email":
			q.ActorEmail = v
		case "entity_type":
			q.EntityType = v
		case "entity_id":
			q.EntityID, ok = positiveID(v)
		case "organization_id":
			q.OrganizationID, ok = positiveID(v)
		case "from":
			var t time.Time
			if t, _, ok = parseDate(v); ok {
				q.From = &t
			}
		case "to":
			t, day, valid := parseDate(v)
			if ok = valid; ok {
				// Igual que en los tickets: el final del rango es inclusivo.
				if day {
					t = t.AddDate(0, 0, 1)
				} else {
					t = t.Add(time.Millisecond)
				}
				q.Before = &t
			}
		case "page":
			ok = positiveInt(v, &q.Page)
		case "per_page":
			ok = positiveInt(v, &q.PerPage)
		}
		return ok
	})
	return q, err
}

func (h *Handler) apiAudit(w http.ResponseWriter, r *http.Request) {
	values, ok := h.queryValues(w, r)
	if !ok {
		return
	}
	q, err := parseAuditQuery(values)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	actor, _ := UserFromContext(r.Context())
	page, err := h.audit.List(r.Context(), actor, q)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, page)
}

func (h *Handler) apiNotifications(w http.ResponseWriter, r *http.Request) {
	values, ok := h.queryValues(w, r)
	if !ok {
		return
	}
	var page, perPage int
	err := parseParams(values, pagingParams, func(name, v string) bool {
		if name == "page" {
			return positiveInt(v, &page)
		}
		return positiveInt(v, &perPage)
	})
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	actor, _ := UserFromContext(r.Context())
	result, err := h.notifications.List(r.Context(), actor, page, perPage)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, result)
}
