package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

type auditWorld struct {
	ticketWorld
	audit         *Audit
	notifications *Notifications
}

func newAuditWorld(t *testing.T) auditWorld {
	t.Helper()
	w := newTicketWorld(t)
	return auditWorld{w,
		NewAudit(repositories.NewAudit(w.db), w.clock.now),
		NewNotifications(repositories.NewNotifications(w.db), w.mail, "http://tickets.example",
			slog.New(slog.DiscardHandler)),
	}
}

// actions devuelve, de la más antigua a la más reciente, las acciones
// registradas a partir de la entrada since.
func (w auditWorld) actions(t *testing.T, since int) ([]models.Action, []models.AuditEntry) {
	t.Helper()
	page, err := w.audit.List(context.Background(), w.root, AuditQuery{PerPage: MaxPerPage})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(page.Entries)
	entries := page.Entries[since:]
	out := []models.Action{}
	for _, e := range entries {
		out = append(out, e.Action)
	}
	return out, entries
}

func (w auditWorld) count(t *testing.T) int {
	t.Helper()
	actions, _ := w.actions(t, 0)
	return len(actions)
}

func TestAuditOfAccountActions(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	since := w.count(t)

	u := w.register(t)
	if _, err := w.signIn(testEmail, "contraseña-equivocada"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	// Quien escribe su contraseña en el campo del correo no debe verla guardada.
	if _, err := w.signIn("mi-clave-secreta", "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	session, err := w.signIn(testEmail, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // El segundo cierre no cierra nada y no se registra.
		if err := w.auth.Logout(ctx, session.Token); err != nil {
			t.Fatal(err)
		}
	}
	code := w.requestCode(t)
	if err := w.auth.ResetPassword(ctx, testEmail, code, newPassword); err != nil {
		t.Fatal(err)
	}

	got, entries := w.actions(t, since)
	want := []models.Action{models.ActionRegister, models.ActionLoginFailed, models.ActionLoginFailed,
		models.ActionLogin, models.ActionLogout, models.ActionPasswordResetRequested, models.ActionPasswordReset}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	login := entries[3]
	if login.ActorID == nil || *login.ActorID != u.ID || login.ActorEmail != testEmail || !login.At.Equal(w.clock.t) {
		t.Fatalf("entrada de inicio de sesión: %+v", login)
	}
	failed := entries[1]
	if failed.ActorID != nil || failed.EntityID == nil || *failed.EntityID != u.ID {
		t.Fatalf("el intento fallido es anónimo y señala la cuenta: %+v", failed)
	}
	all, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testPassword, newPassword, "mi-clave-secreta", "contraseña-equivocada",
		code, session.Token, "pbkdf2"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("la auditoría contiene %q", secret)
		}
	}
}

func TestAuditOfAdministrationAndTickets(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	since := w.count(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	ticket := w.open(t, w.acmeClient, NewTicket{Title: "Original", Tags: []string{"a"}})
	_, err := w.tickets.Update(ctx, w.acmeAdmin, ticket.ID, TicketChanges{Title: ptr("Nuevo"),
		Status: ptr(models.StatusInProgress), Assignee: &Assignment{ID: &w.acmeAgent.ID}})
	check(err)
	// Guardar sin cambiar nada no deja rastro.
	_, err = w.tickets.Update(ctx, w.acmeAdmin, ticket.ID, TicketChanges{Title: ptr("Nuevo")})
	check(err)
	_, err = w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID, models.RoleClient)
	check(err)
	_, err = w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID, models.RoleClient)
	check(err)
	_, err = w.members.Deactivate(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID)
	check(err)
	_, err = w.members.Reactivate(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID)
	check(err)
	token := w.invite(t, w.acmeAdmin, w.acme, "nueva@x.example", models.RoleAgent)
	_, err = w.members.Accept(ctx, token, "Nueva", testPassword)
	check(err)
	check(w.tickets.Delete(ctx, w.acmeAdmin, ticket.ID))
	_, err = w.orgs.Create(ctx, w.root, "Initech")
	check(err)
	for range 2 {
		_, err = w.orgs.Deactivate(ctx, w.root, w.globex)
		check(err)
	}

	got, entries := w.actions(t, since)
	want := []models.Action{
		models.ActionTicketCreate, models.ActionTicketUpdate, models.ActionTicketStatus, models.ActionTicketAssign,
		models.ActionRoleChange, models.ActionTicketAssign, // El ticket pendiente queda libre.
		models.ActionUserDeactivate, models.ActionUserReactivate, models.ActionUserInvite,
		models.ActionInvitationAccepted, models.ActionTicketDelete, models.ActionOrganizationCreate,
		models.ActionOrganizationDeactivate,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	for i, contains := range map[int]string{
		1:  `{"title":{"from":"Original","to":"Nuevo"}}`,
		2:  `{"status":{"from":"open","to":"in_progress"}}`,
		4:  `"role":{"from":"agent","to":"client"}`,
		5:  `"automatic":true`,
		8:  `"email":"nueva@x.example"`,
		10: `"title":"Nuevo"`,
	} {
		if !strings.Contains(string(entries[i].Data), contains) {
			t.Errorf("%s: %s no contiene %s", entries[i].Action, entries[i].Data, contains)
		}
	}
	all, _ := json.Marshal(entries)
	if strings.Contains(string(all), token) {
		t.Error("la auditoría contiene el token de invitación")
	}
}

func TestAuditVisibilityAndFilters(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	acmeTicket := w.open(t, w.acmeClient, NewTicket{Title: "acme"})
	w.clock.t = w.clock.t.Add(24 * time.Hour)
	w.open(t, w.other, NewTicket{Title: "globex"})

	for _, actor := range []models.User{w.acmeAgent, w.acmeClient} {
		if _, err := w.audit.List(ctx, actor, AuditQuery{}); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: %v", actor.Role, err)
		}
	}
	list := func(actor models.User, q AuditQuery) AuditPage {
		t.Helper()
		page, err := w.audit.List(ctx, actor, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	for _, q := range []AuditQuery{{}, {OrganizationID: &w.globex}, {ActorEmail: w.other.Email}} {
		for _, e := range list(w.acmeAdmin, q).Entries {
			if e.OrganizationID == nil || *e.OrganizationID != w.acme {
				t.Fatalf("%+v: el administrador de Acme ve %+v", q, e)
			}
		}
	}
	second := w.clock.t.Truncate(24 * time.Hour)
	for name, c := range map[string]struct {
		q    AuditQuery
		want int
	}{
		"acción":  {AuditQuery{Action: models.ActionTicketCreate}, 2},
		"usuario": {AuditQuery{ActorID: &w.acmeClient.ID}, 1},
		"correo":  {AuditQuery{ActorEmail: " ADMIN@globex.example "}, 1},
		"entidad": {AuditQuery{EntityType: models.EntityTicket, EntityID: &acmeTicket.ID}, 1},
		"desde":   {AuditQuery{Action: models.ActionTicketCreate, From: &second}, 1},
		"hasta":   {AuditQuery{Action: models.ActionTicketCreate, Before: &second}, 1},
	} {
		if got := list(w.root, c.q).Total; got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	page := list(w.root, AuditQuery{PerPage: 1, Page: 2})
	if len(page.Entries) != 1 || page.TotalPages != page.Total {
		t.Errorf("paginación: %+v", page)
	}
	for field, q := range map[string]AuditQuery{
		"action": {Action: "nada"}, "entity_type": {EntityType: "x"}, "per_page": {PerPage: 101},
		"to": {From: &second, Before: &second},
	} {
		if _, err := w.audit.List(ctx, w.root, q); !fieldError(err, field) {
			t.Errorf("%s: %v", field, err)
		}
	}
}

func TestAuditIsAppendOnlyAndAtomic(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "Original"})
	for _, statement := range []string{`UPDATE audit_log SET action = 'x'`, `DELETE FROM audit_log`} {
		if _, err := w.db.Exec(statement); err == nil {
			t.Errorf("%s debería fallar", statement)
		}
	}

	if _, err := w.db.Exec(`CREATE TRIGGER sin_auditoria BEFORE INSERT ON audit_log
		BEGIN SELECT RAISE(ABORT, 'auditoría no disponible'); END`); err != nil {
		t.Fatal(err)
	}
	sent := len(w.mail.Messages())
	if _, err := w.tickets.Update(ctx, w.acmeAdmin, ticket.ID, TicketChanges{Title: ptr("Cambiado"),
		Assignee: &Assignment{ID: &w.acmeAgent.ID}}); err == nil {
		t.Fatal("sin auditoría no debe haber cambio")
	}
	if _, err := w.members.Deactivate(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID); err == nil {
		t.Fatal("sin auditoría no debe haber desactivación")
	}
	if _, err := w.signIn(w.acmeAgent.Email, testPassword); err == nil {
		t.Fatal("sin auditoría no debe haber sesión")
	}
	got, err := w.tickets.Get(ctx, w.root, ticket.ID)
	if err != nil || got.Title != "Original" || got.AssigneeID != nil {
		t.Fatalf("el cambio no se revirtió: %+v, %v", got, err)
	}
	var sessions, notifications int
	if err := w.db.QueryRow(`SELECT (SELECT count(*) FROM sessions), (SELECT count(*) FROM notifications)`).
		Scan(&sessions, &notifications); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || notifications != 0 || len(w.mail.Messages()) != sent {
		t.Fatalf("efectos parciales: %d sesiones, %d notificaciones", sessions, notifications)
	}
}

func TestTicketNotifications(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "Impresora"})
	update := func(actor models.User, c TicketChanges) []string {
		t.Helper()
		before := len(w.mail.Messages())
		if _, err := w.tickets.Update(ctx, actor, ticket.ID, c); err != nil {
			t.Fatal(err)
		}
		to := []string{}
		for _, m := range w.mail.Messages()[before:] {
			to = append(to, m.To+" "+m.Subject)
		}
		return to
	}
	agent, client := w.acmeAgent.Email, w.acmeClient.Email
	assign := TicketChanges{Assignee: &Assignment{ID: &w.acmeAgent.ID}}
	status := func(s models.Status) TicketChanges { return TicketChanges{Status: &s} }

	if got := update(w.acmeAdmin, assign); !slices.Equal(got, []string{agent + " Ticket #1 asignado"}) {
		t.Fatalf("asignación: %v", got)
	}
	if got := update(w.acmeAdmin, assign); len(got) != 0 {
		t.Fatalf("reasignar al mismo no avisa: %v", got)
	}
	if got := update(w.acmeAdmin, TicketChanges{Title: ptr("Impresora rota")}); len(got) != 0 {
		t.Fatalf("editar no avisa: %v", got)
	}
	if got := update(w.acmeAdmin, status(models.StatusOnHold)); !slices.Equal(got,
		[]string{client + " Ticket #1: En espera", agent + " Ticket #1: En espera"}) {
		t.Fatalf("estado: %v", got)
	}
	if got := update(w.acmeAgent, status(models.StatusResolved)); !slices.Equal(got,
		[]string{client + " Ticket #1: Resuelto"}) {
		t.Fatalf("quien cambia no se avisa a sí mismo: %v", got)
	}
	last := w.mail.Messages()
	if body := last[len(last)-1].Body; !strings.Contains(body, "«Impresora rota»") ||
		!strings.Contains(body, "http://tickets.example/app/tickets/1") {
		t.Fatalf("cuerpo: %s", body)
	}

	// Un agente que pasó a cliente ya no ve el ticket: no debe recibir su título.
	if _, err := w.members.ChangeRole(ctx, w.acmeAdmin, w.acme, w.acmeAgent.ID, models.RoleClient); err != nil {
		t.Fatal(err)
	}
	if got := update(w.acmeAdmin, status(models.StatusClosed)); !slices.Equal(got,
		[]string{client + " Ticket #1: Cerrado"}) {
		t.Fatalf("destinatario sin visibilidad: %v", got)
	}
	if _, err := w.members.Deactivate(ctx, w.acmeAdmin, w.acme, w.acmeClient.ID); err != nil {
		t.Fatal(err)
	}
	if got := update(w.acmeAdmin, status(models.StatusOpen)); len(got) != 0 {
		t.Fatalf("destinatario desactivado: %v", got)
	}

	page, err := w.notifications.List(ctx, w.acmeAgent, 0, 0)
	if err != nil || page.Total != 2 || page.Notifications[0].Type != models.NotificationStatus ||
		page.Notifications[1].Type != models.NotificationAssigned || !page.Notifications[0].Delivered {
		t.Fatalf("lista del agente: %+v, %v", page, err)
	}
	if other, err := w.notifications.List(ctx, w.other, 0, 0); err != nil || other.Total != 0 {
		t.Fatalf("lista ajena: %+v, %v", other, err)
	}
}

type failingSender struct{}

func (failingSender) Send(context.Context, mail.Message) error { return errors.New("servidor caído") }

func TestFailedDeliveryKeepsTheChange(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	w.tickets.notifier = NewNotifications(repositories.NewNotifications(w.db), failingSender{}, "",
		slog.New(slog.DiscardHandler))
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "T"})
	got, err := w.tickets.Update(ctx, w.acmeAdmin, ticket.ID,
		TicketChanges{Assignee: &Assignment{ID: &w.acmeAgent.ID}})
	if err != nil || got.AssigneeID == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	page, err := w.notifications.List(ctx, w.acmeAgent, 1, 10)
	if err != nil || page.Total != 1 || page.Notifications[0].Delivered {
		t.Fatalf("debe constar como no entregada: %+v, %v", page, err)
	}
}

func TestInvitationNotificationLinkedOnAccept(t *testing.T) {
	w := newAuditWorld(t)
	ctx := context.Background()
	// Alguien registra el correo antes de aceptar la invitación.
	squatter := w.register(t)
	token := w.invite(t, w.acmeAdmin, w.acme, testEmail, models.RoleAgent)
	if page, err := w.notifications.List(ctx, squatter, 0, 0); err != nil || page.Total != 0 {
		t.Fatalf("sin demostrar el correo no se ve la invitación: %+v, %v", page, err)
	}
	u, err := w.members.Accept(ctx, token, "Ana", newPassword)
	if err != nil {
		t.Fatal(err)
	}
	page, err := w.notifications.List(ctx, u, 0, 0)
	if err != nil || page.Total != 1 {
		t.Fatalf("got %+v, %v", page, err)
	}
	n := page.Notifications[0]
	if n.Type != models.NotificationInvited || !n.Delivered || !strings.Contains(n.Message, "Acme") ||
		strings.Contains(n.Message+n.Subject, token) {
		t.Fatalf("notificación: %+v", n)
	}
}
