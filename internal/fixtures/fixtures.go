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

// Loader inserta las fixtures en la base de datos.
type Loader struct {
	Organizations *repositories.Organizations
	Users         *repositories.Users
	Hasher        services.PasswordHasher
}

// Load lee organizations.json y users.json de dir.
func (l Loader) Load(ctx context.Context, dir string) error {
	var orgs []models.Organization
	if err := readJSON(filepath.Join(dir, "organizations.json"), &orgs); err != nil {
		return err
	}
	var users []userFixture
	if err := readJSON(filepath.Join(dir, "users.json"), &users); err != nil {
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
	return nil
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
