package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"ticketflow/internal/services"
)

// maxBodyBytes limita el tamaño de cualquier cuerpo de petición.
const maxBodyBytes = 64 << 10

type errorBody struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.logger.Warn("no se pudo escribir la respuesta", "error", err)
	}
}

func (h *Handler) writeError(w http.ResponseWriter, status int, code, message string) {
	h.writeJSON(w, status, errorBody{apiError{Code: code, Message: message}})
}

// serviceError traduce los errores de negocio a respuestas de la API.
func (h *Handler) serviceError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *services.ValidationError
	switch {
	case errors.As(err, &ve):
		h.writeJSON(w, http.StatusUnprocessableEntity, errorBody{apiError{
			Code: "validation_error", Message: "Revisa los campos indicados.", Fields: ve.Fields}})
	case errors.Is(err, services.ErrEmailTaken):
		h.writeError(w, http.StatusConflict, "email_taken", "Ya existe una cuenta con ese correo.")
	case errors.Is(err, services.ErrInvalidCredentials):
		h.writeError(w, http.StatusUnauthorized, "invalid_credentials", "Correo o contraseña incorrectos.")
	case errors.Is(err, services.ErrUnauthenticated):
		w.Header().Set("WWW-Authenticate", `Bearer realm="ticketflow"`)
		h.writeError(w, http.StatusUnauthorized, "unauthenticated", "Sesión no válida o caducada.")
	case errors.Is(err, services.ErrInvalidResetCode):
		h.writeError(w, http.StatusBadRequest, "invalid_code", "Código no válido o caducado.")
	case errors.Is(err, services.ErrForbidden):
		h.writeError(w, http.StatusForbidden, "forbidden", "No tienes permiso para esta operación.")
	case errors.Is(err, services.ErrNotFound):
		h.writeError(w, http.StatusNotFound, "not_found", "Recurso no encontrado.")
	case errors.Is(err, services.ErrOrganizationExists):
		h.writeError(w, http.StatusConflict, "organization_exists", "Ya existe una organización con ese nombre.")
	case errors.Is(err, services.ErrOrganizationInactive):
		h.writeError(w, http.StatusConflict, "organization_inactive", "La organización está desactivada.")
	case errors.Is(err, services.ErrAccountExists):
		h.writeError(w, http.StatusConflict, "account_exists", "Ese correo ya pertenece a una cuenta.")
	case errors.Is(err, services.ErrSelfModification):
		h.writeError(w, http.StatusConflict, "self_modification", "No puedes cambiar tu propio rol ni desactivarte.")
	case errors.Is(err, services.ErrInvalidInvitation):
		h.writeError(w, http.StatusBadRequest, "invalid_invitation", "Invitación no válida o caducada.")
	case errors.Is(err, services.ErrTicketClosed):
		h.writeError(w, http.StatusConflict, "ticket_closed", "El ticket está cerrado y no admite cambios del cliente.")
	case errors.Is(err, services.ErrTicketChanged):
		h.writeError(w, http.StatusConflict, "ticket_changed", "El ticket se ha modificado. Vuelve a cargarlo.")
	default:
		h.logger.ErrorContext(r.Context(), "error interno", "method", r.Method, "path", r.URL.Path, "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal_error", "Se ha producido un error interno.")
	}
}

// decodeJSON lee un único objeto JSON. Si falla, ya ha escrito la respuesta.
func (h *Handler) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		h.writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "El cuerpo debe ser application/json.")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if err == nil {
		// No se admite contenido tras el objeto.
		if _, extra := dec.Token(); extra != io.EOF {
			err = errors.New("contenido adicional")
			if extra != nil {
				err = extra
			}
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			h.writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "El cuerpo de la petición es demasiado grande.")
		} else {
			h.writeError(w, http.StatusBadRequest, "invalid_json", "El cuerpo no es un JSON válido para esta operación.")
		}
		return false
	}
	return true
}
