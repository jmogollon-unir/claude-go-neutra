package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ticketflow/internal/models"
)

// Tickets gestiona la persistencia de tickets.
type Tickets struct{ db *sql.DB }

// NewTickets crea el repositorio.
func NewTickets(db *sql.DB) *Tickets { return &Tickets{db: db} }

// TicketFilter selecciona tickets. Los campos vacíos no filtran y todos los
// presentes deben cumplirse.
type TicketFilter struct {
	// ScopeOrganizationID y ScopeCreatorID limitan lo que el usuario puede ver.
	// Van aparte de los filtros para que ninguno de estos pueda ampliarlos.
	ScopeOrganizationID *int64
	ScopeCreatorID      *int64

	Terms          []string // Cada término debe aparecer en el título o la descripción.
	Status         models.Status
	Priority       models.Priority
	Category       string
	Tag            string
	AssigneeID     *int64
	Unassigned     bool
	OrganizationID *int64
	CreatedFrom    *time.Time // Inclusive.
	CreatedBefore  *time.Time // Exclusivo.
}

const tagsExpression = `(SELECT group_concat(g.tag, ',' ORDER BY g.tag) FROM ticket_tags g WHERE g.ticket_id = t.id)`

// sortExpressions es la lista cerrada de ordenaciones. ORDER BY no admite
// parámetros, así que nunca se concatena texto del cliente.
var sortExpressions = map[string]string{
	"id":           `t.id`,
	"title":        `t.title_fold`,
	"description":  `t.description_fold`,
	"priority":     `CASE t.priority WHEN 'low' THEN 1 WHEN 'medium' THEN 2 WHEN 'high' THEN 3 ELSE 4 END`,
	"status":       `CASE t.status WHEN 'open' THEN 1 WHEN 'in_progress' THEN 2 WHEN 'on_hold' THEN 3 WHEN 'resolved' THEN 4 ELSE 5 END`,
	"category":     `t.category`,
	"tags":         tagsExpression,
	"organization": `o.name`,
	"creator":      `c.name COLLATE NOCASE`,
	"assignee":     `a.name COLLATE NOCASE`,
	"created_at":   `t.created_at`,
	"updated_at":   `t.updated_at`,
}

// SortFields devuelve los campos por los que se puede ordenar.
func SortFields() []string {
	return []string{"created_at", "updated_at", "id", "title", "description", "priority", "status",
		"category", "tags", "organization", "creator", "assignee"}
}

// IsSortField indica si se puede ordenar por name.
func IsSortField(name string) bool {
	_, ok := sortExpressions[name]
	return ok
}

var accents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u")

// fold normaliza texto para comparar sin distinguir mayúsculas ni tildes.
func fold(s string) string { return accents.Replace(strings.ToLower(s)) }

const ticketSelect = `SELECT t.id, t.organization_id, t.title, t.description, t.priority, t.status, t.category,
	` + tagsExpression + `, t.creator_id, c.name, t.assignee_id, a.name, t.created_at, t.updated_at, t.closed_at, o.name
	FROM tickets t
	JOIN organizations o ON o.id = t.organization_id
	JOIN users c ON c.id = t.creator_id
	LEFT JOIN users a ON a.id = t.assignee_id`

func scanTicket(row scanner) (models.Ticket, error) {
	var (
		t                models.Ticket
		tags, assignee   sql.NullString
		assigneeID       sql.Null[int64]
		created, updated int64
		closed           sql.Null[int64]
	)
	err := row.Scan(&t.ID, &t.OrganizationID, &t.Title, &t.Description, &t.Priority, &t.Status, &t.Category,
		&tags, &t.CreatorID, &t.CreatorName, &assigneeID, &assignee, &created, &updated,
		&closed, &t.OrganizationName)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Ticket{}, ErrNotFound
	}
	if err != nil {
		return models.Ticket{}, fmt.Errorf("leer ticket: %w", err)
	}
	t.Tags = []string{}
	if tags.Valid {
		t.Tags = strings.Split(tags.String, ",")
	}
	if assigneeID.Valid {
		t.AssigneeID, t.AssigneeName = &assigneeID.V, assignee.String
	}
	t.CreatedAt, t.UpdatedAt = fromMillis(created), fromMillis(updated)
	if closed.Valid {
		at := fromMillis(closed.V)
		t.ClosedAt = &at
	}
	return t, nil
}

func ticketByID(ctx context.Context, q querier, id int64) (models.Ticket, error) {
	return scanTicket(q.QueryRowContext(ctx, ticketSelect+` WHERE t.id = ?`, id))
}

// ByID busca un ticket sin aplicar visibilidad; es responsabilidad del servicio.
func (r *Tickets) ByID(ctx context.Context, id int64) (models.Ticket, error) {
	return ticketByID(ctx, r.db, id)
}

// nullMillis convierte una fecha opcional en su columna.
func nullMillis(t *time.Time) sql.Null[int64] {
	if t == nil {
		return sql.Null[int64]{}
	}
	return sql.Null[int64]{V: toMillis(*t), Valid: true}
}

// Monthly cuenta por organización y agente los tickets del filtro creados y
// cerrados en [from, before).
func (r *Tickets) Monthly(ctx context.Context, f TicketFilter, from, before time.Time) ([]models.MonthlyRow, error) {
	const opened = `(t.created_at >= ? AND t.created_at < ?)`
	const closed = `(t.closed_at IS NOT NULL AND t.closed_at >= ? AND t.closed_at < ?)`
	where, filterArgs := f.where()
	start, end := toMillis(from), toMillis(before)
	// Orden de los parámetros: dos sumas, el filtro y la condición de actividad.
	args := append([]any{start, end, start, end}, filterArgs...)
	args = append(args, start, end, start, end)
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.organization_id, o.name, t.assignee_id, a.name, SUM`+opened+`, SUM`+closed+`
		 FROM tickets t
		 JOIN organizations o ON o.id = t.organization_id
		 LEFT JOIN users a ON a.id = t.assignee_id`+where+` AND (`+opened+` OR `+closed+`)
		 GROUP BY t.organization_id, t.assignee_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("informe mensual: %w", err)
	}
	defer rows.Close()
	out := []models.MonthlyRow{}
	for rows.Next() {
		var (
			row     models.MonthlyRow
			agentID sql.Null[int64]
			agent   sql.NullString
		)
		if err := rows.Scan(&row.OrganizationID, &row.OrganizationName, &agentID, &agent,
			&row.Opened, &row.Closed); err != nil {
			return nil, fmt.Errorf("informe mensual: %w", err)
		}
		if agentID.Valid {
			row.AgentID, row.AgentName = &agentID.V, agent.String
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// where construye la condición. Solo concatena fragmentos constantes.
func (f TicketFilter) where() (string, []any) {
	clauses := []string{"1 = 1"}
	var args []any
	add := func(clause string, values ...any) {
		clauses = append(clauses, clause)
		args = append(args, values...)
	}
	if f.ScopeOrganizationID != nil {
		add("t.organization_id = ?", *f.ScopeOrganizationID)
	}
	if f.ScopeCreatorID != nil {
		add("t.creator_id = ?", *f.ScopeCreatorID)
	}
	for _, term := range f.Terms {
		term = fold(term)
		add("(instr(t.title_fold, ?) > 0 OR instr(t.description_fold, ?) > 0)", term, term)
	}
	if f.Status != "" {
		add("t.status = ?", f.Status)
	}
	if f.Priority != "" {
		add("t.priority = ?", f.Priority)
	}
	if f.Category != "" {
		add("t.category = ?", f.Category)
	}
	if f.Tag != "" {
		add("EXISTS (SELECT 1 FROM ticket_tags f WHERE f.ticket_id = t.id AND f.tag = ?)", f.Tag)
	}
	if f.AssigneeID != nil {
		add("t.assignee_id = ?", *f.AssigneeID)
	}
	if f.Unassigned {
		add("t.assignee_id IS NULL")
	}
	if f.OrganizationID != nil {
		add("t.organization_id = ?", *f.OrganizationID)
	}
	if f.CreatedFrom != nil {
		add("t.created_at >= ?", toMillis(*f.CreatedFrom))
	}
	if f.CreatedBefore != nil {
		add("t.created_at < ?", toMillis(*f.CreatedBefore))
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// List devuelve una página de tickets y el total que cumple el filtro.
func (r *Tickets) List(ctx context.Context, f TicketFilter, sortBy string, desc bool,
	limit, offset int) ([]models.Ticket, int, error) {
	expression, ok := sortExpressions[sortBy]
	if !ok {
		return nil, 0, fmt.Errorf("campo de ordenación desconocido %q", sortBy)
	}
	direction := "ASC"
	if desc {
		direction = "DESC"
	}
	where, args := f.where()
	tickets := []models.Ticket{}
	total := 0
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tickets t`+where, args...).Scan(&total); err != nil {
			return fmt.Errorf("contar tickets: %w", err)
		}
		// El identificador desempata para que la paginación sea estable.
		rows, err := tx.QueryContext(ctx, ticketSelect+where+
			" ORDER BY "+expression+" "+direction+" NULLS LAST, t.id "+direction+" LIMIT ? OFFSET ?",
			append(args, limit, offset)...)
		if err != nil {
			return fmt.Errorf("listar tickets: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTicket(rows)
			if err != nil {
				return err
			}
			tickets = append(tickets, t)
		}
		return rows.Err()
	})
	return tickets, total, err
}

// CountByStatus cuenta los tickets del filtro agrupados por estado.
func (r *Tickets) CountByStatus(ctx context.Context, f TicketFilter) (map[models.Status]int, error) {
	where, args := f.where()
	rows, err := r.db.QueryContext(ctx, `SELECT t.status, count(*) FROM tickets t`+where+` GROUP BY t.status`, args...)
	if err != nil {
		return nil, fmt.Errorf("contar por estado: %w", err)
	}
	defer rows.Close()
	counts := make(map[models.Status]int, len(models.Statuses))
	for _, s := range models.Statuses {
		counts[s] = 0
	}
	for rows.Next() {
		var (
			s models.Status
			n int
		)
		if err := rows.Scan(&s, &n); err != nil {
			return nil, fmt.Errorf("contar por estado: %w", err)
		}
		counts[s] = n
	}
	return counts, rows.Err()
}

func insertTicket(ctx context.Context, q querier, t *models.Ticket) error {
	res, err := q.ExecContext(ctx,
		`INSERT INTO tickets (organization_id, title, description, title_fold, description_fold, priority,
		     status, category, creator_id, assignee_id, created_at, updated_at, closed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.OrganizationID, t.Title, t.Description, fold(t.Title), fold(t.Description), t.Priority,
		t.Status, t.Category, t.CreatorID, t.AssigneeID, toMillis(t.CreatedAt), toMillis(t.UpdatedAt),
		nullMillis(t.ClosedAt))
	if err != nil {
		return fmt.Errorf("crear ticket: %w", err)
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("crear ticket: %w", err)
	}
	return insertTags(ctx, q, t.ID, t.Tags)
}

func insertTags(ctx context.Context, q querier, ticketID int64, tags []string) error {
	for _, tag := range tags {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO ticket_tags (ticket_id, tag) VALUES (?, ?)`, ticketID, tag); err != nil {
			return fmt.Errorf("guardar etiqueta: %w", err)
		}
	}
	return nil
}

// Import inserta un ticket sin comprobar permisos. Solo para las fixtures.
func (r *Tickets) Import(ctx context.Context, t *models.Ticket) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error { return insertTicket(ctx, tx, t) })
}

// currentActor relee al usuario dentro de la transacción que va a escribir, para
// decidir con su rol y estado actuales.
func currentActor(ctx context.Context, q querier, id int64) (models.User, error) {
	u, err := scanUser(q.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.id = ? AND `+canSignIn, id))
	if errors.Is(err, ErrNotFound) {
		return models.User{}, ErrForbidden
	}
	return u, err
}

// Create inserta un ticket. build recibe al actor, aplica las reglas y devuelve
// el ticket a guardar.
func (r *Tickets) Create(ctx context.Context, actorID int64,
	build func(actor models.User) (models.Ticket, error)) (models.Ticket, error) {
	var created models.Ticket
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		actor, err := currentActor(ctx, tx, actorID)
		if err != nil {
			return err
		}
		t, err := build(actor)
		if err != nil {
			return err
		}
		if err := requireActiveOrganization(ctx, tx, t.OrganizationID); err != nil {
			return err
		}
		if err := insertTicket(ctx, tx, &t); err != nil {
			return err
		}
		created, err = ticketByID(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		return auditTicket(ctx, tx, actor.ID, created, models.ActionTicketCreate, created.CreatedAt,
			snapshot(created))
	})
	return created, err
}

func auditTicket(ctx context.Context, q querier, actorID int64, t models.Ticket, action models.Action,
	at time.Time, data map[string]any) error {
	return insertAudit(ctx, q, models.AuditRecord{At: at, ActorID: &actorID, OrganizationID: &t.OrganizationID,
		Action: action, EntityType: models.EntityTicket, EntityID: t.ID, Data: data})
}

// snapshot resume un ticket completo, para su alta y su borrado.
func snapshot(t models.Ticket) map[string]any {
	return map[string]any{"title": t.Title, "description": t.Description, "priority": t.Priority,
		"status": t.Status, "category": t.Category, "tags": t.Tags, "assignee_id": t.AssigneeID,
		"creator_id": t.CreatorID}
}

// auditUpdate registra por separado los cambios de contenido, estado y agente.
func auditUpdate(ctx context.Context, q querier, actorID int64, prev, t models.Ticket) error {
	if changes := t.ContentChanges(prev); len(changes) > 0 {
		if err := auditTicket(ctx, q, actorID, t, models.ActionTicketUpdate, t.UpdatedAt, changes); err != nil {
			return err
		}
	}
	if prev.Status != t.Status {
		if err := auditTicket(ctx, q, actorID, t, models.ActionTicketStatus, t.UpdatedAt,
			map[string]any{"status": models.Change{From: prev.Status, To: t.Status}}); err != nil {
			return err
		}
	}
	if !sameID(prev.AssigneeID, t.AssigneeID) {
		return auditTicket(ctx, q, actorID, t, models.ActionTicketAssign, t.UpdatedAt,
			map[string]any{"assignee_id": models.Change{From: prev.AssigneeID, To: t.AssigneeID}})
	}
	return nil
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// UserLookup busca un usuario dentro de la transacción en curso.
type UserLookup func(id int64) (models.User, error)

// Update modifica un ticket. change recibe al actor y el estado actual, aplica
// las reglas y modifica el ticket; notify decide a quién avisar. Devuelve las
// notificaciones guardadas, pendientes de enviar.
func (r *Tickets) Update(ctx context.Context, actorID, id int64,
	change func(actor models.User, t *models.Ticket, user UserLookup) error,
	notify func(actor models.User, prev, updated models.Ticket) []models.Notification,
) (models.Ticket, []models.Notification, error) {
	var (
		updated models.Ticket
		pending []models.Notification
	)
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		actor, err := currentActor(ctx, tx, actorID)
		if err != nil {
			return err
		}
		t, err := ticketByID(ctx, tx, id)
		if err != nil {
			return err
		}
		lookup := func(userID int64) (models.User, error) {
			return scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = ?`, userID))
		}
		prev := t
		prev.Tags = slices.Clone(t.Tags)
		if err := change(actor, &t, lookup); err != nil {
			return err
		}
		if err := requireActiveOrganization(ctx, tx, t.OrganizationID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tickets SET title = ?, description = ?, title_fold = ?, description_fold = ?,
			     priority = ?, status = ?, category = ?, assignee_id = ?, updated_at = ?, closed_at = ? WHERE id = ?`,
			t.Title, t.Description, fold(t.Title), fold(t.Description),
			t.Priority, t.Status, t.Category, t.AssigneeID, toMillis(t.UpdatedAt),
			nullMillis(t.ClosedAt), id); err != nil {
			return fmt.Errorf("actualizar ticket: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM ticket_tags WHERE ticket_id = ?`, id); err != nil {
			return fmt.Errorf("actualizar etiquetas: %w", err)
		}
		if err := insertTags(ctx, tx, id, t.Tags); err != nil {
			return err
		}
		updated, err = ticketByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := auditUpdate(ctx, tx, actor.ID, prev, updated); err != nil {
			return err
		}
		for _, n := range notify(actor, prev, updated) {
			recipient, err := lookup(*n.UserID)
			if err != nil {
				return err
			}
			if !recipient.CanSeeTicket(updated) {
				continue
			}
			wanted, err := insertForUser(ctx, tx, &n)
			if err != nil {
				return err
			}
			if wanted {
				pending = append(pending, n)
			}
		}
		return nil
	})
	if err != nil {
		return models.Ticket{}, nil, err
	}
	return updated, pending, nil
}

// Delete elimina un ticket si authorize lo permite.
func (r *Tickets) Delete(ctx context.Context, actorID, id int64, now time.Time,
	authorize func(actor models.User, t models.Ticket) error) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		actor, err := currentActor(ctx, tx, actorID)
		if err != nil {
			return err
		}
		t, err := ticketByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := authorize(actor, t); err != nil {
			return err
		}
		if err := requireActiveOrganization(ctx, tx, t.OrganizationID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tickets WHERE id = ?`, id); err != nil {
			return fmt.Errorf("eliminar ticket: %w", err)
		}
		return auditTicket(ctx, tx, actor.ID, t, models.ActionTicketDelete, now, snapshot(t))
	})
}
