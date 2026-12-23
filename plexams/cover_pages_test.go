package plexams

import (
	"reflect"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/pdfgen"
)

func TestExamKind(t *testing.T) {
	for _, tt := range []struct{ code, full, want string }{
		{"sp", "benotete schriftliche Prüfung 90 Minuten", "schriftliche Prüfung"},
		{"praP", "praktische Prüfung", "praktische Prüfung"},
		{"schrP50", "schrP (50%)", "schriftliche Prüfung"},
		{"praP50", "praP (50%)", "praktische Prüfung"},
		{"", "", "schriftliche Prüfung"},
	} {
		if got := examKind(tt.code, tt.full); got != tt.want {
			t.Errorf("examKind(%q, %q) = %q, want %q", tt.code, tt.full, got, tt.want)
		}
	}
}

func TestExamRoomCoverPage(t *testing.T) {
	start := time.Date(2026, 7, 22, 8, 30, 0, 0, time.Local)
	er := &examRoom{
		exam: &model.PlannedExam{Ancode: 1, ZpaExam: &model.ZPAExam{
			Module: "Softwareentwicklung I", MainExamer: "Mustermann", Duration: 90,
			ExamTypeFull: "benotete schriftliche Prüfung 90 Minuten",
		}},
		examer:      &model.Teacher{Shortname: "Mustermann, Erika"},
		start:       start,
		room:        "R1.001",
		reserve:     true,
		students:    3,
		maxDuration: 99,
		ntas:        []ExportNtas{{Name: "Student, Anna", Duration: 99}},
	}
	want := pdfgen.CoverPage{
		Examer: "Mustermann, Erika", Module: "Softwareentwicklung I", ExamKind: "schriftliche Prüfung",
		Room: "R1.001", Reserve: true, Registrations: 3, Date: "22.07.2026", Begin: "08:30",
		Duration: 90, RoomDuration: 99, Ntas: []pdfgen.CoverPageNta{{Name: "Student, Anna", Duration: 99}},
	}
	if got := er.coverPage(); !reflect.DeepEqual(got, want) {
		t.Errorf("coverPage() =\n%+v\nwant\n%+v", got, want)
	}

	// Unknown examer locally: fall back to the ZPA name.
	er.examer = nil
	if got := er.coverPage().Examer; got != "Mustermann" {
		t.Errorf("Examer fallback = %q", got)
	}
}

func TestExamMeansText(t *testing.T) {
	zpa := &model.ZPAExam{
		ExamMeans: []model.ZPAExamMean{
			{ID: 1, ShortName: "pap", Name: "alle eigenen auf Papier"},
			{ID: 12, Name: "digitale Prüfung"},
		},
		ExtraExamMeans: "## Zusätzlich\r\n\r\n- **ein** Blatt *beidseitig*\n- siehe [Moodle](https://moodle.hm.edu)\n\n\n`SEB`",
	}
	want := "alle eigenen auf Papier, digitale Prüfung\nZusätzlich\n\n• ein Blatt beidseitig\n• siehe Moodle (https://moodle.hm.edu)\n\nSEB"
	if got := examMeansText(zpa); got != want {
		t.Errorf("examMeansText =\n%q\nwant\n%q", got, want)
	}
	if got := examMeansText(&model.ZPAExam{}); got != "" {
		t.Errorf("empty means = %q", got)
	}
	if got := examMeansText(&model.ZPAExam{ExtraExamMeans: "Moodlequiz mit dem SafeExamBrowser"}); got != "Moodlequiz mit dem SafeExamBrowser" {
		t.Errorf("only extra = %q", got)
	}
}
