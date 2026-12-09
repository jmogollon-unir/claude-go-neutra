package handlers

import (
	"net/http"
	"time"

	"ticketflow/internal/models"
)

type registerRequest struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string      `json:"access_token"`
	TokenType   string      `json:"token_type"`
	ExpiresAt   time.Time   `json:"expires_at"`
	User        models.User `json:"user"`
}

type forgotRequest struct {
	Email string `json:"email"`
}

type resetRequest struct {
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

type messageResponse struct {
	Message string `json:"message"`
}

const resetRequestedMessage = "Si el correo está registrado, recibirás un código de recuperación."

func (h *Handler) apiRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	u, err := h.auth.Register(r.Context(), req.Email, req.Name, req.Password)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, u)
}

func (h *Handler) apiLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	res, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, loginResponse{
		AccessToken: res.Token, TokenType: "Bearer", ExpiresAt: res.ExpiresAt, User: res.User})
}

func (h *Handler) apiLogout(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.Logout(r.Context(), bearerToken(r)); err != nil {
		h.serviceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) apiMe(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	h.writeJSON(w, http.StatusOK, u)
}

func (h *Handler) apiForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	if err := h.auth.RequestPasswordReset(r.Context(), req.Email); err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusAccepted, messageResponse{resetRequestedMessage})
}

func (h *Handler) apiResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetRequest
	if !h.decodeJSON(w, r, &req) {
		return
	}
	if err := h.auth.ResetPassword(r.Context(), req.Email, req.Code, req.Password); err != nil {
		h.serviceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
