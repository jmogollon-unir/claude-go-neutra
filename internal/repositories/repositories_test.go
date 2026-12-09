package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"ticketflow/internal/models"
)

func TestSchemaAndConstraints(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := NewUsers(db)

	u := models.User{Email: "a@x.example", Name: "A", PasswordHash: "h", Role: models.RoleClient, CreatedAt: time.Now()}
	if err := users.Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	dup := u
	dup.ID = 0
	if err := users.Create(ctx, &dup); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("correo repetido: got %v", err)
	}
	if _, err := users.ByEmail(ctx, "nadie@x.example"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("usuario inexistente: got %v", err)
	}

	missing := int64(999)
	invalid := []models.User{
		{Email: "b@x.example", Role: models.RoleAgent},
		{Email: "c@x.example", Role: models.RoleClient, OrganizationID: &missing},
		{Email: "d@x.example", Role: "root"},
	}
	for _, bad := range invalid {
		if err := users.Create(ctx, &bad); err == nil {
			t.Errorf("%s debería violar una restricción", bad.Email)
		}
	}
}

func TestSessionRequiresCurrentPasswordHash(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Now()
	u := models.User{Email: "a@x.example", Name: "A", PasswordHash: "nuevo", Role: models.RoleClient, CreatedAt: now}
	if err := NewUsers(db).Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	s := models.Session{TokenHash: []byte("t"), UserID: u.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := NewSessions(db).Create(ctx, s, "antiguo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}
