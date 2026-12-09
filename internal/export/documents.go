package export

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ticketflow/internal/models"
)

const stamp = "02/01/2006 15:04"

func columns(titles ...string) []Column {
	out := make([]Column, len(titles))
	for i, t := range titles {
		out[i] = Column{Title: t}
	}
	return out
}

// Tickets construye la exportación de una lista de tickets: el CSV con todos los
// datos y el PDF con el resumen.
func Tickets(tickets []models.Ticket, now time.Time) Document {
	generated := fmt.Sprintf("Generado el %s UTC · %d tickets", now.UTC().Format(stamp), len(tickets))
	data := Table{Columns: columns("Número", "Organización", "Título", "Descripción", "Prioridad", "Estado",
		"Categoría", "Etiquetas", "Creador", "Agente", "Creado (UTC)", "Actualizado (UTC)", "Cerrado (UTC)")}
	summary := Table{
		Title:    "Resumen de tickets",
		Subtitle: generated,
		Columns: []Column{
			{Title: "N.º", Width: 15, Right: true}, {Title: "Título", Width: 105},
			{Title: "Estado", Width: 25}, {Title: "Prioridad", Width: 20}, {Title: "Fecha", Width: 25},
		},
	}
	for _, t := range tickets {
		id := strconv.FormatInt(t.ID, 10)
		closed := ""
		if t.ClosedAt != nil {
			closed = t.ClosedAt.UTC().Format(time.RFC3339)
		}
		data.Rows = append(data.Rows, []string{id, t.OrganizationName, t.Title, t.Description,
			t.Priority.Label(), t.Status.Label(), t.Category, strings.Join(t.Tags, ", "), t.CreatorName,
			t.AssigneeName, t.CreatedAt.UTC().Format(time.RFC3339), t.UpdatedAt.UTC().Format(time.RFC3339), closed})
		summary.Rows = append(summary.Rows, []string{id, t.Title, t.Status.Label(), t.Priority.Label(),
			t.CreatedAt.UTC().Format("02/01/2006")})
	}
	return Document{Name: "tickets", CSV: data, PDF: summary}
}

// Monthly construye la exportación del resumen mensual.
func Monthly(r models.MonthlyReport, now time.Time) Document {
	data := Table{Columns: columns("Mes", "Organización", "Agente", "Abiertos", "Cerrados")}
	summary := Table{
		Title:    "Resumen mensual " + r.Month,
		Subtitle: "Tickets creados y cerrados por agente (UTC). Generado el " + now.UTC().Format(stamp),
		Columns: []Column{
			{Title: "Organización", Width: 60}, {Title: "Agente", Width: 80},
			{Title: "Abiertos", Width: 25, Right: true}, {Title: "Cerrados", Width: 25, Right: true},
		},
	}
	for _, row := range r.Rows {
		agent := row.AgentName
		if row.AgentID == nil {
			agent = "Sin asignar"
		}
		opened, closed := strconv.Itoa(row.Opened), strconv.Itoa(row.Closed)
		data.Rows = append(data.Rows, []string{r.Month, row.OrganizationName, agent, opened, closed})
		summary.Rows = append(summary.Rows, []string{row.OrganizationName, agent, opened, closed})
	}
	if len(r.Rows) > 0 {
		summary.Rows = append(summary.Rows,
			[]string{"Total", "", strconv.Itoa(r.TotalOpened), strconv.Itoa(r.TotalClosed)})
	}
	return Document{Name: "resumen-" + r.Month, CSV: data, PDF: summary}
}
