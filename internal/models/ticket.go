package models

import (
	"slices"
	"time"
)

// Priority es la urgencia de un ticket.
type Priority string

// Prioridades, de menor a mayor.
const (
	PriorityLow    Priority = "low"
	PriorityMedium Priority = "medium"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"
)

// Priorities enumera las prioridades en orden.
var Priorities = []Priority{PriorityLow, PriorityMedium, PriorityHigh, PriorityUrgent}

// Valid indica si la prioridad existe.
func (p Priority) Valid() bool { return slices.Contains(Priorities, p) }

// Label devuelve el nombre visible.
func (p Priority) Label() string {
	switch p {
	case PriorityLow:
		return "Baja"
	case PriorityMedium:
		return "Media"
	case PriorityHigh:
		return "Alta"
	case PriorityUrgent:
		return "Urgente"
	default:
		return string(p)
	}
}

// Status es el estado de un ticket.
type Status string

// Estados de un ticket.
const (
	StatusOpen       Status = "open"
	StatusInProgress Status = "in_progress"
	StatusOnHold     Status = "on_hold"
	StatusResolved   Status = "resolved"
	StatusClosed     Status = "closed"
)

// Statuses enumera los estados en el orden del flujo de trabajo.
var Statuses = []Status{StatusOpen, StatusInProgress, StatusOnHold, StatusResolved, StatusClosed}

// Valid indica si el estado existe.
func (s Status) Valid() bool { return slices.Contains(Statuses, s) }

// Label devuelve el nombre visible.
func (s Status) Label() string {
	switch s {
	case StatusOpen:
		return "Abierto"
	case StatusInProgress:
		return "En progreso"
	case StatusOnHold:
		return "En espera"
	case StatusResolved:
		return "Resuelto"
	case StatusClosed:
		return "Cerrado"
	default:
		return string(s)
	}
}

// Ticket es una incidencia de soporte de una organización.
type Ticket struct {
	ID             int64 `json:"id"`
	OrganizationID int64 `json:"organization_id"`
	// OrganizationName solo se rellena al leer.
	OrganizationName string    `json:"organization_name"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	Priority         Priority  `json:"priority"`
	Status           Status    `json:"status"`
	Category         string    `json:"category"`
	Tags             []string  `json:"tags"`
	CreatorID        int64     `json:"creator_id"`
	CreatorName      string    `json:"creator_name"`
	AssigneeID       *int64    `json:"assignee_id"`
	AssigneeName     string    `json:"assignee_name,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	// ClosedAt solo tiene valor mientras el estado es cerrado.
	ClosedAt *time.Time `json:"closed_at"`
}

// MonthlyRow resume la actividad de un agente en un mes.
type MonthlyRow struct {
	OrganizationID   int64  `json:"organization_id"`
	OrganizationName string `json:"organization_name"`
	// AgentID es nil en la fila de tickets sin asignar.
	AgentID   *int64 `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Opened    int    `json:"opened"`
	Closed    int    `json:"closed"`
}

// MonthlyReport es el resumen mensual de tickets abiertos y cerrados por agente.
type MonthlyReport struct {
	Month       string       `json:"month"` // AAAA-MM, en UTC.
	Rows        []MonthlyRow `json:"rows"`
	TotalOpened int          `json:"total_opened"`
	TotalClosed int          `json:"total_closed"`
}

// IsStaff indica si el usuario atiende tickets (no es un cliente).
func (u User) IsStaff() bool {
	return u.Role == RoleGlobalAdmin || u.Role == RoleOrgAdmin || u.Role == RoleAgent
}

// BelongsTo indica si el usuario es miembro de la organización.
func (u User) BelongsTo(organizationID int64) bool {
	return u.OrganizationID != nil && *u.OrganizationID == organizationID
}

// CanSeeTicket aplica la visibilidad: el administrador global ve todo, el
// personal los tickets de su organización y el cliente solo los que creó.
func (u User) CanSeeTicket(t Ticket) bool {
	switch {
	case u.Role == RoleGlobalAdmin:
		return true
	case !u.BelongsTo(t.OrganizationID):
		return false
	case u.IsStaff():
		return true
	default:
		return t.CreatorID == u.ID
	}
}
