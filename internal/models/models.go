// Package models define las entidades del dominio.
package models

import (
	"slices"
	"time"
)

// Role es el rol de un usuario en la plataforma.
type Role string

// Roles soportados.
const (
	RoleGlobalAdmin Role = "global_admin"
	RoleOrgAdmin    Role = "org_admin"
	RoleAgent       Role = "agent"
	RoleClient      Role = "client"
)

// OrganizationRoles son los roles que puede tener un miembro de una organización.
var OrganizationRoles = []Role{RoleOrgAdmin, RoleAgent, RoleClient}

// InOrganization indica si el rol se puede asignar dentro de una organización.
func (r Role) InOrganization() bool { return slices.Contains(OrganizationRoles, r) }

// Label devuelve el nombre visible del rol.
func (r Role) Label() string {
	switch r {
	case RoleGlobalAdmin:
		return "Administrador global"
	case RoleOrgAdmin:
		return "Administrador de organización"
	case RoleAgent:
		return "Agente de soporte"
	case RoleClient:
		return "Cliente"
	default:
		return string(r)
	}
}

// Organization es un cliente corporativo de la plataforma.
type Organization struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

// User es una persona con acceso a la plataforma. OrganizationID es nil para
// el administrador global y para clientes aún no asignados a una organización.
type User struct {
	ID             int64     `json:"id"`
	OrganizationID *int64    `json:"organization_id"`
	Email          string    `json:"email"`
	Name           string    `json:"name"`
	PasswordHash   string    `json:"-"`
	Role           Role      `json:"role"`
	Active         bool      `json:"active"`
	CreatedAt      time.Time `json:"created_at"`
}

// CanManageOrganizations indica si puede crear y desactivar organizaciones.
func (u User) CanManageOrganizations() bool { return u.Role == RoleGlobalAdmin }

// CanManageUsers indica si puede gestionar usuarios en alguna organización.
func (u User) CanManageUsers() bool { return u.Role == RoleGlobalAdmin || u.Role == RoleOrgAdmin }

// CanManageUsersOf indica si puede gestionar los usuarios de la organización.
func (u User) CanManageUsersOf(organizationID int64) bool {
	if u.Role == RoleGlobalAdmin {
		return true
	}
	return u.Role == RoleOrgAdmin && u.OrganizationID != nil && *u.OrganizationID == organizationID
}

// Invitation es una invitación pendiente a unirse a una organización.
type Invitation struct {
	OrganizationID   int64     `json:"organization_id"`
	OrganizationName string    `json:"-"`
	Email            string    `json:"email"`
	Role             Role      `json:"role"`
	TokenHash        []byte    `json:"-"`
	InvitedBy        int64     `json:"-"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// Session representa un token de acceso emitido. Solo se conserva su resumen.
type Session struct {
	TokenHash []byte
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
}
