package pdfgen

import (
	"bytes"
	"os"
	"regexp"
	"testing"
)

func sampleCoverPages() []CoverPage {
	return []CoverPage{
		{
			Examer: "Mustermann, Erika", Module: "Softwareentwicklung I", Invigilator: "Beispiel, Max",
			Room: "R1.001", Registrations: 30, Date: "22.07.2026", Begin: "08:30", Duration: 90,
			ExamMeans: "alle eigenen auf Papier, digitale Prüfung\nMoodlequiz mit dem SafeExamBrowser\n\n• ein Blatt beidseitig\n• Taschenrechner, nicht programmierbar",
		},
		{
			Examer: "Mustermann, Erika", Module: "Grundlagen der Datenbanksysteme und Übungen zur Modellierung",
			Invigilator: "Müller-Lüdenscheidt, Jürgen", Room: "R1.002", Reserve: true, Registrations: 1,
			Date: "22.07.2026", Begin: "08:30", Duration: 90, RoomDuration: 99,
			Ntas: []CoverPageNta{{Name: "Student, Anna", Duration: 99}, {Name: "Größer, Ömer", Duration: 113}},
		},
	}
}

var pdfPageRE = regexp.MustCompile(`/Type /Page\b`)

func TestCoverPagesPDF(t *testing.T) {
	data, err := CoverPagesPDF(sampleCoverPages())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("not a PDF: %q", data[:min(len(data), 8)])
	}
	if got := len(pdfPageRE.FindAll(data, -1)); got != 2 {
		t.Errorf("pages = %d, want 2", got)
	}
	// COVER_PAGE_OUT=/path/x.pdf keeps the rendered sample for a visual check.
	if out := os.Getenv("COVER_PAGE_OUT"); out != "" {
		if err := os.WriteFile(out, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCoverPagesPDFEmpty(t *testing.T) {
	if _, err := CoverPagesPDF(nil); err != nil {
		t.Fatal(err)
	}
}
