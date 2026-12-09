package app

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const (
	ticketExport  = "/api/v1/tickets/export"
	monthlyReport = "/api/v1/reports/monthly"
)

func attachment(t *testing.T, r response) string {
	t.Helper()
	kind, params, err := mime.ParseMediaType(r.header.Get("Content-Disposition"))
	if err != nil || kind != "attachment" {
		t.Fatalf("Content-Disposition %q: %v (%d %s)", r.header.Get("Content-Disposition"), err, r.status, r.body)
	}
	return params["filename"]
}

func records(t *testing.T, body string) [][]string {
	t.Helper()
	out, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out
}

func zipNames(t *testing.T, body string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return strings.Join(names, ",")
}

func TestAPITicketExport(t *testing.T) {
	_, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	client := login(t, srv, "cliente@acme.example", "Demo-Cliente-2026")
	export := func(token, query string) response {
		t.Helper()
		r := call(t, srv, "GET", ticketExport+"?"+query, token, "")
		if r.status != http.StatusOK {
			t.Fatalf("?%s: %d %s", query, r.status, r.body)
		}
		return r
	}

	for token, want := range map[string]int{root: 12, agent: 8, client: 7} {
		r := export(token, "format=csv")
		if got := len(records(t, r.body)) - 1; got != want {
			t.Errorf("filas = %d, want %d", got, want)
		}
		if r.header.Get("Content-Type") != "text/csv; charset=utf-8" ||
			!strings.HasPrefix(attachment(t, r), "tickets-") {
			t.Errorf("cabeceras: %v", r.header)
		}
	}
	if strings.Contains(export(agent, "format=csv").body, "recetas") {
		t.Fatal("se exportan tickets de otra organización")
	}
	// Mismos filtros y orden que el listado.
	rows := records(t, export(agent, "format=csv&category=hardware&sort=id&dir=asc&q=").body)
	if len(rows) != 4 || rows[1][0] != "1" || rows[2][0] != "4" || rows[3][0] != "6" {
		t.Fatalf("filtrado: %q", rows)
	}

	r := export(agent, "format=pdf&status=open&filename=Informe+a%C3%B1o")
	if !strings.HasPrefix(r.body, "%PDF-") || r.header.Get("Content-Type") != "application/pdf" ||
		attachment(t, r) != "Informe año.pdf" {
		t.Fatalf("PDF: %v", r.header)
	}
	r = export(agent, "format=zip&filename=cierre.zip")
	if attachment(t, r) != "cierre.zip" || zipNames(t, r.body) != "tickets.csv,tickets.pdf" ||
		r.header.Get("Content-Type") != "application/zip" {
		t.Fatalf("ZIP: %v", r.header)
	}

	for query, field := range map[string]string{
		"":                                 "format",
		"format=xlsx":                      "format",
		"format=csv&format=pdf":            "format",
		"format=csv&filename=..%2Fsecreto": "filename",
		"format=csv&filename=a%0D%0AX-Y:1": "filename",
		"format=csv&page=2":                "page",
		"format=csv&status=nada":           "status",
		"format=csv&sort=password_hash":    "sort",
	} {
		expect(t, call(t, srv, "GET", ticketExport+"?"+query, agent, ""), http.StatusUnprocessableEntity, `"`+field+`"`)
	}
	expect(t, call(t, srv, "GET", ticketExport+"?format=csv", "", ""), http.StatusUnauthorized, "unauthenticated")
}

func TestAPIMonthlyReport(t *testing.T) {
	_, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")

	// En noviembre de 2026 las fixtures tienen 3 tickets de Acme y 1 cerrado.
	r := call(t, srv, "GET", monthlyReport+"?month=2026-11", agent, "")
	expect(t, r, http.StatusOK, `"total_opened":3,"total_closed":1`)
	expect(t, r, http.StatusOK, `"agent_name":"Carlos Medina","opened":3,"closed":1`)
	if strings.Contains(r.body, "Globex") {
		t.Fatal("se informa de otra organización")
	}
	expect(t, call(t, srv, "GET", monthlyReport+"?month=2026-11", root, ""), http.StatusOK, "Globex Salud")

	r = call(t, srv, "GET", monthlyReport+"/export?month=2026-11&format=csv", agent, "")
	rows := records(t, r.body)
	if attachment(t, r) != "resumen-2026-11.csv" || len(rows) != 2 || rows[1][2] != "Carlos Medina" {
		t.Fatalf("CSV: %q", rows)
	}
	r = call(t, srv, "GET", monthlyReport+"/export?month=2026-11&format=zip&filename=noviembre", root, "")
	if attachment(t, r) != "noviembre.zip" || zipNames(t, r.body) != "resumen-2026-11.csv,resumen-2026-11.pdf" {
		t.Fatalf("ZIP: %v", r.header)
	}
	expect(t, call(t, srv, "GET", monthlyReport+"?month=11-2026", agent, ""), http.StatusUnprocessableEntity, `"month"`)
	expect(t, call(t, srv, "GET", monthlyReport+"?mes=2026-11", agent, ""), http.StatusUnprocessableEntity, `"mes"`)
	expect(t, call(t, srv, "GET", monthlyReport+"/export?month=2026-11", agent, ""), http.StatusUnprocessableEntity, `"format"`)
	expect(t, call(t, srv, "GET", monthlyReport, "", ""), http.StatusUnauthorized, "unauthenticated")
}

func TestWebExport(t *testing.T) {
	_, srv := newServer(t)
	c := browser(t, srv)
	get := func(path string) response {
		t.Helper()
		res, err := c.Get(srv.URL + path)
		return read(t, res, err)
	}
	signIn := func(email, password string) {
		t.Helper()
		res, err := c.PostForm(srv.URL+"/app/login", url.Values{"email": {email}, "password": {password}})
		expect(t, read(t, res, err), http.StatusOK, "Tu cuenta")
	}

	expect(t, get("/app/export/tickets?format=csv"), http.StatusOK, "Iniciar sesión")
	signIn("cliente@acme.example", "Demo-Cliente-2026")
	r := get("/app/export")
	expect(t, r, http.StatusOK, "Resumen mensual por agente")
	if strings.Contains(r.body, `name="assignee"`) || strings.Contains(r.body, `name="organization_id"`) {
		t.Fatal("el cliente no debe ver esos filtros")
	}

	// La lista enlaza con la exportación conservando los criterios.
	expect(t, get("/app/tickets?category=hardware&page=1"), http.StatusOK, `href="/app/export?category=hardware"`)
	expect(t, get("/app/export?category=hardware"), http.StatusOK, `name="category" value="hardware"`)

	// Lo que envía el formulario, incluidos los campos vacíos.
	r = get("/app/export/tickets?q=&status=&priority=&category=hardware&tag=&created_from=&created_to=" +
		"&sort=created_at&dir=desc&format=csv&filename=mio")
	if attachment(t, r) != "mio.csv" || len(records(t, r.body)) != 4 {
		t.Fatalf("descarga: %s", r.body)
	}
	r = get("/app/export/monthly?month=2026-11&format=pdf&filename=")
	if attachment(t, r) != "resumen-2026-11.pdf" || !strings.HasPrefix(r.body, "%PDF-") {
		t.Fatalf("resumen: %v", r.header)
	}

	r = get("/app/export/tickets?format=zip&filename=%22%3E%3Cscript%3E")
	expect(t, r, http.StatusUnprocessableEntity, "Revisa los datos")
	if strings.Contains(r.body, "<script>") || !strings.Contains(r.body, `<option value="zip" selected>`) {
		t.Fatalf("formulario con error: %s", r.body)
	}
	expect(t, get("/app/export/monthly?month=ayer&format=csv"), http.StatusUnprocessableEntity, "AAAA-MM")

	res, err := c.PostForm(srv.URL+"/app/logout", nil)
	read(t, res, err)
	signIn("admin@ticketflow.example", "Demo-Admin-2026")
	expect(t, get("/app/export"), http.StatusOK, `name="organization_id"`)
	r = get("/app/export/monthly?month=2026-11&organization_id=2&format=csv")
	if rows := records(t, r.body); len(rows) < 2 || rows[1][1] != "Globex Salud" {
		t.Fatalf("filtro de organización: %q", rows)
	}
}
