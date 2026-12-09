// Package export convierte datos tabulares en archivos CSV, PDF y ZIP.
package export

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"codeberg.org/go-pdf/fpdf"
)

// Format es un formato de exportación.
type Format string

// Formatos admitidos.
const (
	CSV Format = "csv"
	PDF Format = "pdf"
	ZIP Format = "zip"
)

// Formats enumera los formatos admitidos.
var Formats = []Format{CSV, PDF, ZIP}

// ContentType devuelve el tipo MIME del formato.
func (f Format) ContentType() string {
	switch f {
	case CSV:
		return "text/csv; charset=utf-8"
	case PDF:
		return "application/pdf"
	default:
		return "application/zip"
	}
}

// Column describe una columna de una tabla.
type Column struct {
	Title string
	Width float64 // Milímetros; solo se usa en PDF.
	Right bool    // Alineación a la derecha en PDF.
}

// Table es una tabla de texto.
type Table struct {
	Title    string
	Subtitle string
	Columns  []Column
	Rows     [][]string
}

// Document es un contenido exportable. CSV y PDF pueden mostrar columnas distintas.
type Document struct {
	// Name da nombre a los archivos incluidos en el ZIP.
	Name string
	CSV  Table
	PDF  Table
}

// Render genera el documento en el formato pedido.
func Render(doc Document, format Format, now time.Time) ([]byte, error) {
	switch format {
	case CSV:
		return renderCSV(doc.CSV)
	case PDF:
		return renderPDF(doc.PDF, now)
	case ZIP:
		return renderZIP(doc, now)
	default:
		return nil, fmt.Errorf("formato desconocido %q", format)
	}
}

// formulaPrefixes son los comienzos que una hoja de cálculo interpreta como
// fórmula, incluidas sus variantes de ancho completo.
const formulaPrefixes = "=+-@\t\r\n＝＋－＠"

// neutralize impide la inyección de fórmulas al abrir el CSV.
func neutralize(cell string) string {
	if r, _ := utf8.DecodeRuneInString(cell); cell != "" && strings.ContainsRune(formulaPrefixes, r) {
		return "'" + cell
	}
	return cell
}

func renderCSV(t Table) ([]byte, error) {
	var buf bytes.Buffer
	// La marca BOM hace que Excel reconozca UTF-8 y muestre bien las tildes.
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	record := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		record[i] = c.Title
	}
	if err := w.Write(record); err != nil {
		return nil, err
	}
	for _, row := range t.Rows {
		for i, cell := range row {
			record[i] = neutralize(cell)
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

const (
	margin     = 10.0
	lineHeight = 5.0
	fontSize   = 9.0
)

// renderPDF dibuja la tabla en A4 repitiendo la cabecera en cada página. Las
// fuentes básicas de PDF solo cubren cp1252: el resto de caracteres sale como ".".
func renderPDF(t Table, now time.Time) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetTitle(t.Title, true)
	pdf.SetCreationDate(now)
	pdf.SetModificationDate(now)
	pdf.SetMargins(margin, margin, margin)
	pdf.SetAutoPageBreak(false, margin)
	pdf.AliasNbPages("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-margin)
		pdf.SetFont("Helvetica", "", 8)
		pdf.CellFormat(0, 4, tr(fmt.Sprintf("Página %d de {nb}", pdf.PageNo())), "", 0, "R", false, 0, "")
	})
	_, pageHeight := pdf.GetPageSize()
	bottom := pageHeight - margin - 6 // Deja sitio al pie.

	align := func(c Column) string {
		if c.Right {
			return "R"
		}
		return "L"
	}
	header := func() {
		pdf.SetFont("Helvetica", "B", fontSize)
		pdf.SetFillColor(230, 230, 230)
		for _, c := range t.Columns {
			pdf.CellFormat(c.Width, lineHeight+1, tr(c.Title), "1", 0, align(c), true, 0, "")
		}
		pdf.Ln(lineHeight + 1)
		pdf.SetFont("Helvetica", "", fontSize)
	}

	pdf.AddPage()
	pdf.SetFont("Helvetica", "B", 15)
	pdf.CellFormat(0, 8, tr(t.Title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", fontSize)
	pdf.CellFormat(0, 6, tr(t.Subtitle), "", 1, "L", false, 0, "")
	pdf.Ln(2)
	header()

	for _, row := range t.Rows {
		cells := make([][][]byte, len(row))
		lines := 1
		for i, cell := range row {
			cells[i] = pdf.SplitLines([]byte(tr(cell)), t.Columns[i].Width)
			lines = max(lines, len(cells[i]))
		}
		height := float64(lines) * lineHeight
		if pdf.GetY()+height > bottom {
			pdf.AddPage()
			header()
		}
		x, y := margin, pdf.GetY()
		for i, c := range t.Columns {
			pdf.Rect(x, y, c.Width, height, "D")
			for n, line := range cells[i] {
				pdf.SetXY(x, y+float64(n)*lineHeight)
				pdf.CellFormat(c.Width, lineHeight, string(line), "", 0, align(c), false, 0, "")
			}
			x += c.Width
		}
		pdf.SetXY(margin, y+height)
	}
	if len(t.Rows) == 0 {
		pdf.CellFormat(0, 8, tr("No hay datos para los criterios indicados."), "", 1, "L", false, 0, "")
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("generar PDF: %w", err)
	}
	return buf.Bytes(), nil
}

// renderZIP empaqueta el CSV y el PDF. Los nombres internos son fijos: lo que
// escribe el usuario nunca llega a las rutas del archivo.
func renderZIP(doc Document, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, format := range []Format{CSV, PDF} {
		content, err := Render(doc, format, now)
		if err != nil {
			return nil, err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name: doc.Name + "." + string(format), Method: zip.Deflate, Modified: now})
		if err != nil {
			return nil, fmt.Errorf("generar ZIP: %w", err)
		}
		if _, err := w.Write(content); err != nil {
			return nil, fmt.Errorf("generar ZIP: %w", err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("generar ZIP: %w", err)
	}
	return buf.Bytes(), nil
}

// MaxNameLen es la longitud máxima del nombre elegido, sin extensión.
const MaxNameLen = 100

// ErrInvalidName indica un nombre de archivo no admitido.
var ErrInvalidName = errors.New("nombre de archivo no válido")

// Filename devuelve el nombre de descarga: el elegido, o fallback si está vacío,
// con la extensión del formato. Solo admite letras, cifras, espacios, puntos,
// guiones y guiones bajos, sin empezar por punto; así no caben rutas ni
// caracteres que alteren las cabeceras.
func Filename(chosen, fallback string, format Format) (string, error) {
	name := strings.TrimSpace(chosen)
	ext := "." + string(format)
	if n := len(name) - len(ext); n >= 0 && strings.EqualFold(name[n:], ext) {
		name = strings.TrimSpace(name[:n])
	}
	if name == "" {
		if strings.TrimSpace(chosen) != "" {
			return "", ErrInvalidName // Era solo la extensión.
		}
		name = fallback
	}
	invalid := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" .-_", r)
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameLen ||
		strings.HasPrefix(name, ".") || strings.ContainsFunc(name, invalid) {
		return "", ErrInvalidName
	}
	return name + ext, nil
}
