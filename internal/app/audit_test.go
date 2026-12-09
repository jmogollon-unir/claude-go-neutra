package app

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"ticketflow/internal/config"
	"ticketflow/internal/logging"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type auditBody struct {
	Entries []struct {
		Action    string         `json:"action"`
		UserEmail string         `json:"user_email"`
		Data      map[string]any `json:"data"`
		RequestID string         `json:"request_id"`
	} `json:"entries"`
	Total int `json:"total"`
}

func TestAPIAuditAndNotifications(t *testing.T) {
	_, srv := newServer(t)
	admin := login(t, srv, "admin@acme.example", "Demo-OrgAdmin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	client := login(t, srv, "cliente@acme.example", "Demo-Cliente-2026")

	r := call(t, srv, "PUT", "/api/v1/tickets/1/assignee", admin, `{"assignee_id":3}`)
	expect(t, r, http.StatusOK, "Carlos Medina")
	requestID := r.header.Get("X-Request-ID")
	expect(t, call(t, srv, "GET", "/api/v1/notifications", agent, ""), http.StatusOK, "Ticket #1 asignado")
	expect(t, call(t, srv, "GET", "/api/v1/notifications", client, ""), http.StatusOK, `"total":0`)
	expect(t, call(t, srv, "GET", "/api/v1/notifications?per_page=500", agent, ""), http.StatusUnprocessableEntity, "per_page")
	expect(t, call(t, srv, "GET", "/api/v1/notifications?user_id=2", agent, ""), http.StatusUnprocessableEntity, "user_id")
	expect(t, call(t, srv, "GET", "/api/v1/notifications", "", ""), http.StatusUnauthorized, "unauthenticated")

	expect(t, call(t, srv, "GET", "/api/v1/audit", agent, ""), http.StatusForbidden, "forbidden")
	expect(t, call(t, srv, "GET", "/api/v1/audit", client, ""), http.StatusForbidden, "forbidden")

	body := decode[auditBody](t, call(t, srv, "GET", "/api/v1/audit?action=ticket.assign&entity_id=1", admin, ""))
	if body.Total != 1 || body.Entries[0].UserEmail != "admin@acme.example" || requestID == "" ||
		body.Entries[0].RequestID != requestID {
		t.Fatalf("asignación auditada: %+v (petición %s)", body, requestID)
	}

	call(t, srv, "GET", "/api/v1/tickets/export?format=csv&status=open&filename=abiertos", agent, "")
	call(t, srv, "GET", "/api/v1/reports/monthly/export?format=pdf&month=2026-11", admin, "")
	// Consultar el informe en JSON o pedir un formato inválido no es exportar.
	call(t, srv, "GET", "/api/v1/reports/monthly", admin, "")
	call(t, srv, "GET", "/api/v1/tickets/export?format=doc", admin, "")
	body = decode[auditBody](t, call(t, srv, "GET", "/api/v1/audit?action=export.tickets", admin, ""))
	data := body.Entries[0].Data
	if body.Total != 1 || data["format"] != "csv" || data["filename"] != "abiertos.csv" ||
		data["filters"].(map[string]any)["status"] != "open" || data["rows"] != 3.0 {
		t.Fatalf("exportación auditada: %+v", body)
	}
	body = decode[auditBody](t, call(t, srv, "GET", "/api/v1/audit?action=export.monthly_report", admin, ""))
	if body.Total != 1 || body.Entries[0].Data["filters"].(map[string]any)["month"] != "2026-11" {
		t.Fatalf("informe auditado: %+v", body)
	}

	expect(t, call(t, srv, "GET", "/api/v1/audit?user_email=agente@globex.example", admin, ""), http.StatusOK, `"total":0`)
	expect(t, call(t, srv, "GET", "/api/v1/audit?from=2000-01-01&to=2000-12-31", admin, ""), http.StatusOK, `"total":0`)
	for _, query := range []string{"action=x", "from=ayer", "user_id=0", "foo=1", "page=1&page=2"} {
		expect(t, call(t, srv, "GET", "/api/v1/audit?"+query, admin, ""), http.StatusUnprocessableEntity, "validation_error")
	}
}

func TestStructuredLogs(t *testing.T) {
	var out syncBuffer
	a, err := New(t.Context(), Options{
		Config: config.Config{FixturesDir: "../../fixtures", TokenTTL: time.Hour, InviteTTL: time.Hour},
		Logger: logging.New(&out, logging.FormatJSON, slog.LevelInfo), HashIterations: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(func() { srv.Close(); a.Close() })

	tok := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	r := call(t, srv, "GET", "/api/v1/tickets?q=consulta-privada", tok, "")
	srv.Close() // Espera a que terminen las peticiones y sus registros.

	logs := out.String()
	found := false
	for line := range strings.Lines(logs) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("línea no estructurada: %q", line)
		}
		if entry["request_id"] == r.header.Get("X-Request-ID") && entry["msg"] == "petición" {
			found = entry["user_id"] == 3.0 && entry["path"] == "/api/v1/tickets" && entry["status"] == 200.0
		}
	}
	if !found {
		t.Fatalf("falta el registro de la petición: %s", logs)
	}
	for _, secret := range []string{"Demo-Agente-2026", tok, "consulta-privada"} {
		if strings.Contains(logs, secret) {
			t.Errorf("el log contiene %q", secret)
		}
	}
}

func TestWebAudit(t *testing.T) {
	_, srv := newServer(t)
	c := browser(t, srv)
	get := func(path string) response {
		t.Helper()
		res, err := c.Get(srv.URL + path)
		return read(t, res, err)
	}
	post := func(path string, values url.Values) response {
		t.Helper()
		res, err := c.PostForm(srv.URL+path, values)
		return read(t, res, err)
	}
	signIn := func(email, password string) {
		t.Helper()
		post("/app/logout", nil)
		expect(t, post("/app/login", url.Values{"email": {email}, "password": {password}}), http.StatusOK, "Tu cuenta")
	}

	expect(t, get("/app/audit"), http.StatusOK, "Iniciar sesión")
	signIn("agente@acme.example", "Demo-Agente-2026")
	expect(t, get("/app/audit"), http.StatusForbidden, "No tienes permiso")
	if strings.Contains(get("/app/").body, `href="/app/audit"`) {
		t.Fatal("un agente no debe ver el enlace")
	}

	// Un título con HTML aparece escapado en los datos del cambio.
	post("/app/tickets", url.Values{"title": {"<script>x</script>"}, "description": {"d"},
		"category": {"c"}, "priority": {"low"}})
	signIn("admin@acme.example", "Demo-OrgAdmin-2026")
	r := get("/app/audit")
	for _, want := range []string{"Inicio de sesión", "Cierre de sesión", "Ticket creado", "agente@acme.example"} {
		expect(t, r, http.StatusOK, want)
	}
	if strings.Contains(r.body, "<script>x") {
		t.Fatal("los datos no se escaparon")
	}
	r = get("/app/audit?action=ticket.create&user_email=agente%40acme.example&entity_type=ticket&entity_id=&from=&to=")
	expect(t, r, http.StatusOK, "1 entrada")
	expect(t, r, http.StatusOK, `<option value="ticket.create" selected>`)
	expect(t, get("/app/audit?per_page=1&page=2"), http.StatusOK, "page=3&amp;per_page=1")
	expect(t, get("/app/audit?action=nada"), http.StatusUnprocessableEntity, "Revisa los criterios")

	signIn("admin@ticketflow.example", "Demo-Admin-2026")
	expect(t, get("/app/audit"), http.StatusOK, `name="organization_id"`)
	expect(t, get("/app/audit?organization_id=2"), http.StatusOK, "0 entradas")
}
