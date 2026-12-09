package services

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

type ticketWorld struct {
	*world
	tickets *Tickets
}

func newTicketWorld(t *testing.T) ticketWorld {
	t.Helper()
	w := newWorld(t)
	notifier := NewNotifications(repositories.NewNotifications(w.db), w.mail, "http://tickets.example",
		slog.New(slog.DiscardHandler))
	return ticketWorld{w, NewTickets(repositories.NewTickets(w.db), repositories.NewUsers(w.db), notifier, w.clock.now)}
}

func (w ticketWorld) open(t *testing.T, actor models.User, in NewTicket) models.Ticket {
	t.Helper()
	if in.Description == "" {
		in.Description = "Detalle"
	}
	if in.Category == "" {
		in.Category = "general"
	}
	ticket, err := w.tickets.Create(context.Background(), actor, in)
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

func ptr[T any](v T) *T { return &v }

func fieldError(err error, field string) bool {
	var ve *ValidationError
	return errors.As(err, &ve) && ve.Fields[field] != ""
}

func ids(tickets []models.Ticket) []int64 {
	out := []int64{}
	for _, t := range tickets {
		out = append(out, t.ID)
	}
	return out
}

func TestCreateTicket(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	got := w.open(t, w.acmeClient, NewTicket{Title: "  Impresora ", Description: "línea 1\r\nlínea 2",
		Category: " Hardware ", Tags: []string{"Red", " red ", "", "A"}})
	if got.Title != "Impresora" || got.Description != "línea 1\nlínea 2" || got.Category != "hardware" ||
		!slices.Equal(got.Tags, []string{"a", "red"}) {
		t.Fatalf("no se normalizó: %+v", got)
	}
	if got.Status != models.StatusOpen || got.Priority != models.PriorityMedium || got.AssigneeID != nil ||
		got.OrganizationID != w.acme || got.CreatorID != w.acmeClient.ID || !got.CreatedAt.Equal(got.UpdatedAt) {
		t.Fatalf("valores iniciales: %+v", got)
	}

	valid := NewTicket{Title: "T", Description: "D", Category: "c"}
	for field, change := range map[string]func(*NewTicket){
		"title":       func(n *NewTicket) { n.Title = "a\nb" },
		"description": func(n *NewTicket) { n.Description = strings.Repeat("x", MaxDescriptionLen+1) },
		"category":    func(n *NewTicket) { n.Category = " " },
		"priority":    func(n *NewTicket) { n.Priority = "máxima" },
		"tags":        func(n *NewTicket) { n.Tags = []string{"a,b"} },
	} {
		in := valid
		change(&in)
		if _, err := w.tickets.Create(ctx, w.acmeClient, in); !fieldError(err, field) {
			t.Errorf("%s: %v", field, err)
		}
	}

	other := valid
	other.OrganizationID = &w.globex
	if _, err := w.tickets.Create(ctx, w.acmeAdmin, other); !errors.Is(err, ErrForbidden) {
		t.Errorf("organización ajena: %v", err)
	}
	if _, err := w.tickets.Create(ctx, w.root, valid); !fieldError(err, "organization_id") {
		t.Errorf("global sin organización: %v", err)
	}
	if got := w.open(t, w.root, other); got.OrganizationID != w.globex {
		t.Errorf("global: %+v", got)
	}
	if _, err := w.tickets.Create(ctx, w.register(t), valid); !errors.Is(err, ErrForbidden) {
		t.Errorf("cliente sin organización: %v", err)
	}
}

func TestTicketVisibility(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	mine := w.open(t, w.acmeClient, NewTicket{Title: "del cliente"})
	internal := w.open(t, w.acmeAgent, NewTicket{Title: "del agente"})
	foreign := w.open(t, w.other, NewTicket{Title: "de globex"})
	loose := w.register(t)

	for _, c := range []struct {
		actor models.User
		want  []int64
	}{
		{w.acmeClient, []int64{mine.ID}},
		{w.acmeAgent, []int64{mine.ID, internal.ID}},
		{w.acmeAdmin, []int64{mine.ID, internal.ID}},
		{w.other, []int64{foreign.ID}},
		{w.root, []int64{mine.ID, internal.ID, foreign.ID}},
		{loose, []int64{}},
	} {
		page, err := w.tickets.List(ctx, c.actor, TicketQuery{Sort: "id", Dir: "asc"})
		if err != nil || !slices.Equal(ids(page.Tickets), c.want) || page.Total != len(c.want) {
			t.Errorf("%s: %v (total %d), %v; want %v", c.actor.Email, ids(page.Tickets), page.Total, err, c.want)
		}
		counts, err := w.tickets.CountByStatus(ctx, c.actor, TicketQuery{})
		if err != nil || counts[models.StatusOpen] != len(c.want) || len(counts) != len(models.Statuses) {
			t.Errorf("%s: recuento %v, %v", c.actor.Email, counts, err)
		}
		for _, ticket := range []models.Ticket{mine, internal, foreign} {
			_, err := w.tickets.Get(ctx, c.actor, ticket.ID)
			if visible := slices.Contains(c.want, ticket.ID); visible != (err == nil) || (!visible && !errors.Is(err, ErrNotFound)) {
				t.Errorf("%s ticket %d: %v", c.actor.Email, ticket.ID, err)
			}
		}
	}

	// Filtrar por otra organización no amplía lo visible.
	page, err := w.tickets.List(ctx, w.acmeAgent, TicketQuery{OrganizationID: &w.globex})
	if err != nil || page.Total != 0 {
		t.Fatalf("fuga entre organizaciones: %+v, %v", page, err)
	}
}

func TestUpdateStatusAndAssignment(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "T", Tags: []string{"x"}})
	w.clock.t = w.clock.t.Add(time.Minute)

	got, err := w.tickets.Update(ctx, w.acmeClient, ticket.ID,
		TicketChanges{Title: ptr("Nuevo"), Priority: ptr(models.PriorityUrgent)})
	if err != nil || got.Title != "Nuevo" || got.Priority != models.PriorityUrgent || !slices.Equal(got.Tags, []string{"x"}) ||
		!got.UpdatedAt.After(got.CreatedAt) {
		t.Fatalf("got %+v, %v", got, err)
	}
	status := TicketChanges{Status: ptr(models.StatusInProgress)}
	assignTo := func(id int64) TicketChanges { return TicketChanges{Assignee: &Assignment{ID: &id}} }
	for _, c := range []TicketChanges{status, assignTo(w.acmeAgent.ID)} {
		if _, err := w.tickets.Update(ctx, w.acmeClient, ticket.ID, c); !errors.Is(err, ErrForbidden) {
			t.Errorf("cliente: %v", err)
		}
	}
	if _, err := w.tickets.Update(ctx, w.other, ticket.ID, status); !errors.Is(err, ErrNotFound) {
		t.Errorf("otra organización: %v", err)
	}
	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{}); !fieldError(err, "body") {
		t.Errorf("sin cambios: %v", err)
	}
	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Status: ptr(models.Status("x"))}); !fieldError(err, "status") {
		t.Errorf("estado: %v", err)
	}
	for _, id := range []int64{w.acmeClient.ID, w.acmeAdmin.ID, w.other.ID, 999} {
		if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, assignTo(id)); !fieldError(err, "assignee_id") {
			t.Errorf("asignar a %d: %v", id, err)
		}
	}
	got, err = w.tickets.Update(ctx, w.acmeAgent, ticket.ID, assignTo(w.acmeAgent.ID))
	if err != nil || got.AssigneeID == nil || *got.AssigneeID != w.acmeAgent.ID || got.AssigneeName == "" {
		t.Fatalf("asignar: %+v, %v", got, err)
	}
	got, err = w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Assignee: &Assignment{}})
	if err != nil || got.AssigneeID != nil {
		t.Fatalf("desasignar: %+v, %v", got, err)
	}

	stale := ticket.UpdatedAt
	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID,
		TicketChanges{Title: ptr("Pisado"), IfUnmodifiedSince: &stale}); !errors.Is(err, ErrTicketChanged) {
		t.Fatalf("versión antigua: %v", err)
	}

	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Status: ptr(models.StatusClosed)}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.tickets.Update(ctx, w.acmeClient, ticket.ID, TicketChanges{Title: ptr("Otro")}); !errors.Is(err, ErrTicketClosed) {
		t.Fatalf("cliente sobre cerrado: %v", err)
	}
	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Status: ptr(models.StatusOpen)}); err != nil {
		t.Fatalf("el personal puede reabrir: %v", err)
	}
}

func TestLeavingAgentRoleReleasesPendingTickets(t *testing.T) {
	for name, leave := range map[string]func(ticketWorld) error{
		"desactivado": func(w ticketWorld) error {
			_, err := w.members.Deactivate(context.Background(), w.acmeAdmin, w.acme, w.acmeAgent.ID)
			return err
		},
		"cambio de rol": func(w ticketWorld) error {
			_, err := w.members.ChangeRole(context.Background(), w.acmeAdmin, w.acme, w.acmeAgent.ID, models.RoleClient)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTicketWorld(t)
			ctx := context.Background()
			mine := &Assignment{ID: &w.acmeAgent.ID}
			pending := w.open(t, w.acmeClient, NewTicket{Title: "pendiente"})
			done := w.open(t, w.acmeClient, NewTicket{Title: "resuelto"})
			for id, c := range map[int64]TicketChanges{
				pending.ID: {Assignee: mine},
				done.ID:    {Assignee: mine, Status: ptr(models.StatusResolved)},
			} {
				if _, err := w.tickets.Update(ctx, w.acmeAdmin, id, c); err != nil {
					t.Fatal(err)
				}
			}
			if err := leave(w); err != nil {
				t.Fatal(err)
			}
			if got, _ := w.tickets.Get(ctx, w.acmeAdmin, pending.ID); got.AssigneeID != nil {
				t.Errorf("el pendiente debe quedar libre: %+v", got)
			}
			got, _ := w.tickets.Get(ctx, w.acmeAdmin, done.ID)
			if got.AssigneeID == nil {
				t.Fatal("el resuelto conserva su historial")
			}
			// Editarlo sin cambiar de agente sigue permitido.
			if _, err := w.tickets.Update(ctx, w.acmeAdmin, done.ID,
				TicketChanges{Title: ptr("revisado"), Assignee: mine}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDeleteTicket(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "T", Tags: []string{"x"}})
	for _, actor := range []models.User{w.acmeClient, w.acmeAgent} {
		if err := w.tickets.Delete(ctx, actor, ticket.ID); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: %v", actor.Role, err)
		}
	}
	if err := w.tickets.Delete(ctx, w.other, ticket.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("otra organización: %v", err)
	}
	if err := w.tickets.Delete(ctx, w.acmeAdmin, ticket.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.tickets.Get(ctx, w.root, ticket.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sigue existiendo: %v", err)
	}
	var tags int
	if err := w.db.QueryRow(`SELECT count(*) FROM ticket_tags`).Scan(&tags); err != nil || tags != 0 {
		t.Fatalf("etiquetas huérfanas: %d, %v", tags, err)
	}
}

func TestInactiveOrganizationIsReadOnly(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "T"})
	if _, err := w.orgs.Deactivate(ctx, w.root, w.acme); err != nil {
		t.Fatal(err)
	}
	_, errCreate := w.tickets.Create(ctx, w.root, NewTicket{OrganizationID: &w.acme, Title: "T", Description: "D", Category: "c"})
	_, errUpdate := w.tickets.Update(ctx, w.root, ticket.ID, TicketChanges{Title: ptr("x")})
	errDelete := w.tickets.Delete(ctx, w.root, ticket.ID)
	for _, err := range []error{errCreate, errUpdate, errDelete} {
		if !errors.Is(err, ErrOrganizationInactive) {
			t.Errorf("got %v", err)
		}
	}
	if _, err := w.tickets.Get(ctx, w.root, ticket.ID); err != nil {
		t.Errorf("la consulta sigue disponible: %v", err)
	}
	// El actor llega con datos de una sesión anterior a la desactivación.
	if _, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Title: ptr("x")}); !errors.Is(err, ErrForbidden) {
		t.Errorf("miembro sin acceso: %v", err)
	}
}

func TestSearchFilterSortAndPaginate(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	start := w.clock.t
	day := func(n int) {
		w.clock.t = start.AddDate(0, 0, n)
	}
	a := w.open(t, w.acmeClient, NewTicket{Title: "Impresión rota", Description: "No sale papel 100%",
		Priority: models.PriorityHigh, Category: "hardware", Tags: []string{"oficina", "urgente"}})
	day(1)
	b := w.open(t, w.acmeAgent, NewTicket{Title: "acceso VPN", Description: "Falla la impresión remota",
		Priority: models.PriorityUrgent, Category: "red", Tags: []string{"vpn"}})
	day(2)
	c := w.open(t, w.acmeClient, NewTicket{Title: "Zumbido", Description: "El monitor_1 zumba",
		Priority: models.PriorityLow, Category: "hardware"})
	if _, err := w.tickets.Update(ctx, w.acmeAdmin, b.ID, TicketChanges{
		Status: ptr(models.StatusInProgress), Assignee: &Assignment{ID: &w.acmeAgent.ID}}); err != nil {
		t.Fatal(err)
	}

	list := func(q TicketQuery) []int64 {
		t.Helper()
		if q.Sort == "" {
			q.Sort, q.Dir = "id", "asc"
		}
		page, err := w.tickets.List(ctx, w.acmeAdmin, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return ids(page.Tickets)
	}
	second := start.AddDate(0, 0, 1)
	third := start.AddDate(0, 0, 2)
	for name, c2 := range map[string]struct {
		q    TicketQuery
		want []int64
	}{
		"texto sin tildes ni mayúsculas": {TicketQuery{Text: "IMPRESION"}, []int64{a.ID, b.ID}},
		"todas las palabras":             {TicketQuery{Text: "impresión remota"}, []int64{b.ID}},
		"% literal":                      {TicketQuery{Text: "100%"}, []int64{a.ID}},
		"% solo":                         {TicketQuery{Text: "%"}, []int64{a.ID}},
		"_ literal":                      {TicketQuery{Text: "_"}, []int64{c.ID}},
		"comillas":                       {TicketQuery{Text: `' OR 1=1 --`}, []int64{}},
		"estado":                         {TicketQuery{Status: models.StatusOpen}, []int64{a.ID, c.ID}},
		"prioridad":                      {TicketQuery{Priority: models.PriorityUrgent}, []int64{b.ID}},
		"categoría":                      {TicketQuery{Category: " HARDWARE "}, []int64{a.ID, c.ID}},
		"etiqueta":                       {TicketQuery{Tag: "VPN"}, []int64{b.ID}},
		"agente":                         {TicketQuery{AssigneeID: &w.acmeAgent.ID}, []int64{b.ID}},
		"sin asignar":                    {TicketQuery{Unassigned: true}, []int64{a.ID, c.ID}},
		"rango":                          {TicketQuery{CreatedFrom: &second, CreatedBefore: &third}, []int64{b.ID}},
		"combinados":                     {TicketQuery{Category: "hardware", Text: "monitor", Status: models.StatusOpen}, []int64{c.ID}},
	} {
		if got := list(c2.q); !slices.Equal(got, c2.want) {
			t.Errorf("%s: got %v, want %v", name, got, c2.want)
		}
	}

	for field, want := range map[string][]int64{
		"title":       {b.ID, a.ID, c.ID},
		"description": {c.ID, b.ID, a.ID},
		"priority":    {c.ID, a.ID, b.ID},
		"status":      {a.ID, c.ID, b.ID},
		"category":    {a.ID, c.ID, b.ID},
		"tags":        {a.ID, b.ID, c.ID}, // Sin etiquetas, al final.
		"assignee":    {b.ID, a.ID, c.ID}, // Sin asignar, al final.
		"created_at":  {a.ID, b.ID, c.ID},
	} {
		if got := list(TicketQuery{Sort: field, Dir: "asc"}); !slices.Equal(got, want) {
			t.Errorf("sort=%s: got %v, want %v", field, got, want)
		}
	}
	for _, field := range repositories.SortFields() {
		for _, dir := range []string{"asc", "desc"} {
			if got := list(TicketQuery{Sort: field, Dir: dir}); len(got) != 3 {
				t.Errorf("sort=%s dir=%s: %v", field, dir, got)
			}
		}
	}
	if got := list(TicketQuery{Sort: "created_at"}); !slices.Equal(got, []int64{c.ID, b.ID, a.ID}) {
		t.Errorf("sentido por defecto descendente: %v", got)
	}

	page, err := w.tickets.List(ctx, w.acmeAdmin, TicketQuery{Sort: "id", Dir: "asc", PerPage: 2, Page: 2})
	if err != nil || !slices.Equal(ids(page.Tickets), []int64{c.ID}) || page.Total != 3 || page.TotalPages != 2 {
		t.Errorf("paginación: %+v, %v", page, err)
	}
	if page, err = w.tickets.List(ctx, w.acmeAdmin, TicketQuery{Page: 9}); err != nil || len(page.Tickets) != 0 || page.Total != 3 {
		t.Errorf("fuera de rango: %+v, %v", page, err)
	}

	for field, q := range map[string]TicketQuery{
		"sort":       {Sort: "id; DROP TABLE tickets"},
		"dir":        {Dir: "asc,(select 1)"},
		"per_page":   {PerPage: MaxPerPage + 1},
		"page":       {Page: -1},
		"status":     {Status: "abierto"},
		"priority":   {Priority: "alta"},
		"q":          {Text: strings.Repeat("a ", maxSearchTerms+1)},
		"created_to": {CreatedFrom: &third, CreatedBefore: &second},
	} {
		if _, err := w.tickets.List(ctx, w.acmeAdmin, q); !fieldError(err, field) {
			t.Errorf("%s: %v", field, err)
		}
	}

	counts, err := w.tickets.CountByStatus(ctx, w.acmeAdmin, TicketQuery{Category: "red"})
	if err != nil || counts[models.StatusInProgress] != 1 || counts[models.StatusOpen] != 0 {
		t.Errorf("recuento filtrado: %v, %v", counts, err)
	}
}
