// Package fixtures carga los datos de prueba desde archivos JSON.
package fixtures

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
	"ticketflow/internal/services"
)

type userFixture struct {
	Email          string      `json:"email"`
	Name           string      `json:"name"`
	Password       string      `json:"password"`
	Role           models.Role `json:"role"`
	OrganizationID *int64      `json:"organization_id"`
}

type ticketFixture struct {
	OrganizationID int64           `json:"organization_id"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	Priority       models.Priority `json:"priority"`
	Status         models.Status   `json:"status"`
	Category       string          `json:"category"`
	Tags           []string        `json:"tags"`
	Creator        string          `json:"creator"`  // Correo.
	Assignee       *string         `json:"assignee"` // Correo.
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// Loader inserta las fixtures en la base de datos.
type Loader struct {
	Organizations *repositories.Organizations
	Users         *repositories.Users
	Tickets       *repositories.Tickets
	Hasher        services.PasswordHasher
}

// Load lee organizations.json, users.json y tickets.json de dir.
func (l Loader) Load(ctx context.Context, dir string) error {
	var orgs []models.Organization
	if err := readJSON(filepath.Join(dir, "organizations.json"), &orgs); err != nil {
		return err
	}
	var users []userFixture
	if err := readJSON(filepath.Join(dir, "users.json"), &users); err != nil {
		return err
	}

	var tickets []ticketFixture
	if err := readJSON(filepath.Join(dir, "tickets.json"), &tickets); err != nil {
		return err
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, o := range orgs {
		o.CreatedAt = now
		if err := l.Organizations.Create(ctx, &o); err != nil {
			return fmt.Errorf("fixture de organización %q: %w", o.Name, err)
		}
	}
	for _, f := range users {
		hash, err := l.Hasher.Hash(f.Password)
		if err != nil {
			return err
		}
		u := models.User{
			OrganizationID: f.OrganizationID,
			Email:          services.NormalizeEmail(f.Email),
			Name:           f.Name,
			PasswordHash:   hash,
			Role:           f.Role,
			CreatedAt:      now,
		}
		if err := l.Users.Create(ctx, &u); err != nil {
			return fmt.Errorf("fixture de usuario %q: %w", f.Email, err)
		}
	}
	for _, f := range tickets {
		if err := l.loadTicket(ctx, f); err != nil {
			return fmt.Errorf("fixture de ticket %q: %w", f.Title, err)
		}
	}
	return nil
}

func (l Loader) member(ctx context.Context, email string, organizationID int64) (models.User, error) {
	u, err := l.Users.ByEmail(ctx, services.NormalizeEmail(email))
	if err != nil {
		return u, fmt.Errorf("usuario %q: %w", email, err)
	}
	if !u.BelongsTo(organizationID) {
		return u, fmt.Errorf("el usuario %q no es de la organización %d", email, organizationID)
	}
	return u, nil
}

func (l Loader) loadTicket(ctx context.Context, f ticketFixture) error {
	creator, err := l.member(ctx, f.Creator, f.OrganizationID)
	if err != nil {
		return err
	}
	t := models.Ticket{
		OrganizationID: f.OrganizationID, Title: f.Title, Description: f.Description,
		Priority: f.Priority, Status: f.Status, Category: f.Category, Tags: f.Tags,
		CreatorID: creator.ID, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt,
	}
	if f.Status == models.StatusClosed {
		// En los datos de prueba el cierre es la última modificación.
		t.ClosedAt = &t.UpdatedAt
	}
	if f.Assignee != nil {
		agent, err := l.member(ctx, *f.Assignee, f.OrganizationID)
		if err != nil {
			return err
		}
		if agent.Role != models.RoleAgent {
			return fmt.Errorf("el asignado %q no es un agente", *f.Assignee)
		}
		t.AssigneeID = &agent.ID
	}
	return l.Tickets.Import(ctx, &t)
}

func readJSON(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("leer fixtures: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
