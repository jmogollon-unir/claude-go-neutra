package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Errores de la gestión de organizaciones y usuarios.
var (
	ErrForbidden            = errors.New("no tienes permiso para esta operación")
	ErrNotFound             = errors.New("recurso no encontrado")
	ErrOrganizationExists   = errors.New("ya existe una organización con ese nombre")
	ErrOrganizationInactive = errors.New("la organización está desactivada")
	ErrAccountExists        = errors.New("ese correo ya pertenece a una cuenta")
	ErrSelfModification     = errors.New("no puedes cambiar tu propio rol ni desactivarte")
	ErrInvalidInvitation    = errors.New("invitación no válida o caducada")
)

// fromRepository traduce los errores de datos a errores de negocio.
func fromRepository(err error) error {
	switch {
	case errors.Is(err, repositories.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repositories.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, repositories.ErrInactive):
		return ErrOrganizationInactive
	default:
		return err
	}
}

// Organizations gestiona las organizaciones. Solo para el administrador global.
type Organizations struct {
	repo *repositories.Organizations
	now  func() time.Time
}

// NewOrganizations crea el servicio.
func NewOrganizations(repo *repositories.Organizations, now func() time.Time) *Organizations {
	return &Organizations{repo: repo, now: now}
}

// Create da de alta una organización.
func (s *Organizations) Create(ctx context.Context, actor models.User, name string) (models.Organization, error) {
	if !actor.CanManageOrganizations() {
		return models.Organization{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	fields := map[string]string{}
	validateName(name, fields)
	if err := asError(fields); err != nil {
		return models.Organization{}, err
	}
	o := models.Organization{Name: name, CreatedAt: s.now().UTC().Truncate(time.Millisecond)}
	if err := s.repo.Add(ctx, actor.ID, &o); err != nil {
		if errors.Is(err, repositories.ErrDuplicate) {
			return models.Organization{}, ErrOrganizationExists
		}
		return models.Organization{}, err
	}
	return o, nil
}

// List devuelve todas las organizaciones.
func (s *Organizations) List(ctx context.Context, actor models.User) ([]models.Organization, error) {
	if !actor.CanManageOrganizations() {
		return nil, ErrForbidden
	}
	return s.repo.List(ctx)
}

// Get devuelve una organización.
func (s *Organizations) Get(ctx context.Context, actor models.User, id int64) (models.Organization, error) {
	if !actor.CanManageOrganizations() {
		return models.Organization{}, ErrForbidden
	}
	o, err := s.repo.ByID(ctx, id)
	return o, fromRepository(err)
}

// Deactivate desactiva una organización y corta el acceso de sus usuarios. Es
// idempotente.
func (s *Organizations) Deactivate(ctx context.Context, actor models.User, id int64) (models.Organization, error) {
	if !actor.CanManageOrganizations() {
		return models.Organization{}, ErrForbidden
	}
	if err := s.repo.Deactivate(ctx, actor.ID, id, s.now()); err != nil {
		return models.Organization{}, fromRepository(err)
	}
	o, err := s.repo.ByID(ctx, id)
	return o, fromRepository(err)
}
