package handlers

import (
	"context"
	"net/http"

	"ticketflow/internal/models"
)

type userList struct {
	Users []models.User `json:"users"`
}

type inviteRequest struct {
	Email string      `json:"email"`
	Role  models.Role `json:"role"`
}

type roleRequest struct {
	Role models.Role `json:"role"`
}

type acceptRequest struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (h *Handler) apiListUsers(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.pathID(w, r, "orgID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	users, err := h.members.List(r.Context(), actor, orgID)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, userList{users})
}

func (h *Handler) apiInvite(w http.ResponseWriter, r *http.Request) {
	orgID, ok := h.pathID(w, r, "orgID")
	if !ok {
		return
	}
	var req inviteRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	actor, _ := UserFromContext(r.Context())
	inv, err := h.members.Invite(r.Context(), actor, orgID, req.Email, req.Role)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, inv)
}

func (h *Handler) apiAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	var req acceptRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	u, err := h.members.Accept(r.Context(), req.Token, req.Name, req.Password)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, u)
}

// userAction atiende las operaciones sobre un usuario de una organización.
func (h *Handler) userAction(w http.ResponseWriter, r *http.Request,
	action func(ctx context.Context, actor models.User, orgID, userID int64) (models.User, error)) {
	orgID, ok := h.pathID(w, r, "orgID")
	if !ok {
		return
	}
	userID, ok := h.pathID(w, r, "userID")
	if !ok {
		return
	}
	actor, _ := UserFromContext(r.Context())
	u, err := action(r.Context(), actor, orgID, userID)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, u)
}

func (h *Handler) apiChangeRole(w http.ResponseWriter, r *http.Request) {
	var req roleRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	h.userAction(w, r, func(ctx context.Context, actor models.User, orgID, userID int64) (models.User, error) {
		return h.members.ChangeRole(ctx, actor, orgID, userID, req.Role)
	})
}

func (h *Handler) apiDeactivateUser(w http.ResponseWriter, r *http.Request) {
	h.userAction(w, r, h.members.Deactivate)
}

func (h *Handler) apiReactivateUser(w http.ResponseWriter, r *http.Request) {
	h.userAction(w, r, h.members.Reactivate)
}
