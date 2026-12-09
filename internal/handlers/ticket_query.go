package handlers

import (
	"net/url"
	"strconv"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

// Parámetros admitidos al consultar tickets.
var (
	filterParams = []string{"q", "status", "priority", "category", "tag", "assignee",
		"organization_id", "created_from", "created_to"}
	listParams = append([]string{"sort", "dir", "page", "per_page"}, filterParams...)
)

// unassigned es el valor de assignee que selecciona los tickets sin agente.
const unassigned = "none"

func positiveID(s string) (*int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return nil, false
	}
	return &n, true
}

// parseDate admite AAAA-MM-DD (en UTC) o RFC 3339. day indica el primer formato.
func parseDate(s string) (t time.Time, day, ok bool) {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t, true, true
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, false, err == nil
}

// parseTicketQuery convierte la cadena de consulta en criterios. Los parámetros
// vacíos se ignoran; los desconocidos o repetidos son un error, para que una
// errata no devuelva en silencio resultados sin filtrar.
func parseTicketQuery(values url.Values, allowed []string) (services.TicketQuery, error) {
	var q services.TicketQuery
	fields := map[string]string{}
	known := map[string]bool{}
	for _, name := range allowed {
		known[name] = true
	}
	for name, all := range values {
		if !known[name] {
			fields[name] = "Parámetro desconocido."
			continue
		}
		if len(all) > 1 {
			fields[name] = "Indica el parámetro una sola vez."
			continue
		}
		v := all[0]
		if v == "" {
			continue
		}
		ok := true
		switch name {
		case "q":
			q.Text = v
		case "status":
			q.Status = models.Status(v)
		case "priority":
			q.Priority = models.Priority(v)
		case "category":
			q.Category = v
		case "tag":
			q.Tag = v
		case "assignee":
			if v == unassigned {
				q.Unassigned = true
			} else {
				q.AssigneeID, ok = positiveID(v)
			}
		case "organization_id":
			q.OrganizationID, ok = positiveID(v)
		case "created_from":
			var t time.Time
			if t, _, ok = parseDate(v); ok {
				q.CreatedFrom = &t
			}
		case "created_to":
			t, day, valid := parseDate(v)
			if ok = valid; ok {
				// El final del rango es inclusivo: todo el día o ese milisegundo.
				if day {
					t = t.AddDate(0, 0, 1)
				} else {
					t = t.Add(time.Millisecond)
				}
				q.CreatedBefore = &t
			}
		case "sort":
			q.Sort = v
		case "dir":
			q.Dir = v
		case "page", "per_page":
			n, err := strconv.Atoi(v)
			ok = err == nil && n > 0
			if name == "page" {
				q.Page = n
			} else {
				q.PerPage = n
			}
		}
		if !ok {
			fields[name] = "Valor no válido."
		}
	}
	if len(fields) > 0 {
		return services.TicketQuery{}, &services.ValidationError{Fields: fields}
	}
	return q, nil
}
