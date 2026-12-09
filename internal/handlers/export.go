package handlers

import (
	"context"
	"errors"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"ticketflow/internal/export"
	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

var (
	exportTicketParams  = append([]string{"sort", "dir"}, filterParams...)
	monthlyReportParams = []string{"month", "organization_id"}
)

// download es un archivo listo para enviar.
type download struct {
	name    string
	format  export.Format
	content []byte
}

func fieldError(field, message string) error {
	return &services.ValidationError{Fields: map[string]string{field: message}}
}

// outputParams separa format y filename del resto de parámetros.
func outputParams(values url.Values) (format export.Format, filename string, rest url.Values, err error) {
	fields := map[string]string{}
	for _, name := range []string{"format", "filename"} {
		if len(values[name]) > 1 {
			fields[name] = "Indica el parámetro una sola vez."
		}
	}
	format = export.Format(values.Get("format"))
	if !slices.Contains(export.Formats, format) {
		fields["format"] = "Indica csv, pdf o zip."
	}
	if len(fields) > 0 {
		return "", "", nil, &services.ValidationError{Fields: fields}
	}
	rest = maps.Clone(values)
	rest.Del("format")
	rest.Del("filename")
	return format, values.Get("filename"), rest, nil
}

func render(doc export.Document, format export.Format, filename, fallback string) (download, error) {
	name, err := export.Filename(filename, fallback, format)
	if err != nil {
		return download{}, fieldError("filename", "Usa hasta "+strconv.Itoa(export.MaxNameLen)+
			" letras, cifras, espacios, puntos, guiones o guiones bajos, sin empezar por punto.")
	}
	content, err := export.Render(doc, format, time.Now())
	if err != nil {
		return download{}, err
	}
	return download{name: name, format: format, content: content}, nil
}

func (h *Handler) ticketExport(ctx context.Context, actor models.User, values url.Values) (download, error) {
	format, filename, rest, err := outputParams(values)
	if err != nil {
		return download{}, err
	}
	q, err := parseTicketQuery(rest, exportTicketParams)
	if err != nil {
		return download{}, err
	}
	tickets, err := h.tickets.Export(ctx, actor, q)
	if err != nil {
		return download{}, err
	}
	now := time.Now().UTC()
	d, err := render(export.Tickets(tickets, now), format, filename, "tickets-"+now.Format(time.DateOnly))
	if err != nil {
		return download{}, err
	}
	return d, h.recordExport(ctx, actor, models.ActionExportTickets, d, rest, len(tickets))
}

func (h *Handler) monthlyReport(ctx context.Context, actor models.User, values url.Values) (models.MonthlyReport, error) {
	var (
		month time.Time
		orgID *int64
	)
	fields := map[string]string{}
	for name, all := range values {
		switch {
		case !slices.Contains(monthlyReportParams, name):
			fields[name] = "Parámetro desconocido."
		case len(all) > 1:
			fields[name] = "Indica el parámetro una sola vez."
		case all[0] == "":
		case name == "month":
			t, err := time.Parse("2006-01", all[0])
			if err != nil {
				fields[name] = "Usa el formato AAAA-MM."
			}
			month = t
		case name == "organization_id":
			var ok bool
			if orgID, ok = positiveID(all[0]); !ok {
				fields[name] = "Valor no válido."
			}
		}
	}
	if len(fields) > 0 {
		return models.MonthlyReport{}, &services.ValidationError{Fields: fields}
	}
	return h.tickets.Monthly(ctx, actor, month, orgID)
}

func (h *Handler) monthlyExport(ctx context.Context, actor models.User, values url.Values) (download, error) {
	format, filename, rest, err := outputParams(values)
	if err != nil {
		return download{}, err
	}
	report, err := h.monthlyReport(ctx, actor, rest)
	if err != nil {
		return download{}, err
	}
	d, err := render(export.Monthly(report, time.Now()), format, filename, "resumen-"+report.Month)
	if err != nil {
		return download{}, err
	}
	rest.Set("month", report.Month)
	return d, h.recordExport(ctx, actor, models.ActionExportMonthly, d, rest, len(report.Rows))
}

func (h *Handler) recordExport(ctx context.Context, actor models.User, action models.Action,
	d download, criteria url.Values, rows int) error {
	filters := map[string]string{}
	for name := range criteria {
		if v := criteria.Get(name); v != "" {
			filters[name] = v
		}
	}
	return h.audit.RecordExport(ctx, actor, action, map[string]any{
		"format": d.format, "filename": d.name, "filters": filters, "rows": rows})
}

func (h *Handler) sendDownload(w http.ResponseWriter, d download) {
	w.Header().Set("Content-Type", d.format.ContentType())
	// FormatMediaType entrecomilla y codifica el nombre según RFC 2231.
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(d.content)))
	if _, err := w.Write(d.content); err != nil {
		h.logger.Warn("no se pudo enviar el archivo", "error", err)
	}
}

// queryValues lee la cadena de consulta. Si falla, ya ha escrito la respuesta.
func (h *Handler) queryValues(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	// r.URL.Query() descartaría en silencio los pares mal formados.
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid_query", "La cadena de consulta no es válida.")
		return nil, false
	}
	return values, true
}

// apiDownload atiende un endpoint de exportación.
func (h *Handler) apiDownload(build func(context.Context, models.User, url.Values) (download, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		values, ok := h.queryValues(w, r)
		if !ok {
			return
		}
		actor, _ := UserFromContext(r.Context())
		d, err := build(r.Context(), actor, values)
		if err != nil {
			h.serviceError(w, r, err)
			return
		}
		h.sendDownload(w, d)
	}
}

func (h *Handler) apiMonthlyReport(w http.ResponseWriter, r *http.Request) {
	values, ok := h.queryValues(w, r)
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	report, err := h.monthlyReport(r.Context(), actor, values)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, report)
}

// isValidation indica si el error se puede mostrar en el formulario.
func isValidation(err error) (map[string]string, bool) {
	var ve *services.ValidationError
	if errors.As(err, &ve) {
		return ve.Fields, true
	}
	return nil, false
}
