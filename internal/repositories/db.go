// Package repositories contiene el acceso a datos sobre database/sql.
package repositories

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed schema.sql
var schema string

// Errores devueltos por los repositorios.
var (
	ErrNotFound  = errors.New("registro no encontrado")
	ErrDuplicate = errors.New("registro duplicado")
	ErrForbidden = errors.New("operación no permitida")
	ErrInactive  = errors.New("organización desactivada")
)

// canSignIn es la condición que debe cumplir el usuario "u" para tener acceso:
// estar activo y, si pertenece a una organización, que esta también lo esté.
const canSignIn = `u.active = 1 AND (u.organization_id IS NULL OR EXISTS (
	SELECT 1 FROM organizations o WHERE o.id = u.organization_id AND o.active = 1))`

// querier lo satisfacen *sql.DB y *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// inTx ejecuta fn en una transacción y la confirma si no devuelve error.
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("iniciar transacción: %w", err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("confirmar transacción: %w", err)
	}
	return nil
}

// requireManager comprueba, dentro de la transacción que va a escribir, que el
// actor sigue autorizado a gestionar la organización.
func requireManager(ctx context.Context, q querier, actorID, organizationID int64) error {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = ? AND `+canSignIn+`
		 AND (u.role = 'global_admin' OR (u.role = 'org_admin' AND u.organization_id = ?)))`,
		actorID, organizationID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("comprobar permisos: %w", err)
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

func requireActiveOrganization(ctx context.Context, q querier, id int64) error {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT active FROM organizations WHERE id = ?`, id).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("leer organización: %w", err)
	}
	if !active {
		return ErrInactive
	}
	return nil
}

// Open crea una base de datos SQLite en memoria con el esquema aplicado.
//
// Cada conexión a ":memory:" tiene su propia base de datos, por lo que el pool
// se limita a una única conexión permanente. En consecuencia, dentro de una
// transacción solo se debe consultar a través de *sql.Tx.
func Open(ctx context.Context) (*sql.DB, error) {
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("abrir base de datos: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("crear esquema: %w", err)
	}
	return db, nil
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	return se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
}

// Las fechas se guardan como milisegundos Unix para compararlas como enteros.
func toMillis(t time.Time) int64 { return t.UnixMilli() }

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
