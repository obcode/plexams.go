package meanscheck

import (
	"reflect"
	"testing"
)

var (
	digital    = Mean{ShortName: "dig", Name: "digitale Prüfung"}
	providedPC = Mean{ShortName: "FK-PC", Name: "bereitgestellter Computer"}
	ownPC      = Mean{ShortName: "PC alle eigenen", Name: "Computer; alle eigenen Hilfsmittel"}
	calculator = Mean{ShortName: "nicht-prog. TR", Name: "nicht-programmierbarer Taschenrechner"}
	paper      = Mean{ShortName: "alle eigenen Papier", Name: "alle eigenen auf Papier"}
)

// The texts are shaped after real entries of 2026-WS (anonymous: no names, no ancodes).
func TestDetect(t *testing.T) {
	tests := []struct {
		name  string
		means []Mean
		extra string
		kind  Kind
		hits  []string
	}{
		{"nothing entered", nil, "", KindNone, nil},
		{"paper only", []Mean{calculator}, "kein CAS- oder grafikfähiger Taschenrechner", KindNone, nil},
		{"negated electronic aids", nil, "Vorlesungsskript mit persönlichen Anmerkungen, keine elektronischen Hilfsmittel", KindNone, nil},
		{"Taschenrechner is no computer", nil, "Taschenrechner, alle schriftlichen Aufzeichnungen", KindNone, nil},
		{"catalogue digital", []Mean{calculator, digital}, "", KindDigital, []string{"digitale Prüfung"}},
		{"catalogue digital + EXaHM text", []Mean{paper, digital}, "EXaHM, 90 min", KindEXaHM, []string{"EXaHM", "digitale Prüfung"}},
		{"SafeExamBrowser in one word", []Mean{digital}, "Moodlequiz mit dem SafeExamBrowser", KindSEB, []string{"SafeExamBrowser", "Moodlequiz", "digitale Prüfung"}},
		{"Safe-Exam-Browser (SEB)", []Mean{digital}, "Safe-Exam-Browser (SEB)", KindSEB, []string{"Safe-Exam-Browser", "SEB", "digitale Prüfung"}},
		{"HMEB/SEB", []Mean{providedPC, digital}, "Moodle-Prüfung (HMEB/SEB)", KindSEB, []string{"HMEB", "SEB", "Moodle", "digitale Prüfung", "bereitgestellter Computer"}},
		{"both named", nil, "EXaHM oder SEB, steht noch nicht fest", KindDigital, []string{"EXaHM", "SEB"}},
		{"own computer", nil, "Eigener Computer, sowie Visual Studio Code ohne KI-Assistenz", KindComputer, []string{"Computer"}},
		{"catalogue own computer", []Mean{ownPC}, "", KindComputer, []string{"Computer; alle eigenen Hilfsmittel"}},
		{"without laptop", nil, "ohne Laptop", KindNone, nil},
		{"seb inside a word", nil, "Siebdruck selbst mitbringen", KindNone, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Detect(tt.means, tt.extra)
			if d.Kind != tt.kind {
				t.Errorf("kind = %v, want %v (hits %v)", d.Kind, tt.kind, d.Hits)
			}
			if !reflect.DeepEqual(d.Hits, tt.hits) {
				t.Errorf("hits = %#v, want %#v", d.Hits, tt.hits)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	none := Marking{}
	exahm := Marking{Exahm: true}
	seb := Marking{Seb: true}
	tests := []struct {
		name  string
		means []Mean
		extra string
		m     Marking
		want  Status
	}{
		{"paper, paper", []Mean{calculator}, "", none, StatusOK},
		{"nothing entered, paper", nil, "", none, StatusOK},
		{"digital, not marked", []Mean{calculator, digital}, "", none, StatusMissing},
		{"SEB text, not marked", []Mean{digital}, "Safe-Exam-Browser (SEB)", none, StatusMissing},
		{"digital, SEB", []Mean{digital}, "ohne Hilfsmittel", seb, StatusOK},
		{"digital, EXaHM", []Mean{digital}, "", exahm, StatusOK},
		{"EXaHM text, EXaHM", []Mean{digital}, "EXaHM", exahm, StatusOK},
		{"EXaHM text, SEB", []Mean{digital}, "EXaHM", seb, StatusKindDiffers},
		{"SEB text, EXaHM", []Mean{digital}, "Moodle-Prüfung (HMEB/SEB)", exahm, StatusKindDiffers},
		{"own computer, not marked", []Mean{ownPC}, "", none, StatusComputer},
		{"own computer, SEB", []Mean{ownPC}, "", seb, StatusOK},
		{"paper, SEB", []Mean{calculator}, "", seb, StatusNotInMeans},
		{"only duration, SEB", nil, "90 min", seb, StatusNotInMeans},
		{"nothing entered, EXaHM", nil, "", exahm, StatusNoMeans},
		{"paper, pre-plan SEB", []Mean{calculator}, "", Marking{PreplanKind: "SEB"}, StatusNotInMeans},
		{"EXaHM text, pre-plan SEB but constraint EXaHM", []Mean{digital}, "EXaHM", Marking{Exahm: true, PreplanKind: "SEB"}, StatusOK},
		{"EXaHM text, pre-plan SEB only", []Mean{digital}, "EXaHM", Marking{PreplanKind: "SEB"}, StatusKindDiffers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Compare(Detect(tt.means, tt.extra), tt.m)
			if got != tt.want {
				t.Errorf("status = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFingerprint(t *testing.T) {
	a := Fingerprint([]Mean{digital, calculator}, "SEB", Marking{Seb: true})
	if b := Fingerprint([]Mean{calculator, digital}, " SEB ", Marking{Seb: true}); a != b {
		t.Errorf("order or whitespace changed the fingerprint")
	}
	if b := Fingerprint([]Mean{digital, calculator}, "SEB", Marking{Exahm: true}); a == b {
		t.Errorf("a changed marking kept the fingerprint")
	}
	if b := Fingerprint([]Mean{digital}, "SEB", Marking{Seb: true}); a == b {
		t.Errorf("changed aids kept the fingerprint")
	}
	if b := Fingerprint([]Mean{digital, calculator}, "SEB", Marking{PreplanKind: "SEB"}); a != b {
		t.Errorf("same kind from the pre-planning changed the fingerprint")
	}
}

func TestMessage(t *testing.T) {
	d := Detect([]Mean{digital}, "Safe-Exam-Browser (SEB)")
	got := Message(StatusMissing, d, Marking{})
	want := "In den Hilfsmitteln steht „Safe-Exam-Browser“, „SEB“ und „digitale Prüfung“, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung."
	if got != want {
		t.Errorf("got %q", got)
	}
}
