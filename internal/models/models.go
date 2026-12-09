// Package models define las entidades del dominio.
package models

import "time"

// Role es el rol de un usuario en la plataforma.
type Role string

// Roles soportados.
const (
	RoleGlobalAdmin Role = "global_admin"
	RoleOrgAdmin    Role = "org_admin"
	RoleAgent       Role = "agent"
	RoleClient      Role = "client"
)

// Organization es un cliente corporativo de la plataforma.
type Organization struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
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
	CreatedAt      time.Time `json:"created_at"`
}

// Session representa un token de acceso emitido. Solo se conserva su resumen.
type Session struct {
	TokenHash []byte
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
}
