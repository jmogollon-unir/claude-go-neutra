package handlers

import (
	"context"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"ticketflow/internal/models"
)

type contextKey int

const userKey contextKey = iota

// UserFromContext devuelve el usuario autenticado por requireToken.
func UserFromContext(ctx context.Context) (models.User, bool) {
	u, ok := ctx.Value(userKey).(models.User)
	return u, ok
}

func bearerToken(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// requireToken protege rutas de la API con un token de acceso vigente.
func (h *Handler) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := h.auth.Authenticate(r.Context(), bearerToken(r))
		if err != nil {
			h.serviceError(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// observe aplica cabeceras de seguridad, registra cada petición (sin cuerpos ni
// cadenas de consulta) y convierte los pánicos en errores 500.
func (h *Handler) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		header := rec.Header()
		header.Set("Cache-Control", "no-store")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")

		defer func() {
			if p := recover(); p != nil {
				h.logger.Error("pánico", "value", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					h.writeError(rec, http.StatusInternalServerError, "internal_error", "Se ha producido un error interno.")
				}
			}
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			h.logger.Info("petición", "method", r.Method, "path", r.URL.Path,
				"status", status, "duration", time.Since(start))
		}()
		next.ServeHTTP(rec, r)
	})
}
