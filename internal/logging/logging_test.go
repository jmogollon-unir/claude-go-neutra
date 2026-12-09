package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"ticketflow/internal/models"
)

func TestJSONWithRequestID(t *testing.T) {
	var buf bytes.Buffer
	logger := New(&buf, FormatJSON, slog.LevelInfo).With("app", "ticketflow")
	logger.Debug("oculto")
	logger.InfoContext(models.WithRequestID(context.Background(), "abc"), "hola\nfalso=1", "n", 3)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("se esperaba una sola línea JSON: %v: %s", err, buf.String())
	}
	if entry["request_id"] != "abc" || entry["app"] != "ticketflow" || entry["level"] != "INFO" || entry["n"] != 3.0 {
		t.Fatalf("campos: %v", entry)
	}
}

func TestTextFormat(t *testing.T) {
	var buf bytes.Buffer
	New(&buf, FormatText, slog.LevelDebug).Debug("hola")
	if !strings.Contains(buf.String(), "msg=hola") || strings.Contains(buf.String(), "request_id") {
		t.Fatalf("salida: %s", buf.String())
	}
}
