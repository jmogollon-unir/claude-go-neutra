package handlers

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"ticketflow/internal/models"
)

type contextKey int

const (
	userKey contextKey = iota
	infoKey
)

// requestInfo recoge datos que se conocen mientras se atiende la petición y que
// el log de acceso escribe al terminar.
type requestInfo struct{ userID int64 }

// authenticate valida el token y anota quién hace la petición.
func (h *Handler) authenticate(r *http.Request, token string) (models.User, error) {
	u, err := h.auth.Authenticate(r.Context(), token)
	if info, ok := r.Context().Value(infoKey).(*requestInfo); ok && err == nil {
		info.userID = u.ID
	}
	return u, err
}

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
		u, err := h.authenticate(r, bearerToken(r))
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

// observe aplica cabeceras de seguridad, identifica y registra cada petición
// (sin cuerpos ni cadenas de consulta) y convierte los pánicos en errores 500.
func (h *Handler) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		header := rec.Header()
		// El identificador es propio: no se acepta el que envíe el cliente.
		requestID := rand.Text()
		info := &requestInfo{}
		r = r.WithContext(context.WithValue(models.WithRequestID(r.Context(), requestID), infoKey, info))
		header.Set("X-Request-ID", requestID)
		header.Set("Cache-Control", "no-store")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")

		defer func() {
			if p := recover(); p != nil {
				h.logger.ErrorContext(r.Context(), "pánico", "value", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					h.writeError(rec, http.StatusInternalServerError, "internal_error", "Se ha producido un error interno.")
				}
			}
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			attrs := []any{"method", r.Method, "path", r.URL.Path, "status", status,
				"duration_ms", time.Since(start).Milliseconds()}
			if info.userID != 0 {
				attrs = append(attrs, "user_id", info.userID)
			}
			level := slog.LevelInfo
			if status >= http.StatusInternalServerError {
				level = slog.LevelError
			}
			h.logger.Log(r.Context(), level, "petición", attrs...)
		}()
		next.ServeHTTP(rec, r)
	})
}
