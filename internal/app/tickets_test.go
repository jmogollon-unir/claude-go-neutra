package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const tickets = "/api/v1/tickets"

type listBody struct {
	Tickets []struct {
		ID int `json:"id"`
	} `json:"tickets"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

func decode[T any](t *testing.T, r response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(r.body), &v); err != nil {
		t.Fatalf("%d %s: %v", r.status, r.body, err)
	}
	return v
}

func TestAPITicketListAndCounts(t *testing.T) {
	_, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	client := login(t, srv, "cliente@acme.example", "Demo-Cliente-2026")

	list := func(token, query string, want ...int) listBody {
		t.Helper()
		r := call(t, srv, "GET", tickets+"?"+query, token, "")
		expect(t, r, http.StatusOK, "tickets")
		body := decode[listBody](t, r)
		got := []int{}
		for _, item := range body.Tickets {
			got = append(got, item.ID)
		}
		if !slices.Equal(got, append([]int{}, want...)) {
			t.Fatalf("?%s: got %v, want %v", query, got, want)
		}
		return body
	}

	if n := list(root, "per_page=1&sort=id&dir=asc", 1).Total; n != 12 {
		t.Fatalf("global: %d", n)
	}
	list(agent, "sort=id&dir=asc", 1, 2, 3, 4, 5, 6, 7, 8)
	list(client, "sort=id&dir=asc", 1, 2, 3, 4, 6, 7, 8)
	list(agent, "q=impresora", 1)
	list(root, "tag=impresora&sort=id&dir=asc", 1, 9)
	list(agent, "category=hardware&status=open", 1)
	list(agent, "assignee=3&priority=high", 5)
	list(agent, "assignee=none&sort=id&dir=asc", 1, 7, 8)
	list(agent, "created_from=2026-12-01&created_to=2026-12-01", 7)
	list(agent, "created_from=2026-12-01T06:55:00Z&created_to=2026-12-01T06:55:00Z", 7)
	list(agent, "sort=priority&dir=desc&per_page=2", 7, 2)
	list(agent, "organization_id=2")
	list(agent, "q=&status=&assignee=&sort=&page=", 8, 7, 6, 5, 4, 3, 2, 1)
	if body := list(agent, "sort=id&dir=asc&per_page=3&page=3", 7, 8); body.TotalPages != 3 {
		t.Fatalf("páginas: %+v", body)
	}

	for _, query := range []string{"sort=password_hash", "dir=up", "per_page=101", "page=0", "stauts=open",
		"status=open&status=closed", "assignee=-1", "created_from=ayer", "organization_id=x"} {
		expect(t, call(t, srv, "GET", tickets+"?"+query, agent, ""), http.StatusUnprocessableEntity, "validation_error")
	}
	expect(t, call(t, srv, "GET", tickets+"?q=%zz", agent, ""), http.StatusBadRequest, "invalid_query")
	expect(t, call(t, srv, "GET", tickets, "", ""), http.StatusUnauthorized, "unauthenticated")

	expect(t, call(t, srv, "GET", tickets+"/counts", agent, ""), http.StatusOK,
		`{"counts":{"closed":1,"in_progress":2,"on_hold":1,"open":3,"resolved":1},"total":8}`)
	expect(t, call(t, srv, "GET", tickets+"/counts?category=hardware", client, ""), http.StatusOK, `"total":3`)
	expect(t, call(t, srv, "GET", tickets+"/counts?sort=id", agent, ""), http.StatusUnprocessableEntity, "sort")
}

func TestAPITicketCRUD(t *testing.T) {
	_, srv := newServer(t)
	admin := login(t, srv, "admin@acme.example", "Demo-OrgAdmin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	client := login(t, srv, "cliente@acme.example", "Demo-Cliente-2026")
	foreign := login(t, srv, "agente@globex.example", "Demo-Agente-2026")

	const create = `{"title":"Nuevo","description":"Detalle","category":"Red","tags":["Wifi"],"priority":"high"}`
	r := call(t, srv, "POST", tickets, client, create)
	expect(t, r, http.StatusCreated, `"status":"open"`)
	path := tickets + "/13"
	expect(t, call(t, srv, "GET", path, client, ""), http.StatusOK, `"tags":["wifi"]`)
	expect(t, call(t, srv, "GET", path, foreign, ""), http.StatusNotFound, "not_found")
	expect(t, call(t, srv, "GET", tickets+"/999", agent, ""), http.StatusNotFound, "not_found")
	expect(t, call(t, srv, "POST", tickets, client, `{"title":"x","status":"closed"}`), http.StatusBadRequest, "invalid_json")
	expect(t, call(t, srv, "POST", tickets, client, `{}`), http.StatusUnprocessableEntity, "description")

	expect(t, call(t, srv, "PATCH", path, client, `{"title":"Editado","tags":[]}`), http.StatusOK, `"tags":[]`)
	expect(t, call(t, srv, "PATCH", path, client, `{}`), http.StatusUnprocessableEntity, "validation_error")
	expect(t, call(t, srv, "PATCH", path, client, `{"status":"closed"}`), http.StatusBadRequest, "invalid_json")

	expect(t, call(t, srv, "PUT", path+"/status", client, `{"status":"resolved"}`), http.StatusForbidden, "forbidden")
	expect(t, call(t, srv, "PUT", path+"/assignee", agent, `{"assignee_id":3}`), http.StatusOK, `"assignee_name":"Carlos Medina"`)
	expect(t, call(t, srv, "PUT", path+"/assignee", agent, `{"assignee_id":6}`), http.StatusUnprocessableEntity, "assignee_id")
	expect(t, call(t, srv, "PUT", path+"/assignee", agent, `{}`), http.StatusUnprocessableEntity, "assignee_id")
	expect(t, call(t, srv, "PUT", path+"/assignee", agent, `{"assignee_id":null}`), http.StatusOK, `"assignee_id":null`)
	expect(t, call(t, srv, "PUT", path+"/status", agent, `{"status":"closed"}`), http.StatusOK, `"status":"closed"`)
	expect(t, call(t, srv, "PATCH", path, client, `{"title":"Tarde"}`), http.StatusConflict, "ticket_closed")

	expect(t, call(t, srv, "DELETE", path, agent, ""), http.StatusForbidden, "forbidden")
	expect(t, call(t, srv, "DELETE", path, foreign, ""), http.StatusNotFound, "not_found")
	expect(t, call(t, srv, "DELETE", path, admin, ""), http.StatusNoContent, "")
	expect(t, call(t, srv, "GET", path, admin, ""), http.StatusNotFound, "not_found")
}

var versionPattern = regexp.MustCompile(`name="version" value="(\d+)"`)

func TestWebTickets(t *testing.T) {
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
	version := func(r response) string {
		t.Helper()
		m := versionPattern.FindStringSubmatch(r.body)
		if m == nil {
			t.Fatalf("sin versión: %s", r.body)
		}
		return m[1]
	}

	expect(t, get("/app/tickets"), http.StatusOK, "Iniciar sesión")

	signIn("cliente@acme.example", "Demo-Cliente-2026")
	r := get("/app/tickets")
	expect(t, r, http.StatusOK, "7 tickets")
	for _, hidden := range []string{"El ERP va muy lento", "recetas", `name="assignee"`, `name="organization_id"`} {
		if strings.Contains(r.body, hidden) {
			t.Fatalf("el cliente no debe ver %q", hidden)
		}
	}
	expect(t, get("/app/tickets/5"), http.StatusNotFound, "no encontrado")
	expect(t, get("/app/tickets/9"), http.StatusNotFound, "no encontrado")
	expect(t, get("/app/tickets/abc"), http.StatusNotFound, "no encontrado")
	expect(t, get("/app/tickets/6"), http.StatusOK, "<fieldset disabled>")

	r = get("/app/tickets/new")
	expect(t, r, http.StatusOK, "Crear ticket")
	if strings.Contains(r.body, `name="status"`) {
		t.Fatal("el alta no permite elegir estado")
	}
	form := url.Values{"title": {`"><script>x</script>`}, "description": {""}, "category": {"red"},
		"priority": {"low"}, "tags": {"uno, dos"}}
	r = post("/app/tickets", form)
	expect(t, r, http.StatusUnprocessableEntity, "La descripción debe tener")
	if strings.Contains(r.body, "<script>x") {
		t.Fatal("la entrada no se escapó")
	}
	form.Set("title", "Desde el panel")
	form.Set("description", "línea 1\r\nlínea 2")
	r = post("/app/tickets", form)
	expect(t, r, http.StatusOK, "Ticket creado")
	expect(t, r, http.StatusOK, "uno") // Etiquetas separadas.
	edit := url.Values{"version": {version(r)}, "title": {"Editado por cliente"}, "description": {"d"},
		"category": {"red"}, "priority": {"low"}, "tags": {""}, "status": {"closed"}}
	// El estado enviado por un cliente se ignora.
	r = post("/app/tickets/13", edit)
	expect(t, r, http.StatusOK, "Cambios guardados")
	expect(t, r, http.StatusOK, "<dd>Abierto</dd>")

	signIn("agente@acme.example", "Demo-Agente-2026")
	r = get("/app/tickets?q=editado&status=open&priority=low&category=red&assignee=none&sort=title&dir=asc")
	expect(t, r, http.StatusOK, "Editado por cliente")
	expect(t, r, http.StatusOK, `value="editado"`)
	expect(t, r, http.StatusOK, `<option value="title" selected>`)
	r = get("/app/tickets?per_page=3&page=2&sort=id&dir=asc")
	expect(t, r, http.StatusOK, "Página 2 de 3")
	expect(t, r, http.StatusOK, `page=3&amp;per_page=3`)
	expect(t, get("/app/tickets?sort=nada&status=x"), http.StatusUnprocessableEntity, "Revisa los criterios")

	r = get("/app/tickets/13")
	expect(t, r, http.StatusOK, "Carlos Medina")
	staff := url.Values{"version": {version(r)}, "title": {"Atendido"}, "description": {"d"}, "category": {"red"},
		"priority": {"high"}, "tags": {"x"}, "status": {"in_progress"}, "assignee_id": {"3"}}
	r = post("/app/tickets/13", staff)
	expect(t, r, http.StatusOK, "Cambios guardados")
	expect(t, r, http.StatusOK, "<dd>En progreso</dd>")
	// Reenviar con la versión antigua no pisa los cambios.
	expect(t, post("/app/tickets/13", staff), http.StatusConflict, "Otra persona ha modificado")
	staff.Set("version", version(r))
	staff.Set("assignee_id", "6")
	expect(t, post("/app/tickets/13", staff), http.StatusUnprocessableEntity, "agente activo")

	signIn("admin@ticketflow.example", "Demo-Admin-2026")
	expect(t, get("/app/tickets?organization_id=2"), http.StatusOK, "4 tickets")
	expect(t, get("/app/tickets/9"), http.StatusOK, "Fermín Ruiz")
	expect(t, get("/app/tickets/new"), http.StatusOK, `name="organization_id"`)
	r = post("/app/tickets", url.Values{"organization_id": {"2"}, "title": {"Global"}, "description": {"d"},
		"category": {"c"}, "priority": {"medium"}})
	expect(t, r, http.StatusOK, "Ticket creado")

	// Un cliente registrado sin organización no puede abrir tickets.
	post("/app/logout", nil)
	post("/app/register", url.Values{"email": {"suelto@x.example"}, "name": {"Suelto"}, "password": {"clave-segura-1"}})
	signIn("suelto@x.example", "clave-segura-1")
	expect(t, get("/app/tickets"), http.StatusOK, "0 tickets")
	expect(t, get("/app/tickets/new"), http.StatusOK, "No perteneces a ninguna organización")
}

func TestWebTicketOfInactiveOrganization(t *testing.T) {
	_, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")
	expect(t, call(t, srv, "POST", "/api/v1/organizations/1/deactivate", root, ""), http.StatusOK, "false")
	c := browser(t, srv)
	res, err := c.PostForm(srv.URL+"/app/login",
		url.Values{"email": {"admin@ticketflow.example"}, "password": {"Demo-Admin-2026"}})
	read(t, res, err)
	res, err = c.Get(srv.URL + "/app/tickets/" + strconv.Itoa(1))
	expect(t, read(t, res, err), http.StatusOK, "<fieldset disabled>")
}
