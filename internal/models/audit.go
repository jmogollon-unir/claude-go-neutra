package models

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

// Action identifica una acción auditada.
type Action string

// Acciones auditadas.
const (
	ActionRegister               Action = "auth.register"
	ActionLogin                  Action = "auth.login"
	ActionLoginFailed            Action = "auth.login_failed"
	ActionLogout                 Action = "auth.logout"
	ActionPasswordResetRequested Action = "auth.password_reset_requested"
	ActionPasswordReset          Action = "auth.password_reset"
	ActionOrganizationCreate     Action = "organization.create"
	ActionOrganizationDeactivate Action = "organization.deactivate"
	ActionUserInvite             Action = "user.invite"
	ActionInvitationAccepted     Action = "user.invitation_accepted"
	ActionRoleChange             Action = "user.role_change"
	ActionUserDeactivate         Action = "user.deactivate"
	ActionUserReactivate         Action = "user.reactivate"
	ActionTicketCreate           Action = "ticket.create"
	ActionTicketUpdate           Action = "ticket.update"
	ActionTicketStatus           Action = "ticket.status_change"
	ActionTicketAssign           Action = "ticket.assign"
	ActionTicketDelete           Action = "ticket.delete"
	ActionExportTickets          Action = "export.tickets"
	ActionExportMonthly          Action = "export.monthly_report"
)

// Actions enumera las acciones auditadas.
var Actions = []Action{ActionRegister, ActionLogin, ActionLoginFailed, ActionLogout,
	ActionPasswordResetRequested, ActionPasswordReset, ActionOrganizationCreate, ActionOrganizationDeactivate,
	ActionUserInvite, ActionInvitationAccepted, ActionRoleChange, ActionUserDeactivate, ActionUserReactivate,
	ActionTicketCreate, ActionTicketUpdate, ActionTicketStatus, ActionTicketAssign, ActionTicketDelete,
	ActionExportTickets, ActionExportMonthly}

var actionLabels = map[Action]string{
	ActionRegister: "Registro", ActionLogin: "Inicio de sesión", ActionLoginFailed: "Inicio de sesión fallido",
	ActionLogout: "Cierre de sesión", ActionPasswordResetRequested: "Recuperación solicitada",
	ActionPasswordReset: "Contraseña restablecida", ActionOrganizationCreate: "Organización creada",
	ActionOrganizationDeactivate: "Organización desactivada", ActionUserInvite: "Usuario invitado",
	ActionInvitationAccepted: "Invitación aceptada", ActionRoleChange: "Cambio de rol",
	ActionUserDeactivate: "Usuario desactivado", ActionUserReactivate: "Usuario reactivado",
	ActionTicketCreate: "Ticket creado", ActionTicketUpdate: "Ticket editado",
	ActionTicketStatus: "Cambio de estado", ActionTicketAssign: "Asignación",
	ActionTicketDelete: "Ticket eliminado", ActionExportTickets: "Exportación de tickets",
	ActionExportMonthly: "Exportación del resumen mensual",
}

// Valid indica si la acción existe.
func (a Action) Valid() bool { return slices.Contains(Actions, a) }

// Label devuelve el nombre visible.
func (a Action) Label() string {
	if label, ok := actionLabels[a]; ok {
		return label
	}
	return string(a)
}

// Tipos de entidad afectada.
const (
	EntityUser         = "user"
	EntityOrganization = "organization"
	EntityTicket       = "ticket"
)

// AuditRecord es una acción por registrar. Data nunca debe contener secretos.
type AuditRecord struct {
	At             time.Time
	ActorID        *int64 // nil si la acción es anónima.
	OrganizationID *int64 // Determina qué administrador de organización la ve.
	Action         Action
	EntityType     string
	EntityID       int64 // 0 si no hay entidad concreta.
	Data           map[string]any
}

// AuditEntry es una acción registrada.
type AuditEntry struct {
	ID             int64           `json:"id"`
	At             time.Time       `json:"at"`
	ActorID        *int64          `json:"user_id"`
	ActorEmail     string          `json:"user_email"`
	OrganizationID *int64          `json:"organization_id"`
	Action         Action          `json:"action"`
	EntityType     string          `json:"entity_type"`
	EntityID       *int64          `json:"entity_id"`
	Data           json.RawMessage `json:"data"`
	RequestID      string          `json:"request_id"`
}

// Change es el valor anterior y el nuevo de un campo.
type Change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// ContentChanges devuelve los campos editables que difieren de prev. El estado y
// la asignación se auditan aparte.
func (t Ticket) ContentChanges(prev Ticket) map[string]any {
	changes := map[string]any{}
	add := func(field string, from, to string) {
		if from != to {
			changes[field] = Change{from, to}
		}
	}
	add("title", prev.Title, t.Title)
	add("description", prev.Description, t.Description)
	add("priority", string(prev.Priority), string(t.Priority))
	add("category", prev.Category, t.Category)
	if !slices.Equal(prev.Tags, t.Tags) {
		changes["tags"] = Change{prev.Tags, t.Tags}
	}
	return changes
}

// NotificationType clasifica una notificación.
type NotificationType string

// Tipos de notificación.
const (
	NotificationAssigned NotificationType = "ticket_assigned"
	NotificationStatus   NotificationType = "ticket_status"
	NotificationInvited  NotificationType = "invitation"
)

// Notification es un aviso enviado por correo a una persona.
type Notification struct {
	ID     int64            `json:"id"`
	UserID *int64           `json:"-"`
	Email  string           `json:"-"`
	Type   NotificationType `json:"type"`
	// TicketID puede referirse a un ticket ya eliminado.
	TicketID  *int64    `json:"ticket_id"`
	Subject   string    `json:"subject"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
	// Delivered indica si el correo se entregó al servicio de envío.
	Delivered bool `json:"delivered"`
}

type requestIDKey struct{}

// WithRequestID asocia a ctx el identificador de la petición, para relacionar
// los registros de auditoría con los logs.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID devuelve el identificador de la petición, o "" si no lo hay.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
