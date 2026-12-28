package plexams

import (
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/joint"
)

// jointExamListFormat names the faculty exam list in CSVFormats. It is not a dataset
// CSV (it goes through importJointExams), but the GUI shows its layout the same way.
const jointExamListFormat = "joint-exam-list"

// csvExamples holds one made-up data row per dataset CSV, shown in the GUI next to the
// upload so a planner sees what the file has to look like. TestCSVFormats checks that
// every dataset has one and that it has as many cells as the header.
var csvExamples = map[string][]string{
	"constraints": {
		"123", "false", "", "false", "", "false",
		"02.02.2027;03.02.2027", "", "", "", "",
		"", "false", "false", "false", "false", "",
		"", "", "nur vormittags",
		"false", "", "false", "1234",
	},
	"external-exams": {
		"90001", "Datenbanken", "Mustermann, Max", "1234", "S", "schriftliche Prüfung",
		"90", "false", "IB3;IC3", "FK03", "DE:202",
	},
	"exam-times":         {"90001", "Datenbanken", "DE", "202", "05.02.2027", "10:30"},
	"preplan":            {"1", "EXaHM", "1234", "Mustermann, Max", "Programmieren II", "IB;IC", "80", "90", "04.02.2027", "08:30", "true", "", "", "", ""},
	"room-requests":      {"R1.006", "04.02.2027", "08:30", "04.02.2027", "08:00", "04.02.2027", "10:30", "true", "true"},
	"exams-to-plan":      {"123", "true"},
	"duration-overrides": {"123", "90"},
	"conflict-ratings":   {"123", "456", "00000000", "ACCEPT"},
	"can-share-slot":     {"123", "456"},
	"joint-links":        {"DE", "202", "external", "90001", "linked", "auto", "Datenbanken", "Mustermann, Max"},
}

// csvNotes are optional remarks on a dataset's format.
var csvNotes = map[string]string{
	"constraints": "Die letzten vier Spalten (planWithoutRegs, sameTimeAndRoomAs, ignoreJointSlots, requiredInvigilators) " +
		"dürfen fehlen, ältere Dateien lassen sich weiter einlesen.",
	"exam-times":       "module, program und primussAncode dienen nur der Lesbarkeit; maßgeblich ist ancode.",
	"conflict-ratings": "decision ist ACCEPT oder VETO.",
	"joint-links":      "kind ist external oder zpa, status linked oder unresolved, source auto oder manual.",
}

// CSVFormats describes every CSV a planner can upload: the dataset CSVs in their usual
// order, then the exam list of a faculty (joint study programs).
func (p *Plexams) CSVFormats() []*model.CSVFormat {
	datasets := p.csvDatasets()
	out := make([]*model.CSVFormat, 0, len(csvDatasetOrder)+1)
	for _, name := range csvDatasetOrder {
		ds := datasets[name]
		f := &model.CSVFormat{
			Name:      name,
			Title:     ds.Title,
			Columns:   append([]string(nil), ds.Header...),
			Example:   append([]string(nil), csvExamples[name]...),
			Delimiter: ",",
		}
		if note, ok := csvNotes[name]; ok {
			f.Note = &note
		}
		out = append(out, f)
	}
	note := "Komma oder Tabulator als Trennzeichen gehen auch, die Reihenfolge der Spalten ist egal. " +
		"Pflicht sind Nr und Studiengruppe. IstWiederholung ist x bei einer Wiederholungsprüfung, " +
		"Prüfungsplanung die Fakultät, die die Prüfung plant."
	out = append(out, &model.CSVFormat{
		Name:      jointExamListFormat,
		Title:     "Prüfungsliste einer Fakultät (gemeinsame Studiengänge)",
		Columns:   joint.ExamListColumnNames(),
		Example:   []string{"202", "Datenbanken", "schrP", "benotet", "90", "Mustermann, Max", "Musterfrau, Erika", "", "DE", "FK03"},
		Delimiter: ";",
		Note:      &note,
	})
	return out
}
