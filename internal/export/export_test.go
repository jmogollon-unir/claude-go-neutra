package export

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/csv"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"ticketflow/internal/models"
)

var now = time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)

func readCSV(t *testing.T, content []byte) [][]string {
	t.Helper()
	body, ok := bytes.CutPrefix(content, []byte("\xef\xbb\xbf"))
	if !ok {
		t.Fatal("falta la marca BOM")
	}
	records, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

var streamPattern = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)

// pdfText descomprime los flujos del PDF para buscar en su contenido.
func pdfText(t *testing.T, content []byte) string {
	t.Helper()
	if !bytes.HasPrefix(content, []byte("%PDF-")) {
		t.Fatal("no es un PDF")
	}
	var out strings.Builder
	for _, m := range streamPattern.FindAllSubmatch(content, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			continue
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(b)
	}
	return out.String()
}

func sample() []models.Ticket {
	return []models.Ticket{{
		ID: 7, OrganizationName: "Acme", Title: `=HYPERLINK("http://x.example","clic")`,
		Description: "línea 1\nlínea, \"2\"", Priority: models.PriorityHigh, Status: models.StatusOnHold,
		Category: "red", Tags: []string{"a", "b"}, CreatorName: "+Cliente",
		CreatedAt: now, UpdatedAt: now,
	}}
}

func TestTicketsCSV(t *testing.T) {
	content, err := Render(Tickets(sample(), now), CSV, now)
	if err != nil {
		t.Fatal(err)
	}
	records := readCSV(t, content)
	if len(records) != 2 || len(records[1]) != len(records[0]) {
		t.Fatalf("registros: %q", records)
	}
	want := []string{"7", "Acme", `'=HYPERLINK("http://x.example","clic")`, "línea 1\nlínea, \"2\"", "Alta",
		"En espera", "red", "a, b", "'+Cliente", "", "2026-12-09T10:30:00Z", "2026-12-09T10:30:00Z", ""}
	if !slices.Equal(records[1], want) {
		t.Fatalf("got %q\nwant %q", records[1], want)
	}
}

func TestNeutralize(t *testing.T) {
	for _, dangerous := range []string{"=1", "+1", "-1", "@SUM(A1)", "\t=1", "\r=1", "\n=1", "＝1"} {
		if got := neutralize(dangerous); got != "'"+dangerous {
			t.Errorf("%q: %q", dangerous, got)
		}
	}
	for _, safe := range []string{"", "texto", "1+1", "a=b"} {
		if got := neutralize(safe); got != safe {
			t.Errorf("%q: %q", safe, got)
		}
	}
}

func TestTicketsPDF(t *testing.T) {
	many := []models.Ticket{}
	for i := range 120 {
		many = append(many, models.Ticket{ID: int64(i + 1), Title: "Impresión (n.º) " + strings.Repeat("larga ", 20),
			Priority: models.PriorityUrgent, Status: models.StatusOpen, CreatedAt: now,
			Description: "no-debe-aparecer"})
	}
	content, err := Render(Tickets(many, now), PDF, now)
	if err != nil {
		t.Fatal(err)
	}
	text := pdfText(t, content)
	// Las fuentes básicas codifican en cp1252: "ó" es el byte 0xF3.
	for _, want := range []string{"Resumen de tickets", "Impresi\xf3n", "Abierto", "Urgente", "09/12/2026", "120 tickets"} {
		if !strings.Contains(text, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(text, "no-debe-aparecer") {
		t.Error("el resumen no lleva descripciones")
	}
	if headers := strings.Count(text, "(Prioridad)"); headers < 2 {
		t.Errorf("la cabecera debe repetirse en cada página: %d", headers)
	}
	empty, err := Render(Tickets(nil, now), PDF, now)
	if err != nil || !strings.Contains(pdfText(t, empty), "No hay datos") {
		t.Fatalf("PDF vacío: %v", err)
	}
}

func TestZIP(t *testing.T) {
	doc := Tickets(sample(), now)
	content, err := Render(doc, ZIP, now)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name], err = io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) != 2 || len(readCSV(t, files["tickets.csv"])) != 2 {
		t.Fatalf("contenido: %v", files)
	}
	pdfText(t, files["tickets.pdf"])
}

func TestMonthly(t *testing.T) {
	agent := int64(3)
	doc := Monthly(models.MonthlyReport{Month: "2026-11", TotalOpened: 3, TotalClosed: 1, Rows: []models.MonthlyRow{
		{OrganizationName: "Acme", AgentID: &agent, AgentName: "Carlos", Opened: 2, Closed: 1},
		{OrganizationName: "Acme", Opened: 1},
	}}, now)
	content, err := Render(doc, CSV, now)
	if err != nil {
		t.Fatal(err)
	}
	records := readCSV(t, content)
	if len(records) != 3 || !slices.Equal(records[2], []string{"2026-11", "Acme", "Sin asignar", "1", "0"}) {
		t.Fatalf("CSV: %q", records)
	}
	content, err = Render(doc, PDF, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Resumen mensual 2026-11", "Carlos", "Total"} {
		if !strings.Contains(pdfText(t, content), want) {
			t.Errorf("falta %q", want)
		}
	}
}

func TestFilename(t *testing.T) {
	for chosen, want := range map[string]string{
		"":                  "base.zip",
		"  Informe año 2 ":  "Informe año 2.zip",
		"enero_v1.2-final":  "enero_v1.2-final.zip",
		"datos.ZIP":         "datos.zip",
		"informe.csv":       "informe.csv.zip",
		"resumen .zip":      "resumen.zip",
		"CON ESPACIOS .Zip": "CON ESPACIOS.zip",
	} {
		if got, err := Filename(chosen, "base", ZIP); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", chosen, got, err, want)
		}
	}
	for _, bad := range []string{"../etc/passwd", `a\b`, "a/b", `a"b`, "a;b", "a\r\nb", ".oculto", ".zip",
		"a%00", "a\x00b", "\xff", strings.Repeat("a", MaxNameLen+1)} {
		if got, err := Filename(bad, "base", ZIP); err == nil {
			t.Errorf("%q aceptado como %q", bad, got)
		}
	}
}
