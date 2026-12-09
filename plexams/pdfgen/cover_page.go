package pdfgen

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"

	"github.com/go-fonts/liberation/liberationsansbold"
	"github.com/go-fonts/liberation/liberationsansregular"
	"github.com/jung-kurt/gofpdf"
)

// CoverPageNta is one NTA student sitting in the room of a cover page, with the
// student's extended working time in minutes.
type CoverPageNta struct {
	Name     string
	Duration int
}

// CoverPage is the data of one cover page ("Niederschrift über die schriftliche
// Prüfung"): one exam in one room. The invigilators fill in the blank fields
// (students present, actual start delay, end, remarks) by hand during the exam.
type CoverPage struct {
	Examer        string // "Nachname, Vorname"
	Module        string
	ExamKind      string // e.g. "schriftliche Prüfung"
	Invigilator   string // "Nachname, Vorname", empty if none is planned yet
	Room          string
	Reserve       bool // overflow room, not published in the ZPA
	Registrations int  // students planned into this room
	Date          string
	Begin         string
	Duration      int // regular working time in minutes
	RoomDuration  int // longest working time in this room (NTA extension), 0 = Duration
	Ntas          []CoverPageNta
	ExamMeans     string // allowed aids (Hilfsmittel), from the ZPA
}

//go:embed assets/hm-logo.png
var hmLogo []byte

const (
	coverFont     = "LiberationSans"
	coverLeft     = 15.0
	coverRight    = 195.0
	coverWidth    = coverRight - coverLeft
	coverLogoName = "hm-logo"
	ptToMM        = 25.4 / 72
)

// CoverPagesPDF renders the cover pages as one PDF, one page per entry, in the
// given order. The layout follows the LaTeX template the cover pages used to be
// produced with (A4, Arial/Liberation Sans, HM logo top left).
func CoverPagesPDF(pages []CoverPage) ([]byte, error) {
	f := gofpdf.New("P", "mm", "A4", "")
	f.SetMargins(coverLeft, 25, 210-coverRight)
	f.SetAutoPageBreak(false, 0)
	f.AddUTF8FontFromBytes(coverFont, "", liberationsansregular.TTF)
	f.AddUTF8FontFromBytes(coverFont, "B", liberationsansbold.TTF)
	f.RegisterImageOptionsReader(coverLogoName, gofpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(hmLogo))
	f.SetTitle("Niederschrift über die Prüfung", true)
	f.SetCreator("plexams.go", true)

	for i, page := range pages {
		f.AddPage()
		coverPage(f, page, i+1)
	}

	var buf bytes.Buffer
	if err := f.Output(&buf); err != nil {
		return nil, fmt.Errorf("render cover pages: %w", err)
	}
	return buf.Bytes(), nil
}

// lineHeight returns a comfortable line height in mm for a font size in pt.
func lineHeight(sizePt float64) float64 { return sizePt * ptToMM * 1.2 }

func setFont(f *gofpdf.Fpdf, style string, sizePt float64) {
	f.SetFont(coverFont, style, sizePt)
}

// text writes a single line at (x, y) where y is the top of the line.
func text(f *gofpdf.Fpdf, x, y, w float64, style string, sizePt float64, align, s string) {
	setFont(f, style, sizePt)
	f.SetXY(x, y)
	f.CellFormat(w, lineHeight(sizePt), s, "", 0, align, false, 0, "")
}

// wrapped writes s wrapped into width w starting at (x, y) and returns the y
// below the last line.
func wrapped(f *gofpdf.Fpdf, x, y, w float64, style string, sizePt float64, s string) float64 {
	setFont(f, style, sizePt)
	lh := lineHeight(sizePt)
	for _, line := range f.SplitText(s, w) {
		f.SetXY(x, y)
		f.CellFormat(w, lh, line, "", 0, "L", false, 0, "")
		y += lh
	}
	return y
}

// blank draws a fill-in line of width w whose baseline sits on a text line
// starting at y with the given font size.
func blank(f *gofpdf.Fpdf, x, y, w, sizePt float64) {
	x += f.GetCellMargin() // text cells start one cell margin to the right
	base := y + lineHeight(sizePt)*0.8
	f.SetLineWidth(0.15)
	f.Line(x, base, x+w, base)
}

func coverPage(f *gofpdf.Fpdf, p CoverPage, pageNo int) {
	f.SetTextColor(0, 0, 0)
	f.SetDrawColor(0, 0, 0)

	// Header: logo left, faculty right.
	f.ImageOptions(coverLogoName, coverLeft-1, 25, 50, 0, false, gofpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	text(f, coverLeft+0.45*coverWidth, 29, 0.55*coverWidth, "", 12, "L",
		"Fakultät für Informatik und Mathematik (FK 07)")

	// Title.
	text(f, coverLeft, 42, coverWidth, "", 24, "C", "Hochschule München")
	kind := p.ExamKind
	if kind == "" {
		kind = "schriftliche Prüfung"
	}
	text(f, coverLeft, 53, coverWidth, "", 17, "C", "Niederschrift über die "+kind)

	// Framed box with three columns.
	const (
		boxTop = 66.0
		pad    = 4.0
		gap    = 3.0
	)
	colW := []float64{0.30 * coverWidth, 0.36 * coverWidth, 0.30 * coverWidth}
	inner := coverWidth - 2*pad
	scale := inner / (colW[0] + colW[1] + colW[2] + 2*gap)
	for i := range colW {
		colW[i] *= scale
	}
	colX := []float64{coverLeft + pad, 0, 0}
	colX[1] = colX[0] + colW[0] + gap*scale
	colX[2] = colX[1] + colW[1] + gap*scale

	y := boxTop + 3
	labels := []string{"Aufgabensteller", "Prüfungsfach", "Prüfungsaufsicht"}
	for i, l := range labels {
		text(f, colX[i], y, colW[i], "", 11, "L", l)
	}
	y += lineHeight(11)
	values := []string{p.Examer, p.Module, p.Invigilator}
	bottom := y
	for i, v := range values {
		if yy := wrapped(f, colX[i], y, colW[i], "", 14, v); yy > bottom {
			bottom = yy
		}
	}
	y = max(bottom, y+lineHeight(14)) + 8

	lh := lineHeight(11)
	room := p.Room
	if p.Reserve {
		room += " (Reserveraum)"
	}
	text(f, colX[0], y, colW[0]+colW[1], "", 11, "L", "Raum: "+room)
	text(f, colX[0], y+lh, colW[0], "", 11, "L", fmt.Sprintf("Anzahl Anmeldungen: %d", p.Registrations))
	setFont(f, "", 11)
	label := "Anzahl Studierende: "
	text(f, colX[0], y+2*lh, colW[0], "", 11, "L", label)
	blank(f, colX[0]+f.GetStringWidth(label), y+2*lh, 15, 11)

	text(f, colX[2], y, colW[2], "", 11, "L", "Datum: "+p.Date)
	label = "Beginn: " + p.Begin + " + "
	text(f, colX[2], y+lh, colW[2], "", 11, "L", label)
	x := colX[2] + f.GetStringWidth(label)
	blank(f, x, y+lh, 10, 11)
	text(f, x+10.5, y+lh, 10, "", 11, "L", "min")
	label = "Ende: "
	text(f, colX[2], y+2*lh, colW[2], "", 11, "L", label)
	blank(f, colX[2]+f.GetStringWidth(label), y+2*lh, 20, 11)

	boxBottom := y + 3*lh + 1.5
	f.SetLineWidth(0.2)
	f.Rect(coverLeft, boxTop, coverWidth, boxBottom-boxTop, "D")

	// Working time, NTAs, aids.
	y = boxBottom + 9
	duration := fmt.Sprintf("%d", p.Duration)
	if p.RoomDuration != 0 && p.RoomDuration != p.Duration {
		duration += fmt.Sprintf("/%d", p.RoomDuration)
	}
	label = "Arbeitszeit"
	text(f, coverLeft, y, coverWidth, "B", 11, "L", label)
	setFont(f, "B", 11)
	text(f, coverLeft+f.GetStringWidth(label), y, coverWidth, "", 11, "L", ": "+duration+" min")
	y += lh

	if len(p.Ntas) > 0 {
		text(f, coverLeft, y, coverWidth, "", 11, "L", "NTA: (Bitte Bescheid prüfen)")
		y += lh + 1.5
		for _, nta := range p.Ntas {
			text(f, coverLeft+5, y, 5, "", 11, "L", "•")
			y = wrapped(f, coverLeft+9, y, coverWidth-9, "", 11, fmt.Sprintf("%s: %d min", nta.Name, nta.Duration))
		}
	}

	y += 5
	text(f, coverLeft, y, coverWidth, "B", 11, "L", "Zugelassene Hilfsmittel:")
	y += lh
	if means := strings.TrimSpace(p.ExamMeans); means != "" {
		y = wrapped(f, coverLeft, y, coverWidth, "", 11, means)
	}

	// Remarks: as much room as the fixed signature block at the bottom leaves.
	const signatureTop = 254.0
	y = max(y+12, 150)
	text(f, coverLeft, y, coverWidth, "B", 11, "L", "Bemerkungen:")
	y = max(y+lh+20, min(y+35, (y+signatureTop)/2))
	text(f, coverLeft, y, coverWidth, "B", 11, "L", "Besondere Vorkommnisse:")

	// Signatures.
	sigX := coverRight - 80
	text(f, sigX, signatureTop, 80, "", 11, "L", "Unterschrift der Prüfungsaufsichten:")
	f.SetLineWidth(0.15)
	f.Line(sigX, signatureTop+14, coverRight, signatureTop+14)
	f.Line(sigX, signatureTop+24, coverRight, signatureTop+24)

	text(f, coverLeft, 287, coverWidth, "", 11, "C", fmt.Sprintf("%d", pageNo))
}
