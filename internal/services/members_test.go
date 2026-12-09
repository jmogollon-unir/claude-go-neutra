package services

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// world es un escenario con dos organizaciones y usuarios de cada rol.
type world struct {
	harness
	orgs    *Organizations
	members *Members

	acme, globex                                  int64
	root, acmeAdmin, acmeAgent, acmeClient, other models.User
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t)
	w := &world{harness: h}
	orgRepo := repositories.NewOrganizations(h.db)
	users := repositories.NewUsers(h.db)
	w.orgs = NewOrganizations(orgRepo, h.clock.now)
	w.members = NewMembers(MembersConfig{
		Users: users, Organizations: orgRepo, Invitations: repositories.NewInvitations(h.db),
		Notifications: repositories.NewNotifications(h.db),
		Mailer:        h.mail, Hasher: PasswordHasher{Iterations: 10}, InviteTTL: 48 * time.Hour,
		BaseURL: "http://tickets.example", Now: h.clock.now,
	})

	hash, err := PasswordHasher{Iterations: 10}.Hash(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	add := func(email string, role models.Role, org *int64) models.User {
		u := models.User{Email: email, Name: email, PasswordHash: hash, Role: role,
			OrganizationID: org, CreatedAt: h.clock.t}
		if err := users.Create(ctx, &u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	w.root = add("root@x.example", models.RoleGlobalAdmin, nil)
	for name, dst := range map[string]*int64{"Acme": &w.acme, "Globex": &w.globex} {
		o, err := w.orgs.Create(ctx, w.root, name)
		if err != nil {
			t.Fatal(err)
		}
		*dst = o.ID
	}
	w.acmeAdmin = add("admin@acme.example", models.RoleOrgAdmin, &w.acme)
	w.acmeAgent = add("agente@acme.example", models.RoleAgent, &w.acme)
	w.acmeClient = add("cliente@acme.example", models.RoleClient, &w.acme)
	w.other = add("admin@globex.example", models.RoleOrgAdmin, &w.globex)
	return w
}

func (w *world) signIn(email, password string) (LoginResult, error) {
	return w.auth.Login(context.Background(), email, password)
}

var linkPattern = regexp.MustCompile(`http://tickets\.example/app/invitations/accept\?\S+`)

func (w *world) invite(t *testing.T, actor models.User, org int64, email string, role models.Role) string {
	t.Helper()
	if _, err := w.members.Invite(context.Background(), actor, org, email, role); err != nil {
		t.Fatal(err)
	}
	msgs := w.mail.Messages()
	last := msgs[len(msgs)-1]
	link, err := url.Parse(linkPattern.FindString(last.Body))
	if err != nil || last.To != NormalizeEmail(email) || link.Query().Get("token") == "" {
		t.Fatalf("correo de invitación inesperado: %+v", last)
	}
	return link.Query().Get("token")
}

func TestOrganizationsOnlyForGlobalAdmin(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for _, actor := range []models.User{w.acmeAdmin, w.acmeAgent, w.acmeClient} {
		_, errCreate := w.orgs.Create(ctx, actor, "Nueva")
		_, errList := w.orgs.List(ctx, actor)
		_, errGet := w.orgs.Get(ctx, actor, w.acme)
		_, errOff := w.orgs.Deactivate(ctx, actor, w.acme)
		for _, err := range []error{errCreate, errList, errGet, errOff} {
			if !errors.Is(err, ErrForbidden) {
				t.Errorf("%s: got %v, want ErrForbidden", actor.Role, err)
			}
		}
	}
	if _, err := w.orgs.Create(ctx, w.root, "ACME"); !errors.Is(err, ErrOrganizationExists) {
		t.Errorf("nombre repetido: %v", err)
	}
	var ve *ValidationError
	if _, err := w.orgs.Create(ctx, w.root, "  "); !errors.As(err, &ve) {
		t.Errorf("nombre vacío: %v", err)
	}
	if _, err := w.orgs.Get(ctx, w.root, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("inexistente: %v", err)
	}
	if _, err := w.orgs.Deactivate(ctx, w.root, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("desactivar inexistente: %v", err)
	}
	if list, err := w.orgs.List(ctx, w.root); err != nil || len(list) != 2 || !list[0].Active {
		t.Fatalf("lista: %+v, %v", list, err)
	}
}

func TestUserManagementPermissions(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	attempt := func(actor models.User, org, target int64) []error {
		_, e1 := w.members.List(ctx, actor, org)
		_, e2 := w.members.Invite(ctx, actor, org, "x@x.example", models.RoleAgent)
		_, e3 := w.members.ChangeRole(ctx, actor, org, target, models.RoleClient)
		_, e4 := w.members.Deactivate(ctx, actor, org, target)
		_, e5 := w.members.Reactivate(ctx, actor, org, target)
		return []error{e1, e2, e3, e4, e5}
	}
	for _, actor := range []models.User{w.acmeAgent, w.acmeClient, w.other} {
		for i, err := range attempt(actor, w.acme, w.acmeAdmin.ID) {
			if !errors.Is(err, ErrForbidden) {
				t.Errorf("%s operación %d: got %v, want ErrForbidden", actor.Email, i, err)
			}
		}
	}
	// Un usuario de otra organización no se alcanza ni indicando la propia.
	for i, err := range attempt(w.acmeAdmin, w.acme, w.other.ID)[2:] {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("operación %d sobre usuario ajeno: got %v, want ErrNotFound", i, err)
		}
	}
	list, err := w.members.List(ctx, w.acmeAdmin, w.acme)
	if err != nil || len(list) != 3 {
		t.Fatalf("lista propia: %d usuarios, %v", len(list), err)
	}
	if _, err := w.members.List(ctx, w.root, w.globex); err != nil {
		t.Fatalf("el administrador global gestiona todas: %v", err)
	}
	if _, err := w.members.List(ctx, w.root, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("organización inexistente: %v", err)
	}
}

func TestChangeRole(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	u, err := w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, w.acmeClient.ID, models.RoleAgent)
	if err != nil || u.Role != models.RoleAgent {
		t.Fatalf("got %+v, %v", u, err)
	}
	var ve *ValidationError
	for _, role := range []models.Role{models.RoleGlobalAdmin, "root", ""} {
		if _, err := w.members.ChangeRole(ctx, w.root, w.acme, w.acmeClient.ID, role); !errors.As(err, &ve) {
			t.Errorf("rol %q: %v", role, err)
		}
	}
	if _, err := w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, w.acmeAdmin.ID, models.RoleClient); !errors.Is(err, ErrSelfModification) {
		t.Errorf("rol propio: %v", err)
	}
	if _, err := w.members.Deactivate(ctx, w.acmeAdmin, w.acme, w.acmeAdmin.ID); !errors.Is(err, ErrSelfModification) {
		t.Errorf("desactivarse: %v", err)
	}
}

// El actor puede llegar con datos obsoletos: manda lo que dice la base de datos.
func TestDemotedAdminLosesPermissionImmediately(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	second := w.acmeAgent
	if _, err := w.members.ChangeRole(ctx, w.root, w.acme, second.ID, models.RoleOrgAdmin); err != nil {
		t.Fatal(err)
	}
	second.Role = models.RoleOrgAdmin

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() {
		_, errs[0] = w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, second.ID, models.RoleClient)
	})
	wg.Go(func() {
		_, errs[1] = w.members.ChangeRole(ctx, second, w.acme, w.acmeAdmin.ID, models.RoleClient)
	})
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrForbidden) {
		t.Fatalf("solo una degradación debe prosperar: %v", errs)
	}
}

func TestDeactivateAndReactivate(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	session, err := w.signIn(w.acmeAgent.Email, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.auth.RequestPasswordReset(ctx, w.acmeAgent.Email); err != nil {
		t.Fatal(err)
	}
	code := codePattern.FindStringSubmatch(w.mail.Messages()[0].Body)[1]

	u, err := w.members.Deactivate(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID)
	if err != nil || u.Active {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := w.signIn(w.acmeAgent.Email, testPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("inicio de sesión desactivado: %v", err)
	}
	if _, err := w.auth.Authenticate(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("sesión previa: %v", err)
	}
	if err := w.auth.ResetPassword(ctx, w.acmeAgent.Email, code, newPassword); !errors.Is(err, ErrInvalidResetCode) {
		t.Fatalf("código previo: %v", err)
	}
	sent := len(w.mail.Messages())
	if err := w.auth.RequestPasswordReset(ctx, w.acmeAgent.Email); err != nil || len(w.mail.Messages()) != sent {
		t.Fatalf("no se deben enviar códigos a desactivados: %v", err)
	}
	if _, err := w.members.Invite(ctx, w.root, w.globex, w.acmeAgent.Email, models.RoleAgent); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("invitar a un desactivado: %v", err)
	}

	if _, err := w.members.Reactivate(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.auth.Authenticate(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("reactivar no recupera sesiones: %v", err)
	}
	if _, err := w.signIn(w.acmeAgent.Email, testPassword); err != nil {
		t.Fatal(err)
	}
}

func TestDeactivateOrganization(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	session, err := w.signIn(w.acmeClient.Email, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	token := w.invite(t, w.acmeAdmin, w.acme, "nueva@x.example", models.RoleAgent)
	for range 2 { // Idempotente.
		o, err := w.orgs.Deactivate(ctx, w.root, w.acme)
		if err != nil || o.Active {
			t.Fatalf("got %+v, %v", o, err)
		}
	}
	if _, err := w.signIn(w.acmeClient.Email, testPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("inicio de sesión: %v", err)
	}
	if _, err := w.auth.Authenticate(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("sesión: %v", err)
	}
	if _, err := w.members.Accept(ctx, token, "Nueva", testPassword); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("invitación: %v", err)
	}
	if _, err := w.members.Invite(ctx, w.root, w.acme, "z@x.example", models.RoleAgent); !errors.Is(err, ErrOrganizationInactive) {
		t.Fatalf("invitar: %v", err)
	}
	if _, err := w.members.Reactivate(ctx, w.root, w.acme, w.acmeAgent.ID); !errors.Is(err, ErrOrganizationInactive) {
		t.Fatalf("reactivar usuario: %v", err)
	}
	if _, err := w.signIn(w.other.Email, testPassword); err != nil {
		t.Fatalf("la otra organización no se ve afectada: %v", err)
	}
}

func TestInviteAndAccept(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	token := w.invite(t, w.acmeAdmin, w.acme, " Nueva@X.example ", models.RoleAgent)

	if inv, err := w.members.Invitation(ctx, token); err != nil || inv.OrganizationName != "Acme" || inv.Email != "nueva@x.example" {
		t.Fatalf("consulta: %+v, %v", inv, err)
	}
	// Datos no válidos no consumen la invitación.
	var ve *ValidationError
	if _, err := w.members.Accept(ctx, token, "", "corta"); !errors.As(err, &ve) {
		t.Fatalf("validación: %v", err)
	}
	u, err := w.members.Accept(ctx, token, "Nueva", newPassword)
	if err != nil || u.Role != models.RoleAgent || u.OrganizationID == nil || *u.OrganizationID != w.acme || !u.Active {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := w.members.Accept(ctx, token, "Otra", newPassword); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("segundo uso: %v", err)
	}
	if _, err := w.signIn("nueva@x.example", newPassword); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationRejections(t *testing.T) {
	ctx := context.Background()
	const email = "nueva@x.example"
	expectInvalid := func(t *testing.T, w *world, token string) {
		t.Helper()
		if _, err := w.members.Accept(ctx, token, "Nueva", newPassword); !errors.Is(err, ErrInvalidInvitation) {
			t.Fatalf("got %v, want ErrInvalidInvitation", err)
		}
	}

	t.Run("caducada", func(t *testing.T) {
		w := newWorld(t)
		token := w.invite(t, w.acmeAdmin, w.acme, email, models.RoleClient)
		w.clock.t = w.clock.t.Add(48 * time.Hour)
		expectInvalid(t, w, token)
	})
	t.Run("sustituida", func(t *testing.T) {
		w := newWorld(t)
		old := w.invite(t, w.acmeAdmin, w.acme, email, models.RoleClient)
		w.invite(t, w.acmeAdmin, w.acme, email, models.RoleAgent)
		expectInvalid(t, w, old)
	})
	t.Run("autor degradado", func(t *testing.T) {
		w := newWorld(t)
		token := w.invite(t, w.acmeAdmin, w.acme, email, models.RoleOrgAdmin)
		if _, err := w.members.ChangeRole(ctx, w.root, w.acme, w.acmeAdmin.ID, models.RoleClient); err != nil {
			t.Fatal(err)
		}
		expectInvalid(t, w, token)
	})
	t.Run("otra organización llegó antes", func(t *testing.T) {
		w := newWorld(t)
		first := w.invite(t, w.acmeAdmin, w.acme, email, models.RoleClient)
		second := w.invite(t, w.other, w.globex, email, models.RoleClient)
		if _, err := w.members.Accept(ctx, first, "Nueva", newPassword); err != nil {
			t.Fatal(err)
		}
		expectInvalid(t, w, second)
	})
	t.Run("inventada", func(t *testing.T) {
		expectInvalid(t, newWorld(t), strings.Repeat("a", 43))
	})
	t.Run("cuenta con organización o administrador global", func(t *testing.T) {
		w := newWorld(t)
		for _, existing := range []string{w.other.Email, w.acmeClient.Email, w.root.Email} {
			if _, err := w.members.Invite(ctx, w.acmeAdmin, w.acme, existing, models.RoleAgent); !errors.Is(err, ErrAccountExists) {
				t.Errorf("%s: %v", existing, err)
			}
		}
	})
}

// Quien registró de antemano el correo invitado no debe conservar el acceso.
func TestAcceptTakesOverSelfRegisteredAccount(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	registered := w.register(t)
	session, err := w.signIn(testEmail, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	token := w.invite(t, w.acmeAdmin, w.acme, testEmail, models.RoleAgent)
	u, err := w.members.Accept(ctx, token, "Ana García", newPassword)
	if err != nil || u.ID != registered.ID || u.Role != models.RoleAgent || u.Name != "Ana García" {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := w.auth.Authenticate(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("sesión previa: %v", err)
	}
	if _, err := w.signIn(testEmail, testPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("contraseña previa: %v", err)
	}
}
