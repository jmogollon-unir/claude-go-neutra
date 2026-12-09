package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"ticketflow/internal/config"
)

func newServer(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	a, err := New(t.Context(), Options{
		Config: config.Config{FixturesDir: "../../fixtures", TokenTTL: time.Hour, ResetCodeTTL: time.Minute,
			InviteTTL: time.Hour, BaseURL: "http://tickets.example"},
		Logger: slog.New(slog.DiscardHandler), HashIterations: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(func() { srv.Close(); a.Close() })
	return a, srv
}

type response struct {
	status int
	header http.Header
	body   string
}

func read(t *testing.T, res *http.Response, err error) response {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{res.StatusCode, res.Header, string(b)}
}

func call(t *testing.T, srv *httptest.Server, method, path, token, body string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := srv.Client().Do(req)
	return read(t, res, err)
}

func expect(t *testing.T, r response, status int, contains string) {
	t.Helper()
	if r.status != status || !strings.Contains(r.body, contains) {
		t.Fatalf("got %d %s; want %d con %q", r.status, r.body, status, contains)
	}
}

func token(t *testing.T, r response) string {
	t.Helper()
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(r.body), &body); err != nil || body.AccessToken == "" {
		t.Fatalf("sin token: %s", r.body)
	}
	return body.AccessToken
}

var codePattern = regexp.MustCompile(`es: ([A-Z2-9]{8})`)

func lastCode(t *testing.T, a *App) string {
	t.Helper()
	msgs := a.Mail.Messages()
	if len(msgs) == 0 {
		t.Fatal("no se envió correo")
	}
	return codePattern.FindStringSubmatch(msgs[len(msgs)-1].Body)[1]
}

func TestAPIAuthFlow(t *testing.T) {
	a, srv := newServer(t)
	const register = `{"email":"nueva@x.example","name":"Nueva","password":"clave-segura-1"}`
	const login = `{"email":"nueva@x.example","password":"clave-segura-1"}`

	r := call(t, srv, "POST", "/api/v1/auth/register", "", register)
	expect(t, r, http.StatusCreated, `"role":"client"`)
	if strings.Contains(r.body, "password") || strings.Contains(r.body, "pbkdf2") {
		t.Fatalf("la respuesta expone la contraseña: %s", r.body)
	}
	expect(t, call(t, srv, "POST", "/api/v1/auth/register", "", register), http.StatusConflict, "email_taken")

	tok := token(t, call(t, srv, "POST", "/api/v1/auth/login", "", login))
	expect(t, call(t, srv, "GET", "/api/v1/auth/me", tok, ""), http.StatusOK, "nueva@x.example")
	expect(t, call(t, srv, "POST", "/api/v1/auth/logout", tok, ""), http.StatusNoContent, "")
	r = call(t, srv, "GET", "/api/v1/auth/me", tok, "")
	expect(t, r, http.StatusUnauthorized, "unauthenticated")
	if r.header.Get("WWW-Authenticate") == "" {
		t.Fatal("falta WWW-Authenticate")
	}

	expect(t, call(t, srv, "POST", "/api/v1/auth/password/forgot", "", `{"email":"nueva@x.example"}`), http.StatusAccepted, "Si el correo")
	reset := `{"email":"nueva@x.example","code":"` + lastCode(t, a) + `","password":"clave-nueva-22"}`
	expect(t, call(t, srv, "POST", "/api/v1/auth/password/reset", "", reset), http.StatusNoContent, "")
	expect(t, call(t, srv, "POST", "/api/v1/auth/password/reset", "", reset), http.StatusBadRequest, "invalid_code")
	expect(t, call(t, srv, "POST", "/api/v1/auth/login", "", login), http.StatusUnauthorized, "invalid_credentials")
	token(t, call(t, srv, "POST", "/api/v1/auth/login", "", `{"email":"nueva@x.example","password":"clave-nueva-22"}`))
}

func TestAPIForgotDoesNotRevealAccounts(t *testing.T) {
	_, srv := newServer(t)
	known := call(t, srv, "POST", "/api/v1/auth/password/forgot", "", `{"email":"cliente@acme.example"}`)
	unknown := call(t, srv, "POST", "/api/v1/auth/password/forgot", "", `{"email":"nadie@acme.example"}`)
	if known.status != unknown.status || known.body != unknown.body {
		t.Fatalf("respuestas distintas: %+v / %+v", known, unknown)
	}
}

func TestAPIRejectsBadRequests(t *testing.T) {
	_, srv := newServer(t)
	const path = "/api/v1/auth/register"
	cases := []struct {
		body   string
		status int
		code   string
	}{
		{`{`, http.StatusBadRequest, "invalid_json"},
		{`{"role":"global_admin","email":"a@x.example","name":"A","password":"clave-segura-1"}`, http.StatusBadRequest, "invalid_json"},
		{`{} {}`, http.StatusBadRequest, "invalid_json"},
		{`{"name":"` + strings.Repeat("a", 70<<10) + `"}`, http.StatusRequestEntityTooLarge, "body_too_large"},
		{`{}`, http.StatusUnprocessableEntity, "validation_error"},
	}
	for _, c := range cases {
		expect(t, call(t, srv, "POST", path, "", c.body), c.status, c.code)
	}
	res, err := srv.Client().Post(srv.URL+path, "text/plain", strings.NewReader(`{}`))
	expect(t, read(t, res, err), http.StatusUnsupportedMediaType, "unsupported_media_type")
	expect(t, call(t, srv, "GET", path, "", ""), http.StatusMethodNotAllowed, "")
	expect(t, call(t, srv, "POST", "/api/v1/auth/logout", "", ""), http.StatusUnauthorized, "unauthenticated")
}

func TestFixtureUsersCanLogIn(t *testing.T) {
	_, srv := newServer(t)
	data, err := os.ReadFile("../../fixtures/users.json")
	if err != nil {
		t.Fatal(err)
	}
	var users []struct{ Email, Password, Role string }
	if err := json.Unmarshal(data, &users); err != nil {
		t.Fatal(err)
	}
	roles := map[string]bool{}
	for _, u := range users {
		body, _ := json.Marshal(map[string]string{"email": u.Email, "password": u.Password})
		expect(t, call(t, srv, "POST", "/api/v1/auth/login", "", string(body)), http.StatusOK, `"role":"`+u.Role+`"`)
		roles[u.Role] = true
	}
	if len(roles) != 4 {
		t.Fatalf("las fixtures deben cubrir los cuatro roles: %v", roles)
	}
}

func browser(t *testing.T, srv *httptest.Server) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := srv.Client()
	return &http.Client{Transport: c.Transport, Jar: jar}
}

func TestWebAuthFlow(t *testing.T) {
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

	expect(t, get("/"), http.StatusOK, "Iniciar sesión")
	expect(t, get("/app/register"), http.StatusOK, "Crear cuenta")
	expect(t, get("/app/static/style.css"), http.StatusOK, "font-family")

	form := url.Values{"email": {"web@x.example"}, "name": {"<script>x</script>"}, "password": {"corta"}}
	r := post("/app/register", form)
	expect(t, r, http.StatusUnprocessableEntity, "La contraseña debe tener")
	if strings.Contains(r.body, "<script>x") {
		t.Fatal("la entrada no se escapó")
	}
	form.Set("password", "clave-segura-1")
	expect(t, post("/app/register", form), http.StatusOK, "Cuenta creada")
	expect(t, post("/app/register", form), http.StatusConflict, "Ya existe una cuenta")

	creds := url.Values{"email": {"web@x.example"}, "password": {"incorrecta-1"}}
	expect(t, post("/app/login", creds), http.StatusUnauthorized, "incorrectos")
	creds.Set("password", "clave-segura-1")
	expect(t, post("/app/login", creds), http.StatusOK, "web@x.example")
	expect(t, get("/app/login"), http.StatusOK, "Tu cuenta")

	appURL, _ := url.Parse(srv.URL + "/app/")
	stolen := c.Jar.Cookies(appURL)
	expect(t, post("/app/logout", nil), http.StatusOK, "Iniciar sesión")
	// La cookie antigua deja de valer en el servidor, no solo en el navegador.
	c.Jar.SetCookies(appURL, stolen)
	expect(t, get("/app/"), http.StatusOK, "Iniciar sesión")

	expect(t, get("/app/forgot"), http.StatusOK, "Enviar código")
	expect(t, post("/app/forgot", url.Values{"email": {"web@x.example"}}), http.StatusOK, "Si el correo")
	reset := url.Values{"email": {"web@x.example"}, "code": {"XXXXXXXX"}, "password": {"clave-nueva-22"}}
	expect(t, post("/app/reset", reset), http.StatusBadRequest, "Código no válido")
	reset.Set("code", lastCode(t, a))
	expect(t, post("/app/reset", reset), http.StatusOK, "Contraseña actualizada")
	creds.Set("password", "clave-nueva-22")
	expect(t, post("/app/login", creds), http.StatusOK, "Tu cuenta")
}

func TestWebSessionCookieAndCSRF(t *testing.T) {
	_, srv := newServer(t)
	c := browser(t, srv)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	form := url.Values{"email": {"cliente@acme.example"}, "password": {"Demo-Cliente-2026"}}.Encode()

	send := func(origin string) response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/app/login", strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		res, err := c.Do(req)
		return read(t, res, err)
	}

	r := send("https://atacante.example")
	if r.status != http.StatusForbidden || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("petición entre orígenes: %d %q", r.status, r.header.Get("Set-Cookie"))
	}
	r = send(srv.URL)
	cookie := r.header.Get("Set-Cookie")
	if r.status != http.StatusSeeOther {
		t.Fatalf("status = %d", r.status)
	}
	for _, attr := range []string{"HttpOnly", "SameSite=Lax", "Path=/app"} {
		if !strings.Contains(cookie, attr) {
			t.Errorf("la cookie %q no tiene %s", cookie, attr)
		}
	}
}

func TestMissingFixturesFail(t *testing.T) {
	_, err := New(t.Context(), Options{
		Config: config.Config{FixturesDir: t.TempDir()},
		Logger: slog.New(slog.DiscardHandler), HashIterations: 10,
	})
	if err == nil {
		t.Fatal("debería fallar sin fixtures")
	}
}
