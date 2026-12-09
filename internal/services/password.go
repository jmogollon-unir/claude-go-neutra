package services

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// DefaultIterations sigue la recomendación de OWASP para PBKDF2-HMAC-SHA256.
const DefaultIterations = 600_000

const (
	saltLen = 16
	keyLen  = 32
	scheme  = "pbkdf2-sha256"
)

// PasswordHasher deriva y verifica resúmenes de contraseñas con PBKDF2.
type PasswordHasher struct{ Iterations int }

// Hash devuelve el resumen en formato "pbkdf2-sha256$iteraciones$sal$clave".
func (h PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	rand.Read(salt) // Desde Go 1.24 no devuelve errores.
	key, err := pbkdf2.Key(sha256.New, password, salt, h.Iterations, keyLen)
	if err != nil {
		return "", fmt.Errorf("derivar contraseña: %w", err)
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", scheme, h.Iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// Verify comprueba la contraseña contra un resumen en tiempo constante.
func (h PasswordHasher) Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != scheme {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) != keyLen {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLen)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}
