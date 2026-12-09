package services

import (
	"context"
	"slices"
	"testing"
	"time"

	"ticketflow/internal/models"
)

func TestExportFollowsListRules(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	mine := w.open(t, w.acmeClient, NewTicket{Title: "alfa", Category: "red"})
	internal := w.open(t, w.acmeAgent, NewTicket{Title: "beta", Category: "red"})
	w.open(t, w.other, NewTicket{Title: "gamma", Category: "red"})

	for _, c := range []struct {
		actor models.User
		q     TicketQuery
		want  []int64
	}{
		{w.acmeClient, TicketQuery{}, []int64{mine.ID}},
		{w.acmeAgent, TicketQuery{Sort: "title", Dir: "asc"}, []int64{mine.ID, internal.ID}},
		{w.acmeAgent, TicketQuery{Text: "beta", Category: "red"}, []int64{internal.ID}},
		{w.acmeAgent, TicketQuery{OrganizationID: &w.globex}, []int64{}},
		{w.register(t), TicketQuery{}, []int64{}},
	} {
		got, err := w.tickets.Export(ctx, c.actor, c.q)
		if err != nil || !slices.Equal(ids(got), c.want) {
			t.Errorf("%s %+v: %v, %v; want %v", c.actor.Email, c.q, ids(got), err, c.want)
		}
	}
	if _, err := w.tickets.Export(ctx, w.root, TicketQuery{Sort: "nada"}); !fieldError(err, "sort") {
		t.Errorf("sort: %v", err)
	}
	w.tickets.maxExport = 2
	if got, err := w.tickets.Export(ctx, w.root, TicketQuery{}); !fieldError(err, "filters") {
		t.Errorf("límite superado: %v, %v", ids(got), err)
	}
	if got, err := w.tickets.Export(ctx, w.acmeAgent, TicketQuery{}); err != nil || len(got) != 2 {
		t.Errorf("justo en el límite: %v, %v", ids(got), err)
	}
}

func TestClosedAtFollowsStatus(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	ticket := w.open(t, w.acmeClient, NewTicket{Title: "T"})
	set := func(status models.Status) models.Ticket {
		t.Helper()
		w.clock.t = w.clock.t.Add(time.Hour)
		got, err := w.tickets.Update(ctx, w.acmeAgent, ticket.ID, TicketChanges{Status: &status})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := set(models.StatusResolved); got.ClosedAt != nil {
		t.Fatalf("resuelto no es cerrado: %v", got.ClosedAt)
	}
	closed := set(models.StatusClosed)
	if closed.ClosedAt == nil || !closed.ClosedAt.Equal(w.clock.t) {
		t.Fatalf("closed_at: %v", closed.ClosedAt)
	}
	if again := set(models.StatusClosed); !again.ClosedAt.Equal(*closed.ClosedAt) {
		t.Fatalf("cerrar de nuevo no cambia la fecha: %v", again.ClosedAt)
	}
	if got := set(models.StatusOpen); got.ClosedAt != nil {
		t.Fatalf("al reabrir se borra: %v", got.ClosedAt)
	}
}

func TestMonthlyReport(t *testing.T) {
	w := newTicketWorld(t)
	ctx := context.Background()
	at := func(month time.Month, day int) { w.clock.t = time.Date(2026, month, day, 12, 0, 0, 0, time.UTC) }
	change := func(id int64, c TicketChanges) {
		t.Helper()
		if _, err := w.tickets.Update(ctx, w.root, id, c); err != nil {
			t.Fatal(err)
		}
	}
	mine := TicketChanges{Assignee: &Assignment{ID: &w.acmeAgent.ID}}

	at(time.October, 31)
	old := w.open(t, w.acmeClient, NewTicket{Title: "de octubre"})
	change(old.ID, mine)
	at(time.November, 1)
	assigned := w.open(t, w.acmeClient, NewTicket{Title: "asignado"})
	change(assigned.ID, mine)
	w.open(t, w.acmeAgent, NewTicket{Title: "libre"})
	w.open(t, w.other, NewTicket{Title: "globex"})
	at(time.November, 30)
	change(old.ID, TicketChanges{Status: ptr(models.StatusClosed)})
	at(time.December, 1)
	change(assigned.ID, TicketChanges{Status: ptr(models.StatusClosed)})

	november := time.Date(2026, time.November, 15, 0, 0, 0, 0, time.UTC)
	type line struct {
		org, agent     string
		opened, closed int
	}
	lines := func(actor models.User, month time.Time, org *int64) []line {
		t.Helper()
		report, err := w.tickets.Monthly(ctx, actor, month, org)
		if err != nil {
			t.Fatal(err)
		}
		out := []line{}
		var opened, closed int
		for _, r := range report.Rows {
			out = append(out, line{r.OrganizationName, r.AgentName, r.Opened, r.Closed})
			opened, closed = opened+r.Opened, closed+r.Closed
		}
		if opened != report.TotalOpened || closed != report.TotalClosed {
			t.Errorf("totales incoherentes: %+v", report)
		}
		return out
	}
	agent := w.acmeAgent.Name
	for name, c := range map[string]struct{ got, want []line }{
		"agente":   {lines(w.acmeAgent, november, nil), []line{{"Acme", agent, 1, 1}, {"Acme", "", 1, 0}}},
		"global":   {lines(w.root, november, nil), []line{{"Acme", agent, 1, 1}, {"Acme", "", 1, 0}, {"Globex", "", 1, 0}}},
		"filtrado": {lines(w.root, november, &w.globex), []line{{"Globex", "", 1, 0}}},
		"cliente":  {lines(w.acmeClient, november, nil), []line{{"Acme", agent, 1, 1}}},
		"ajena":    {lines(w.acmeAdmin, november, &w.globex), []line{}},
		// El mes actual (diciembre) por defecto.
		"actual":         {lines(w.acmeAdmin, time.Time{}, nil), []line{{"Acme", agent, 0, 1}}},
		"sin actividad":  {lines(w.acmeAdmin, november.AddDate(1, 0, 0), nil), []line{{"Acme", agent, 0, 0}}},
		"cliente vacío":  {lines(w.acmeClient, november.AddDate(1, 0, 0), nil), []line{}},
		"sin pertenecer": {lines(w.register(t), november, nil), []line{}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: got %v, want %v", name, c.got, c.want)
		}
	}
}
