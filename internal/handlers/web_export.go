package handlers

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/templates"
)

// exportPage prepara los dos formularios, rellenos con values.
func (h *Handler) exportPage(ctx context.Context, actor models.User, values url.Values) (templates.Page, error) {
	page, err := h.ticketControls(ctx, actor, values)
	if err != nil {
		return page, err
	}
	page.Title = "Exportar"
	page.Export = &templates.ExportForm{Month: time.Now().UTC().Format("2006-01")}
	return page, nil
}

func (h *Handler) webExport(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	page, err := h.exportPage(r.Context(), actor, r.URL.Query())
	if err != nil {
		h.webError(w, r, actor, err)
		return
	}
	h.render(w, http.StatusOK, "export.html", page)
}

// webDownload entrega el archivo o, si hay datos no válidos, vuelve a mostrar
// el formulario con los errores. restore repone lo que escribió el usuario.
func (h *Handler) webDownload(build func(context.Context, models.User, url.Values) (download, error),
	restore func(*templates.Page, url.Values)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := h.webUser(w, r)
		if !ok {
			return
		}
		values, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			http.Error(w, "Formulario no válido.", http.StatusBadRequest)
			return
		}
		d, err := build(r.Context(), actor, values)
		if err == nil {
			h.sendDownload(w, d)
			return
		}
		fields, ok := isValidation(err)
		if !ok {
			h.webError(w, r, actor, err)
			return
		}
		page, pageErr := h.exportPage(r.Context(), actor, values)
		if pageErr != nil {
			h.webError(w, r, actor, pageErr)
			return
		}
		page.Error, page.Fields = "Revisa los datos de la exportación.", fields
		restore(&page, values)
		h.render(w, http.StatusUnprocessableEntity, "export.html", page)
	}
}

func restoreTicketExport(page *templates.Page, v url.Values) {
	page.Export.Format, page.Export.Filename = v.Get("format"), v.Get("filename")
}

func restoreMonthlyExport(page *templates.Page, v url.Values) {
	page.Export.MonthlyFormat, page.Export.MonthlyFilename = v.Get("format"), v.Get("filename")
	page.Export.Month = v.Get("month")
}
