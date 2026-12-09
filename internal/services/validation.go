package services

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Límites de los datos de entrada.
const (
	MinPasswordLen = 8
	MaxPasswordLen = 128
	MaxNameLen     = 100
	maxEmailLen    = 254
)

// ValidationError agrupa los errores de entrada por campo.
type ValidationError struct{ Fields map[string]string }

func (e *ValidationError) Error() string { return "datos de entrada no válidos" }

// NormalizeEmail elimina espacios y pasa el correo a minúsculas.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validateEmail(email string, fields map[string]string) {
	addr, err := mail.ParseAddress(email)
	_, domain, _ := strings.Cut(email, "@")
	if err != nil || addr.Address != email || len(email) > maxEmailLen || !strings.Contains(domain, ".") {
		fields["email"] = "Introduce una dirección de correo válida."
	}
}

func validateName(name string, fields map[string]string) {
	n := utf8.RuneCountInString(name)
	if n == 0 || n > MaxNameLen || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		fields["name"] = fmt.Sprintf("El nombre debe tener entre 1 y %d caracteres.", MaxNameLen)
	}
}

func validatePassword(password string, fields map[string]string) {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLen || n > MaxPasswordLen {
		fields["password"] = fmt.Sprintf("La contraseña debe tener entre %d y %d caracteres.", MinPasswordLen, MaxPasswordLen)
	}
}

func asError(fields map[string]string) error {
	if len(fields) == 0 {
		return nil
	}
	return &ValidationError{Fields: fields}
}
