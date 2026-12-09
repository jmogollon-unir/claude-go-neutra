package services

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"ticketflow/internal/models"
)

// MaxExportRows limita el tamaño de una exportación, que se genera en memoria.
const MaxExportRows = 5000

// Export devuelve todos los tickets visibles que cumplen los criterios, con las
// mismas reglas que List pero sin paginar.
func (s *Tickets) Export(ctx context.Context, actor models.User, q TicketQuery) ([]models.Ticket, error) {
	fields := map[string]string{}
	q.normalizeSort(fields)
	if err := asError(fields); err != nil {
		return nil, err
	}
	filter, visible, err := q.filter(actor)
	if err != nil || !visible {
		return []models.Ticket{}, err
	}
	tickets, total, err := s.repo.List(ctx, filter, q.Sort, q.Dir == "desc", s.maxExport, 0)
	if err != nil {
		return nil, err
	}
	// Mejor rechazar que entregar un archivo incompleto sin avisar.
	if total > s.maxExport {
		return nil, &ValidationError{Fields: map[string]string{"filters": fmt.Sprintf(
			"Hay %d tickets y se pueden exportar %d como máximo. Acota los filtros.", total, s.maxExport)}}
	}
	return tickets, nil
}

// Monthly resume por agente los tickets creados y cerrados en el mes de month
// (en UTC; el valor cero equivale al mes actual). El personal ve todos los
// agentes activos de su ámbito; el cliente, solo la actividad de sus tickets.
func (s *Tickets) Monthly(ctx context.Context, actor models.User, month time.Time,
	organizationID *int64) (models.MonthlyReport, error) {
	if month.IsZero() {
		month = s.now()
	}
	month = month.UTC()
	from := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	report := models.MonthlyReport{Month: from.Format("2006-01"), Rows: []models.MonthlyRow{}}

	filter, visible, err := TicketQuery{OrganizationID: organizationID}.filter(actor)
	if err != nil || !visible {
		return report, err
	}
	// Pedir una organización ajena devuelve un informe vacío, igual que el listado.
	scope := filter.ScopeOrganizationID
	if scope != nil && organizationID != nil && *scope != *organizationID {
		return report, nil
	}
	rows, err := s.repo.Monthly(ctx, filter, from, from.AddDate(0, 1, 0))
	if err != nil {
		return report, err
	}
	if actor.IsStaff() {
		agentsOf := scope
		if agentsOf == nil {
			agentsOf = organizationID
		}
		agents, err := s.users.ActiveAgents(ctx, agentsOf)
		if err != nil {
			return report, err
		}
		for _, agent := range agents {
			if !slices.ContainsFunc(rows, func(r models.MonthlyRow) bool {
				return r.AgentID != nil && *r.AgentID == *agent.AgentID && r.OrganizationID == agent.OrganizationID
			}) {
				rows = append(rows, agent)
			}
		}
	}
	// Por organización y agente, con los tickets sin asignar al final.
	unassigned := func(r models.MonthlyRow) int {
		if r.AgentID == nil {
			return 1
		}
		return 0
	}
	slices.SortFunc(rows, func(a, b models.MonthlyRow) int {
		return cmp.Or(
			cmp.Compare(a.OrganizationName, b.OrganizationName),
			cmp.Compare(unassigned(a), unassigned(b)),
			cmp.Compare(a.AgentName, b.AgentName),
		)
	})
	for _, r := range rows {
		report.TotalOpened += r.Opened
		report.TotalClosed += r.Closed
	}
	report.Rows = append(report.Rows, rows...)
	return report, nil
}
