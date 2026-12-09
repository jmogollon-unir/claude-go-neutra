package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// webUser devuelve el usuario de la cookie o redirige al inicio de sesión.
func (h *Handler) webUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	u, err := h.auth.Authenticate(r.Context(), cookieToken(r))
	if errors.Is(err, services.ErrUnauthenticated) {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return models.User{}, false
	}
	if err != nil {
		h.webInternalError(w, r, err)
		return models.User{}, false
	}
	return u, true
}

// webError muestra los errores de permisos y recursos del panel.
func (h *Handler) webError(w http.ResponseWriter, r *http.Request, actor models.User, err error) {
	page := templates.Page{Title: "No disponible", User: &actor}
	switch {
	case errors.Is(err, services.ErrForbidden):
		page.Error = "No tienes permiso para ver esta página."
		h.render(w, http.StatusForbidden, "error.html", page)
	case errors.Is(err, services.ErrNotFound):
		page.Error = "Recurso no encontrado."
		h.render(w, http.StatusNotFound, "error.html", page)
	default:
		h.webInternalError(w, r, err)
	}
}

// usersPage prepara la lista de usuarios de la organización indicada en raw. Si
// raw está vacío usa la propia o, para el administrador global, la primera.
func (h *Handler) usersPage(r *http.Request, actor models.User, raw string) (templates.Page, error) {
	page := templates.Page{Title: "Usuarios", User: &actor, Wide: true,
		Roles: models.OrganizationRoles, Role: models.RoleClient}
	if !actor.CanManageUsers() {
		return page, services.ErrForbidden
	}

	var orgID int64
	if raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return page, services.ErrNotFound
		}
		orgID = id
	} else if actor.OrganizationID != nil {
		orgID = *actor.OrganizationID
	}

	if actor.CanManageOrganizations() {
		orgs, err := h.orgs.List(r.Context(), actor)
		if err != nil {
			return page, err
		}
		page.Organizations = orgs
		if raw == "" {
			if len(orgs) == 0 {
				return page, nil
			}
			orgID = orgs[0].ID
		}
	}

	users, err := h.members.List(r.Context(), actor, orgID)
	if err != nil {
		return page, err
	}
	page.Users = users
	// Un administrador de organización con sesión tiene su organización activa.
	page.Organization = &models.Organization{ID: orgID, Active: true}
	for _, o := range page.Organizations {
		if o.ID == orgID {
			page.Organization = &o
		}
	}
	return page, nil
}

func (h *Handler) webUsers(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok {
		return
	}
	page, err := h.usersPage(r, actor, r.URL.Query().Get("organization_id"))
	if err != nil {
		h.webError(w, r, actor, err)
		return
	}
	if r.URL.Query().Has("invited") {
		page.Notice = "Invitación enviada."
	}
	h.render(w, http.StatusOK, "users.html", page)
}

func (h *Handler) webInvite(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.webUser(w, r)
	if !ok || !h.parseForm(w, r) {
		return
	}
	rawOrg := r.PostForm.Get("organization_id")
	orgID, err := strconv.ParseInt(rawOrg, 10, 64)
	if err != nil {
		h.webError(w, r, actor, services.ErrNotFound)
		return
	}
	email, role := r.PostForm.Get("email"), models.Role(r.PostForm.Get("role"))
	_, err = h.members.Invite(r.Context(), actor, orgID, email, role)
	if err == nil {
		http.Redirect(w, r, "/app/users?invited=1&organization_id="+strconv.FormatInt(orgID, 10), http.StatusSeeOther)
		return
	}

	var (
		status  int
		message string
		fields  map[string]string
		ve      *services.ValidationError
	)
	switch {
	case errors.As(err, &ve):
		status, fields = http.StatusUnprocessableEntity, ve.Fields
	case errors.Is(err, services.ErrAccountExists):
		status, message = http.StatusConflict, "Ese correo ya pertenece a una cuenta."
	case errors.Is(err, services.ErrOrganizationInactive):
		status, message = http.StatusConflict, "La organización está desactivada."
	default:
		h.webError(w, r, actor, err)
		return
	}
	page, pageErr := h.usersPage(r, actor, rawOrg)
	if pageErr != nil {
		h.webError(w, r, actor, pageErr)
		return
	}
	page.Error, page.Fields, page.Email, page.Role = message, fields, email, role
	h.render(w, status, "users.html", page)
}

// renderAccept muestra el formulario de una invitación vigente.
func (h *Handler) renderAccept(w http.ResponseWriter, r *http.Request, status int, token string, page templates.Page) {
	inv, err := h.members.Invitation(r.Context(), token)
	if errors.Is(err, services.ErrInvalidInvitation) {
		h.render(w, http.StatusBadRequest, "error.html", templates.Page{
			Title: "Invitación", Error: "Invitación no válida o caducada."})
		return
	}
	if err != nil {
		h.webInternalError(w, r, err)
		return
	}
	page.Title, page.Token, page.Invitation = "Aceptar invitación", token, &inv
	h.render(w, status, "accept.html", page)
}

func (h *Handler) webAcceptForm(w http.ResponseWriter, r *http.Request) {
	h.renderAccept(w, r, http.StatusOK, r.URL.Query().Get("token"), templates.Page{})
}

func (h *Handler) webAccept(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	token, name := r.PostForm.Get("token"), r.PostForm.Get("name")
	_, err := h.members.Accept(r.Context(), token, name, r.PostForm.Get("password"))
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		h.renderAccept(w, r, http.StatusUnprocessableEntity, token, templates.Page{Name: name, Fields: ve.Fields})
	case errors.Is(err, services.ErrInvalidInvitation):
		h.render(w, http.StatusBadRequest, "error.html", templates.Page{
			Title: "Invitación", Error: "Invitación no válida o caducada."})
	case err != nil:
		h.webInternalError(w, r, err)
	default:
		// Si el navegador tenía otra sesión abierta, se cierra.
		if previous := cookieToken(r); previous != "" {
			if err := h.auth.Logout(r.Context(), previous); err != nil {
				h.webInternalError(w, r, err)
				return
			}
		}
		h.setSessionCookie(w, "", time.Time{})
		http.Redirect(w, r, "/app/login?invited=1", http.StatusSeeOther)
	}
}
