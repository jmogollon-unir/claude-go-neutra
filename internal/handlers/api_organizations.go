package handlers

import (
	"net/http"
	"strconv"

	"ticketflow/internal/models"
)

type organizationRequest struct {
	Name string `json:"name"`
}

type organizationList struct {
	Organizations []models.Organization `json:"organizations"`
}

// pathID lee un identificador de la ruta. Si no es válido responde 404.
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		h.writeError(w, http.StatusNotFound, "not_found", "Recurso no encontrado.")
		return 0, false
	}
	return id, true
}

func (h *Handler) apiListOrganizations(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	orgs, err := h.orgs.List(r.Context(), actor)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, organizationList{orgs})
}

func (h *Handler) apiCreateOrganization(w http.ResponseWriter, r *http.Request) {
	var req organizationRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	actor, _ := UserFromContext(r.Context())
	org, err := h.orgs.Create(r.Context(), actor, req.Name)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, org)
}

func (h *Handler) apiGetOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "orgID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	org, err := h.orgs.Get(r.Context(), actor, id)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, org)
}

func (h *Handler) apiDeactivateOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "orgID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	org, err := h.orgs.Deactivate(r.Context(), actor, id)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, org)
}
