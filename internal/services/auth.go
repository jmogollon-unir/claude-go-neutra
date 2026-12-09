// Package services implementa las reglas de negocio.
package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Errores de autenticación.
var (
	ErrEmailTaken         = errors.New("ya existe una cuenta con ese correo")
	ErrInvalidCredentials = errors.New("correo o contraseña incorrectos")
	ErrUnauthenticated    = errors.New("sesión no válida o caducada")
	ErrInvalidResetCode   = errors.New("código no válido o caducado")
)

const (
	tokenBytes = 32
	codeLen    = 8
	// codeAlphabet tiene 32 símbolos (reparto uniforme de bytes) y omite I, O, 0 y 1.
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	// MaxResetAttempts es el número de fallos tras el que se anula un código.
	MaxResetAttempts = 5
)

// AuthConfig reúne las dependencias del servicio de autenticación.
type AuthConfig struct {
	Users        *repositories.Users
	Sessions     *repositories.Sessions
	ResetCodes   *repositories.ResetCodes
	Audit        *repositories.Audit
	Mailer       mail.Sender
	Hasher       PasswordHasher
	TokenTTL     time.Duration
	ResetCodeTTL time.Duration
	Now          func() time.Time
	Logger       *slog.Logger
}

// Auth gestiona registro, sesiones y recuperación de contraseña.
type Auth struct {
	cfg AuthConfig
	// dummyHash iguala el coste de iniciar sesión con un correo inexistente.
	dummyHash string
}

// NewAuth crea el servicio.
func NewAuth(cfg AuthConfig) (*Auth, error) {
	dummy, err := cfg.Hasher.Hash(rand.Text())
	if err != nil {
		return nil, err
	}
	return &Auth{cfg: cfg, dummyHash: dummy}, nil
}

// Register crea una cuenta con rol cliente y sin organización asignada.
func (a *Auth) Register(ctx context.Context, email, name, password string) (models.User, error) {
	email = NormalizeEmail(email)
	name = strings.TrimSpace(name)
	fields := map[string]string{}
	validateEmail(email, fields)
	validateName(name, fields)
	validatePassword(password, fields)
	if err := asError(fields); err != nil {
		return models.User{}, err
	}

	hash, err := a.cfg.Hasher.Hash(password)
	if err != nil {
		return models.User{}, err
	}
	u := models.User{
		Email:        email,
		Name:         name,
		PasswordHash: hash,
		Role:         models.RoleClient,
		CreatedAt:    a.cfg.Now().UTC().Truncate(time.Millisecond),
	}
	if err := a.cfg.Users.Register(ctx, &u); err != nil {
		if errors.Is(err, repositories.ErrDuplicate) {
			return models.User{}, ErrEmailTaken
		}
		return models.User{}, err
	}
	return u, nil
}

// LoginResult es el resultado de un inicio de sesión correcto.
type LoginResult struct {
	Token     string
	ExpiresAt time.Time
	User      models.User
}

// Login verifica las credenciales y emite un token de acceso.
func (a *Auth) Login(ctx context.Context, email, password string) (LoginResult, error) {
	u, err := a.cfg.Users.ByEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, repositories.ErrNotFound) {
		a.cfg.Hasher.Verify(a.dummyHash, password)
		return LoginResult{}, a.loginFailed(ctx, nil, email)
	}
	if err != nil {
		return LoginResult{}, err
	}
	if !a.cfg.Hasher.Verify(u.PasswordHash, password) {
		return LoginResult{}, a.loginFailed(ctx, &u, email)
	}

	now := a.cfg.Now().UTC().Truncate(time.Millisecond)
	if err := a.cfg.Sessions.DeleteExpired(ctx, now); err != nil {
		return LoginResult{}, err
	}
	raw := make([]byte, tokenBytes)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	session := models.Session{
		TokenHash: digest(token),
		UserID:    u.ID,
		CreatedAt: now,
		ExpiresAt: now.Add(a.cfg.TokenTTL),
	}
	if err := a.cfg.Sessions.Create(ctx, session, u.PasswordHash); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return LoginResult{}, a.loginFailed(ctx, &u, email)
		}
		return LoginResult{}, err
	}
	return LoginResult{Token: token, ExpiresAt: session.ExpiresAt, User: u}, nil
}

// loginFailed audita un intento fallido y devuelve el error para el cliente. u
// es la cuenta atacada, si existe.
func (a *Auth) loginFailed(ctx context.Context, u *models.User, email string) error {
	record := models.AuditRecord{At: a.cfg.Now(), Action: models.ActionLoginFailed,
		EntityType: models.EntityUser, Data: map[string]any{}}
	if u != nil {
		record.EntityID, record.OrganizationID = u.ID, u.OrganizationID
	}
	// Solo se anota lo que parece un correo: en ese campo puede acabar una contraseña.
	fields := map[string]string{}
	email = NormalizeEmail(email)
	if validateEmail(email, fields); len(fields) == 0 {
		record.Data["email"] = email
	}
	if err := a.cfg.Audit.Record(ctx, record); err != nil {
		return err
	}
	return ErrInvalidCredentials
}

// Authenticate devuelve el usuario propietario de un token vigente.
func (a *Auth) Authenticate(ctx context.Context, token string) (models.User, error) {
	if token == "" {
		return models.User{}, ErrUnauthenticated
	}
	u, err := a.cfg.Sessions.UserByToken(ctx, digest(token), a.cfg.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return models.User{}, ErrUnauthenticated
	}
	return u, err
}

// Logout revoca el token.
func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.cfg.Sessions.Delete(ctx, digest(token), a.cfg.Now())
}

// RequestPasswordReset envía un código si el correo pertenece a una cuenta. El
// resultado es el mismo si no existe, para no revelar qué correos están registrados.
func (a *Auth) RequestPasswordReset(ctx context.Context, email string) error {
	email = NormalizeEmail(email)
	fields := map[string]string{}
	validateEmail(email, fields)
	if err := asError(fields); err != nil {
		return err
	}
	u, err := a.cfg.Users.ActiveByEmail(ctx, email)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	code := newResetCode()
	now := a.cfg.Now()
	err = a.cfg.ResetCodes.Replace(ctx, u.ID, digest(code), now.Add(a.cfg.ResetCodeTTL), now)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil // Desactivado entre la consulta y la escritura.
	}
	if err != nil {
		return err
	}
	err = a.cfg.Mailer.Send(ctx, mail.Message{
		To:      u.Email,
		Subject: "Recuperación de contraseña de TicketFlow",
		Body: fmt.Sprintf("Tu código de recuperación es: %s\nCaduca en %d minutos y solo puede usarse una vez.",
			code, int(a.cfg.ResetCodeTTL.Round(time.Minute).Minutes())),
	})
	if err != nil {
		// Propagarlo permitiría distinguir las cuentas existentes.
		a.cfg.Logger.ErrorContext(ctx, "no se pudo enviar el código de recuperación", "user_id", u.ID, "error", err)
	}
	return nil
}

// ResetPassword consume el código, fija la nueva contraseña y cierra las sesiones.
func (a *Auth) ResetPassword(ctx context.Context, email, code, newPassword string) error {
	fields := map[string]string{}
	// Se valida antes de tocar el código para no gastar intentos ni consumirlo.
	validatePassword(newPassword, fields)
	if err := asError(fields); err != nil {
		return err
	}
	// El resumen se calcula siempre y fuera de la transacción: iguala tiempos y
	// no retiene la única conexión durante la derivación.
	hash, err := a.cfg.Hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	u, err := a.cfg.Users.ByEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrInvalidResetCode
	}
	if err != nil {
		return err
	}
	ok, err := a.cfg.ResetCodes.Consume(ctx, u.ID, digest(normalizeCode(code)), hash, a.cfg.Now(), MaxResetAttempts)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidResetCode
	}
	return nil
}

// digest resume tokens y códigos aleatorios para no guardarlos en claro.
func digest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func newResetCode() string {
	b := make([]byte, codeLen)
	rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b)
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}
