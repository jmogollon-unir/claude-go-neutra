package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

const (
	testEmail    = "ana@acme.example"
	testPassword = "contraseña-segura"
	newPassword  = "otra-contraseña-segura"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type harness struct {
	db    *sql.DB
	auth  *Auth
	mail  *mail.MemorySender
	clock *clock
}

func newHarness(t *testing.T) harness {
	t.Helper()
	db, err := repositories.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := harness{db: db, mail: &mail.MemorySender{}, clock: &clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}}
	h.auth, err = NewAuth(AuthConfig{
		Users:        repositories.NewUsers(db),
		Sessions:     repositories.NewSessions(db),
		ResetCodes:   repositories.NewResetCodes(db),
		Audit:        repositories.NewAudit(db),
		Mailer:       h.mail,
		Hasher:       PasswordHasher{Iterations: 10},
		TokenTTL:     time.Hour,
		ResetCodeTTL: 15 * time.Minute,
		Now:          h.clock.now,
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h harness) register(t *testing.T) models.User {
	t.Helper()
	u, err := h.auth.Register(context.Background(), testEmail, "Ana", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (h harness) login(t *testing.T, password string) LoginResult {
	t.Helper()
	res, err := h.auth.Login(context.Background(), testEmail, password)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var codePattern = regexp.MustCompile(`es: ([A-Z2-9]{8})`)

func (h harness) requestCode(t *testing.T) string {
	t.Helper()
	if err := h.auth.RequestPasswordReset(context.Background(), testEmail); err != nil {
		t.Fatal(err)
	}
	msgs := h.mail.Messages()
	if len(msgs) == 0 {
		t.Fatal("no se envió correo")
	}
	m := codePattern.FindStringSubmatch(msgs[len(msgs)-1].Body)
	if m == nil {
		t.Fatalf("no hay código en %q", msgs[len(msgs)-1].Body)
	}
	return m[1]
}

func TestRegister(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u, err := h.auth.Register(ctx, "  Ana@ACME.example ", " Ana ", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != testEmail || u.Name != "Ana" || u.Role != models.RoleClient || u.OrganizationID != nil {
		t.Fatalf("usuario inesperado: %+v", u)
	}
	if strings.Contains(u.PasswordHash, testPassword) {
		t.Fatal("la contraseña se guardó en claro")
	}
	if _, err := h.auth.Register(ctx, "ANA@acme.example", "Otra", testPassword); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("got %v, want ErrEmailTaken", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	h := newHarness(t)
	cases := []struct{ email, name, password, field string }{
		{"no-es-correo", "Ana", testPassword, "email"},
		{"Ana <ana@acme.example>", "Ana", testPassword, "email"},
		{"ana@localhost", "Ana", testPassword, "email"},
		{testEmail, "   ", testPassword, "name"},
		{testEmail, "A\nB", testPassword, "name"},
		{testEmail, strings.Repeat("a", MaxNameLen+1), testPassword, "name"},
		{testEmail, "Ana", "corta", "password"},
		{testEmail, "Ana", strings.Repeat("a", MaxPasswordLen+1), "password"},
	}
	for _, c := range cases {
		_, err := h.auth.Register(context.Background(), c.email, c.name, c.password)
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Fields[c.field] == "" {
			t.Errorf("(%q,%q,%d): got %v, want error en %s", c.email, c.name, len(c.password), err, c.field)
		}
	}
}

func TestLoginAndTokenExpiry(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.register(t)
	res := h.login(t, testPassword)
	if !res.ExpiresAt.Equal(h.clock.t.Add(time.Hour)) {
		t.Fatalf("expiración inesperada: %v", res.ExpiresAt)
	}

	h.clock.t = res.ExpiresAt.Add(-time.Millisecond)
	if u, err := h.auth.Authenticate(ctx, res.Token); err != nil || u.Email != testEmail {
		t.Fatalf("token vigente: %+v, %v", u, err)
	}
	h.clock.t = res.ExpiresAt
	if _, err := h.auth.Authenticate(ctx, res.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("token caducado: got %v", err)
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	for _, c := range [][2]string{{testEmail, "incorrecta-123"}, {"nadie@acme.example", testPassword}} {
		if _, err := h.auth.Login(context.Background(), c[0], c[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%v: got %v", c, err)
		}
	}
	for _, token := range []string{"", "inventado"} {
		if _, err := h.auth.Authenticate(context.Background(), token); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("token %q: got %v", token, err)
		}
	}
}

func TestLogoutRevokesOnlyThatToken(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.register(t)
	first, second := h.login(t, testPassword), h.login(t, testPassword)
	if first.Token == second.Token {
		t.Fatal("los tokens deben ser distintos")
	}
	if err := h.auth.Logout(ctx, first.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := h.auth.Authenticate(ctx, first.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("token cerrado: got %v", err)
	}
	if _, err := h.auth.Authenticate(ctx, second.Token); err != nil {
		t.Fatalf("la otra sesión debe seguir viva: %v", err)
	}
}

func TestPasswordReset(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.register(t)
	session := h.login(t, testPassword)
	code := h.requestCode(t)

	// Una contraseña no válida no consume el código.
	var ve *ValidationError
	if err := h.auth.ResetPassword(ctx, testEmail, code, "corta"); !errors.As(err, &ve) {
		t.Fatalf("got %v, want ValidationError", err)
	}
	// El código se acepta en minúsculas y con separadores.
	typed := " " + strings.ToLower(code[:4]) + "-" + code[4:] + " "
	if err := h.auth.ResetPassword(ctx, testEmail, typed, newPassword); err != nil {
		t.Fatal(err)
	}
	if err := h.auth.ResetPassword(ctx, testEmail, code, "una-tercera-clave"); !errors.Is(err, ErrInvalidResetCode) {
		t.Fatalf("segundo uso: got %v", err)
	}
	if _, err := h.auth.Authenticate(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("las sesiones previas deben cerrarse: %v", err)
	}
	if _, err := h.auth.Login(ctx, testEmail, testPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("la contraseña antigua sigue valiendo: %v", err)
	}
	h.login(t, newPassword)
}

func TestPasswordResetRejections(t *testing.T) {
	ctx := context.Background()

	t.Run("caducado", func(t *testing.T) {
		h := newHarness(t)
		h.register(t)
		code := h.requestCode(t)
		h.clock.t = h.clock.t.Add(15 * time.Minute)
		if err := h.auth.ResetPassword(ctx, testEmail, code, newPassword); !errors.Is(err, ErrInvalidResetCode) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("sustituido por otro", func(t *testing.T) {
		h := newHarness(t)
		h.register(t)
		old, fresh := h.requestCode(t), h.requestCode(t)
		if err := h.auth.ResetPassword(ctx, testEmail, old, newPassword); !errors.Is(err, ErrInvalidResetCode) {
			t.Fatalf("código antiguo: got %v", err)
		}
		if err := h.auth.ResetPassword(ctx, testEmail, fresh, newPassword); err != nil {
			t.Fatalf("código nuevo: %v", err)
		}
	})

	t.Run("demasiados intentos", func(t *testing.T) {
		h := newHarness(t)
		h.register(t)
		code := h.requestCode(t)
		for range MaxResetAttempts {
			if err := h.auth.ResetPassword(ctx, testEmail, "XXXXXXXX", newPassword); !errors.Is(err, ErrInvalidResetCode) {
				t.Fatalf("got %v", err)
			}
		}
		if err := h.auth.ResetPassword(ctx, testEmail, code, newPassword); !errors.Is(err, ErrInvalidResetCode) {
			t.Fatalf("el código debía estar anulado: %v", err)
		}
	})

	t.Run("de otra cuenta", func(t *testing.T) {
		h := newHarness(t)
		h.register(t)
		code := h.requestCode(t)
		if _, err := h.auth.Register(ctx, "luis@acme.example", "Luis", testPassword); err != nil {
			t.Fatal(err)
		}
		err := h.auth.ResetPassword(ctx, "luis@acme.example", code, newPassword)
		if !errors.Is(err, ErrInvalidResetCode) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("correo desconocido", func(t *testing.T) {
		h := newHarness(t)
		if err := h.auth.RequestPasswordReset(ctx, "nadie@acme.example"); err != nil {
			t.Fatal(err)
		}
		if n := len(h.mail.Messages()); n != 0 {
			t.Fatalf("se enviaron %d correos", n)
		}
	})
}

func TestResetCodeIsConsumedOnceUnderConcurrency(t *testing.T) {
	h := newHarness(t)
	h.register(t)
	code := h.requestCode(t)
	var ok atomic.Int32
	var wg sync.WaitGroup
	// Por debajo de MaxResetAttempts para que el límite no enmascare el resultado.
	for range MaxResetAttempts {
		wg.Go(func() {
			err := h.auth.ResetPassword(context.Background(), testEmail, code, newPassword)
			switch {
			case err == nil:
				ok.Add(1)
			case !errors.Is(err, ErrInvalidResetCode):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatalf("canjes correctos = %d, want 1", ok.Load())
	}
}

func TestPasswordHasher(t *testing.T) {
	h := PasswordHasher{Iterations: 10}
	a, err := h.Hash("secreto-123")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := h.Hash("secreto-123")
	if a == b {
		t.Fatal("la sal debe ser aleatoria")
	}
	if !h.Verify(a, "secreto-123") || h.Verify(a, "secreto-124") || h.Verify("basura", "secreto-123") {
		t.Fatal("verificación incorrecta")
	}
}
