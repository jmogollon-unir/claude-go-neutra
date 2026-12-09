package handlers

import (
	"errors"
	"net/http"
	"time"

	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

const sessionCookie = "ticketflow_session"

func (h *Handler) render(w http.ResponseWriter, status int, name string, page templates.Page) {
	if err := templates.Render(w, status, name, page); err != nil {
		h.logger.Error("no se pudo mostrar la plantilla", "template", name, "error", err)
		http.Error(w, "Error interno", http.StatusInternalServerError)
	}
}

func (h *Handler) webInternalError(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.ErrorContext(r.Context(), "error interno", "method", r.Method, "path", r.URL.Path, "error", err)
	http.Error(w, "Se ha producido un error interno.", http.StatusInternalServerError)
}

func (h *Handler) parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario no válido.", http.StatusBadRequest)
		return false
	}
	return true
}

func cookieToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	c := &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/app",
		Expires:  expires,
		HttpOnly: true,
		Secure:   h.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// redirectIfLoggedIn evita mostrar los formularios de acceso a quien ya entró.
func (h *Handler) redirectIfLoggedIn(w http.ResponseWriter, r *http.Request) bool {
	if _, err := h.auth.Authenticate(r.Context(), cookieToken(r)); err != nil {
		return false
	}
	http.Redirect(w, r, "/app/", http.StatusSeeOther)
	return true
}

func (h *Handler) webHome(w http.ResponseWriter, r *http.Request) {
	u, err := h.auth.Authenticate(r.Context(), cookieToken(r))
	if errors.Is(err, services.ErrUnauthenticated) {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		h.webInternalError(w, r, err)
		return
	}
	h.render(w, http.StatusOK, "home.html", templates.Page{Title: "Tu cuenta", User: &u})
}

func (h *Handler) webRegisterForm(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfLoggedIn(w, r) {
		return
	}
	h.render(w, http.StatusOK, "register.html", templates.Page{Title: "Crear cuenta"})
}

func (h *Handler) webRegister(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	email, name := r.PostForm.Get("email"), r.PostForm.Get("name")
	_, err := h.auth.Register(r.Context(), email, name, r.PostForm.Get("password"))
	if err == nil {
		http.Redirect(w, r, "/app/login?registered=1", http.StatusSeeOther)
		return
	}
	page := templates.Page{Title: "Crear cuenta", Email: email, Name: name}
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Fields = ve.Fields
		h.render(w, http.StatusUnprocessableEntity, "register.html", page)
	case errors.Is(err, services.ErrEmailTaken):
		page.Error = "Ya existe una cuenta con ese correo."
		h.render(w, http.StatusConflict, "register.html", page)
	default:
		h.webInternalError(w, r, err)
	}
}

func (h *Handler) webLoginForm(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfLoggedIn(w, r) {
		return
	}
	page := templates.Page{Title: "Iniciar sesión"}
	// Los avisos son textos fijos: nunca se refleja el contenido de la URL.
	switch {
	case r.URL.Query().Has("registered"):
		page.Notice = "Cuenta creada. Ya puedes iniciar sesión."
	case r.URL.Query().Has("invited"):
		page.Notice = "Invitación aceptada. Ya puedes iniciar sesión."
	case r.URL.Query().Has("reset"):
		page.Notice = "Contraseña actualizada. Inicia sesión con la nueva."
	}
	h.render(w, http.StatusOK, "login.html", page)
}

func (h *Handler) webLogin(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	email := r.PostForm.Get("email")
	res, err := h.auth.Login(r.Context(), email, r.PostForm.Get("password"))
	if errors.Is(err, services.ErrInvalidCredentials) {
		h.render(w, http.StatusUnauthorized, "login.html", templates.Page{
			Title: "Iniciar sesión", Email: email, Error: "Correo o contraseña incorrectos."})
		return
	}
	if err != nil {
		h.webInternalError(w, r, err)
		return
	}
	h.setSessionCookie(w, res.Token, res.ExpiresAt)
	http.Redirect(w, r, "/app/", http.StatusSeeOther)
}

func (h *Handler) webLogout(w http.ResponseWriter, r *http.Request) {
	if token := cookieToken(r); token != "" {
		if err := h.auth.Logout(r.Context(), token); err != nil {
			h.webInternalError(w, r, err)
			return
		}
	}
	h.setSessionCookie(w, "", time.Time{})
	http.Redirect(w, r, "/app/login", http.StatusSeeOther)
}

func (h *Handler) webForgotForm(w http.ResponseWriter, _ *http.Request) {
	h.render(w, http.StatusOK, "forgot.html", templates.Page{Title: "Recuperar contraseña"})
}

func (h *Handler) webForgot(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	email := r.PostForm.Get("email")
	err := h.auth.RequestPasswordReset(r.Context(), email)
	var ve *services.ValidationError
	if errors.As(err, &ve) {
		h.render(w, http.StatusUnprocessableEntity, "forgot.html", templates.Page{
			Title: "Recuperar contraseña", Email: email, Fields: ve.Fields})
		return
	}
	if err != nil {
		h.webInternalError(w, r, err)
		return
	}
	// Se muestra el formulario siguiente sin pasar el correo por la URL.
	h.render(w, http.StatusOK, "reset.html", templates.Page{
		Title: "Nueva contraseña", Email: email, Notice: resetRequestedMessage})
}

func (h *Handler) webResetForm(w http.ResponseWriter, _ *http.Request) {
	h.render(w, http.StatusOK, "reset.html", templates.Page{Title: "Nueva contraseña"})
}

func (h *Handler) webReset(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	email := r.PostForm.Get("email")
	err := h.auth.ResetPassword(r.Context(), email, r.PostForm.Get("code"), r.PostForm.Get("password"))
	if err == nil {
		h.setSessionCookie(w, "", time.Time{})
		http.Redirect(w, r, "/app/login?reset=1", http.StatusSeeOther)
		return
	}
	page := templates.Page{Title: "Nueva contraseña", Email: email}
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		page.Fields = ve.Fields
		h.render(w, http.StatusUnprocessableEntity, "reset.html", page)
	case errors.Is(err, services.ErrInvalidResetCode):
		page.Error = "Código no válido o caducado."
		h.render(w, http.StatusBadRequest, "reset.html", page)
	default:
		h.webInternalError(w, r, err)
	}
}
