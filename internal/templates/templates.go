// Package templates contiene las plantillas HTML y los estáticos del panel web.
package templates

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"

	"ticketflow/internal/models"
)

//go:embed *.html static
var files embed.FS

// Page son los datos disponibles en todas las plantillas.
type Page struct {
	Title  string
	Notice string
	Error  string
	Fields map[string]string
	// Valores enviados por el usuario, para no obligarle a reescribirlos.
	Email string
	Name  string
	Role  models.Role
	// User es quien ha iniciado sesión; nil en las páginas públicas.
	User          *models.User
	Organization  *models.Organization
	Organizations []models.Organization
	Users         []models.User
	Roles         []models.Role
	Invitation    *models.Invitation
	Token         string
	Wide          bool
	List          *TicketList
	Form          *TicketForm
	Export        *ExportForm
	Audit         *AuditList
}

// AuditList son los datos de la página de auditoría.
type AuditList struct {
	Entries          []models.AuditEntry
	Filters          map[string]string
	Actions          []models.Action
	Total            int
	Page, TotalPages int
	PrevURL, NextURL string
}

// ExportForm son los valores de los formularios de exportación.
type ExportForm struct {
	Format, Filename               string
	MonthlyFormat, MonthlyFilename string
	Month                          string
}

// Option es una opción de un desplegable.
type Option struct{ Value, Label string }

// TicketList son los datos de la lista de tickets.
type TicketList struct {
	Tickets []models.Ticket
	// Filters son los valores tal como los envió el usuario.
	Filters          map[string]string
	Statuses         []models.Status
	Priorities       []models.Priority
	SortOptions      []Option
	Agents           []Option
	Total            int
	Page, TotalPages int
	PrevURL, NextURL string
	ExportURL        string
}

// TicketForm son los datos del alta y la edición de un ticket.
type TicketForm struct {
	// Ticket es nil en el alta.
	Ticket                       *models.Ticket
	Title, Description, Category string
	Tags                         string
	Priority                     models.Priority
	Status                       models.Status
	AssigneeID                   string
	OrganizationID               int64
	// Version es la fecha de actualización que vio el usuario.
	Version    int64
	Staff      bool
	Editable   bool
	Statuses   []models.Status
	Priorities []models.Priority
	Agents     []Option
}

var pages = parse("home.html", "register.html", "login.html", "forgot.html", "reset.html",
	"users.html", "accept.html", "error.html",
	"tickets.html", "ticket_form.html", "export.html", "audit.html")

func parse(names ...string) map[string]*template.Template {
	m := make(map[string]*template.Template, len(names))
	for _, n := range names {
		m[n] = template.Must(template.ParseFS(files, "layout.html", "filters.html", n))
	}
	return m
}

// Render ejecuta la página en un búfer y solo escribe la respuesta si no falla.
func Render(w http.ResponseWriter, status int, name string, data Page) error {
	var buf bytes.Buffer
	if err := pages[name].ExecuteTemplate(&buf, "layout", data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

// Static devuelve el sistema de archivos con los recursos estáticos.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // Imposible: la ruta es constante y está embebida.
	}
	return sub
}
