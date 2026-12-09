// Package logging construye el log estructurado de la aplicación.
package logging

import (
	"context"
	"io"
	"log/slog"

	"ticketflow/internal/models"
)

// Formatos de salida.
const (
	FormatJSON = "json"
	FormatText = "text"
)

// New crea un logger que añade el identificador de petición a los registros
// emitidos con un contexto que lo contenga.
func New(w io.Writer, format string, level slog.Level) *slog.Logger {
	options := &slog.HandlerOptions{Level: level}
	var handler slog.Handler = slog.NewJSONHandler(w, options)
	if format == FormatText {
		handler = slog.NewTextHandler(w, options)
	}
	return slog.New(contextHandler{handler})
}

type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := models.RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
