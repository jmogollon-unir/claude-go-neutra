package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Identificadores de fixtures/users.json, asignados en orden de carga.
const (
	acmeAdminID  = 2
	acmeAgentID  = 3
	acmeClientID = 4
)

func login(t *testing.T, srv *httptest.Server, email, password string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	return token(t, call(t, srv, "POST", "/api/v1/auth/login", "", string(body)))
}

var invitationPattern = regexp.MustCompile(`accept\?token=([A-Za-z0-9_-]+)`)

func lastInvitation(t *testing.T, a *App) string {
	t.Helper()
	msgs := a.Mail.Messages()
	if len(msgs) == 0 {
		t.Fatal("no se envió correo")
	}
	m := invitationPattern.FindStringSubmatch(msgs[len(msgs)-1].Body)
	if m == nil {
		t.Fatalf("sin enlace: %s", msgs[len(msgs)-1].Body)
	}
	return m[1]
}

func TestAPIOrganizations(t *testing.T) {
	_, srv := newServer(t)
	root := login(t, srv, "admin@ticketflow.example", "Demo-Admin-2026")
	admin := login(t, srv, "admin@acme.example", "Demo-OrgAdmin-2026")
	const path = "/api/v1/organizations"

	expect(t, call(t, srv, "GET", path, "", ""), http.StatusUnauthorized, "unauthenticated")
	for _, r := range []response{
		call(t, srv, "GET", path, admin, ""),
		call(t, srv, "GET", path+"/1", admin, ""),
		call(t, srv, "POST", path, admin, `{"name":"Initech"}`),
		call(t, srv, "POST", path+"/2/deactivate", admin, ""),
	} {
		expect(t, r, http.StatusForbidden, "forbidden")
	}

	expect(t, call(t, srv, "POST", path, root, `{"name":"Initech"}`), http.StatusCreated, `"id":3`)
	expect(t, call(t, srv, "POST", path, root, `{"name":"initech"}`), http.StatusConflict, "organization_exists")
	expect(t, call(t, srv, "GET", path, root, ""), http.StatusOK, "Initech")
	expect(t, call(t, srv, "GET", path+"/3", root, ""), http.StatusOK, `"active":true`)
	expect(t, call(t, srv, "GET", path+"/99", root, ""), http.StatusNotFound, "not_found")
	expect(t, call(t, srv, "GET", path+"/abc", root, ""), http.StatusNotFound, "not_found")

	expect(t, call(t, srv, "POST", path+"/1/deactivate", root, ""), http.StatusOK, `"active":false`)
	expect(t, call(t, srv, "GET", "/api/v1/auth/me", admin, ""), http.StatusUnauthorized, "unauthenticated")
	expect(t, call(t, srv, "POST", "/api/v1/auth/login", "",
		`{"email":"admin@acme.example","password":"Demo-OrgAdmin-2026"}`), http.StatusUnauthorized, "invalid_credentials")
}

func TestAPIMembers(t *testing.T) {
	a, srv := newServer(t)
	admin := login(t, srv, "admin@acme.example", "Demo-OrgAdmin-2026")
	agent := login(t, srv, "agente@acme.example", "Demo-Agente-2026")
	const org = "/api/v1/organizations/1"
	user := func(id int, action string) string { return org + "/users/" + strconv.Itoa(id) + "/" + action }

	r := call(t, srv, "GET", org+"/users", admin, "")
	expect(t, r, http.StatusOK, "cliente@acme.example")
	if strings.Contains(r.body, "globex") || strings.Contains(r.body, "pbkdf2") {
		t.Fatalf("la lista filtra datos: %s", r.body)
	}
	expect(t, call(t, srv, "GET", org+"/users", agent, ""), http.StatusForbidden, "forbidden")
	expect(t, call(t, srv, "GET", "/api/v1/organizations/2/users", admin, ""), http.StatusForbidden, "forbidden")

	expect(t, call(t, srv, "PUT", user(acmeClientID, "role"), admin, `{"role":"agent"}`), http.StatusOK, `"role":"agent"`)
	expect(t, call(t, srv, "PUT", user(acmeClientID, "role"), admin, `{"role":"global_admin"}`), http.StatusUnprocessableEntity, "validation_error")
	expect(t, call(t, srv, "PUT", user(acmeAdminID, "role"), admin, `{"role":"client"}`), http.StatusConflict, "self_modification")
	expect(t, call(t, srv, "PUT", user(7, "role"), admin, `{"role":"agent"}`), http.StatusNotFound, "not_found")

	expect(t, call(t, srv, "POST", user(acmeAgentID, "deactivate"), admin, ""), http.StatusOK, `"active":false`)
	expect(t, call(t, srv, "GET", "/api/v1/auth/me", agent, ""), http.StatusUnauthorized, "unauthenticated")
	expect(t, call(t, srv, "POST", "/api/v1/auth/login", "",
		`{"email":"agente@acme.example","password":"Demo-Agente-2026"}`), http.StatusUnauthorized, "invalid_credentials")
	expect(t, call(t, srv, "POST", user(acmeAgentID, "reactivate"), admin, ""), http.StatusOK, `"active":true`)
	login(t, srv, "agente@acme.example", "Demo-Agente-2026")

	const invite = org + "/invitations"
	expect(t, call(t, srv, "POST", invite, admin, `{"email":"agente@globex.example","role":"agent"}`), http.StatusConflict, "account_exists")
	r = call(t, srv, "POST", invite, admin, `{"email":"nueva@x.example","role":"agent"}`)
	expect(t, r, http.StatusCreated, `"email":"nueva@x.example"`)
	tok := lastInvitation(t, a)
	if strings.Contains(r.body, tok) {
		t.Fatal("la respuesta no debe incluir el token")
	}
	accept := `{"token":"` + tok + `","name":"Nueva","password":"clave-segura-1"}`
	expect(t, call(t, srv, "POST", "/api/v1/invitations/accept", "", accept), http.StatusCreated, `"organization_id":1`)
	expect(t, call(t, srv, "POST", "/api/v1/invitations/accept", "", accept), http.StatusBadRequest, "invalid_invitation")
	login(t, srv, "nueva@x.example", "clave-segura-1")
}

func TestWebUsersAndInvitation(t *testing.T) {
	a, srv := newServer(t)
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
		expect(t, post("/app/login", url.Values{"email": {email}, "password": {password}}), http.StatusOK, "Tu cuenta")
	}

	expect(t, get("/app/users"), http.StatusOK, "Iniciar sesión")

	signIn("cliente@acme.example", "Demo-Cliente-2026")
	expect(t, get("/app/users"), http.StatusForbidden, "No tienes permiso")
	if strings.Contains(get("/app/").body, `href="/app/users"`) {
		t.Fatal("un cliente no debe ver el enlace de usuarios")
	}
	post("/app/logout", nil)

	signIn("admin@acme.example", "Demo-OrgAdmin-2026")
	r := get("/app/users")
	expect(t, r, http.StatusOK, "agente@acme.example")
	if strings.Contains(r.body, "globex") {
		t.Fatal("se muestran usuarios de otra organización")
	}
	expect(t, get("/app/users?organization_id=2"), http.StatusForbidden, "No tienes permiso")
	invite := url.Values{"organization_id": {"1"}, "email": {"agente@globex.example"}, "role": {"agent"}}
	expect(t, post("/app/users/invite", invite), http.StatusConflict, "ya pertenece a una cuenta")
	invite.Set("email", "web@x.example")
	invite.Set("role", "global_admin")
	expect(t, post("/app/users/invite", invite), http.StatusUnprocessableEntity, "El rol debe ser")
	invite.Set("role", "agent")
	expect(t, post("/app/users/invite", invite), http.StatusOK, "Invitación enviada")
	tok := lastInvitation(t, a)

	// Abrir el enlace no lo consume; los datos no válidos tampoco.
	path := "/app/invitations/accept?token=" + tok
	expect(t, get(path), http.StatusOK, "Acme Logística")
	expect(t, get(path), http.StatusOK, "web@x.example")
	form := url.Values{"token": {tok}, "name": {"Web"}, "password": {"corta"}}
	expect(t, post("/app/invitations/accept", form), http.StatusUnprocessableEntity, "La contraseña debe tener")
	form.Set("password", "clave-segura-1")
	expect(t, post("/app/invitations/accept", form), http.StatusOK, "Invitación aceptada")
	expect(t, post("/app/invitations/accept", form), http.StatusBadRequest, "no válida o caducada")
	expect(t, get(path), http.StatusBadRequest, "no válida o caducada")
	// Aceptar cerró la sesión del administrador en este navegador.
	expect(t, get("/app/users"), http.StatusOK, "Iniciar sesión")

	signIn("admin@ticketflow.example", "Demo-Admin-2026")
	expect(t, get("/app/users"), http.StatusOK, "Globex Salud")
	expect(t, get("/app/users?organization_id=2"), http.StatusOK, "agente@globex.example")
	expect(t, get("/app/users?organization_id=99"), http.StatusNotFound, "no encontrado")
}
