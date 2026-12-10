package plexams

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/zpa"
)

// The ZPA validators talk to the ZPA through the real client; an httptest server
// stands in for the ZPA. Its date and time formats are the ones the validator
// compares with ("2006-01-02", "15:04:05"), "-" for "no date".

// fakeZPA serves the given exams (GET exams) and planned exams (GET
// exam_schedules) and points the fixture's ZPA client at it.
func (f *vfix) fakeZPA(exams []*model.ZPAExam, planned []*zpa.PlannedExam) {
	f.t.Helper()
	mux := http.NewServeMux()
	serve := func(path string, v any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	serve("/teachers", []*model.Teacher{})
	serve("/exams", exams)
	if planned == nil {
		planned = []*zpa.PlannedExam{}
	}
	serve("/exam_schedules", planned)
	srv := httptest.NewServer(mux)
	f.t.Cleanup(srv.Close)
	f.p.zpa = &ZPA{baseurl: srv.URL, token: "test-token"}
}

func zpaDated(ancode int, module, date, start string) *model.ZPAExam {
	e := zpaExam(ancode, module, "IF")
	e.Date, e.Starttime = date, start
	return e
}

// assembledWith caches assembled exams carrying their ZPA exam and constraints, as
// the generation does; the ZPA validators read both.
func (f *vfix) assembledWith(exams ...*model.AssembledExam) {
	f.t.Helper()
	if err := f.pg.CacheAssembledExams(f.ctx, exams); err != nil {
		f.t.Fatal(err)
	}
}

func asm(exam *model.ZPAExam, c *model.Constraints) *model.AssembledExam {
	return &model.AssembledExam{Ancode: exam.AnCode, ZpaExam: exam, Constraints: c, MaxDuration: 90}
}

// seedZPAFixture: 100 planned Monday 08:30, 101 assembled but not planned, 102
// planned by another faculty (time set externally), 9001 an external exam.
func seedZPAFixture(t *testing.T) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	e100, e101, e102 := zpaExam(100, "Analysis", "IF"), zpaExam(101, "Algebra", "IF"), zpaExam(102, "Physik", "IF")
	f.zpa([]*model.ZPAExam{e100, e101, e102})
	f.external(9001, "Fremd")
	notByMe := &model.Constraints{Ancode: 102, NotPlannedByMe: true}
	f.constraints(102, notByMe)
	ext, err := f.pg.ExternalExam(f.ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	f.assembledWith(asm(e100, nil), asm(e101, nil), asm(e102, notByMe), asm(ext, &model.Constraints{NotPlannedByMe: true}))
	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.plan(102, f.at(2027, 1, 26, 13, 30), true)
	f.plan(9001, f.at(2027, 1, 26, 10, 30), true)
	return f
}

func TestValidateZPADateTimesClean(t *testing.T) {
	f := seedZPAFixture(t)
	f.fakeZPA([]*model.ZPAExam{
		zpaDated(100, "Analysis", "2027-01-25", "08:30:00"),
		zpaDated(101, "Algebra", "-", "-"),
		zpaDated(102, "Physik", "-", "-"),        // not ours: we publish no date
		zpaDated(103, "Nicht geplant", "-", "-"), // not planned in plexams, no date in ZPA
	}, nil)

	report, err := f.p.ValidateZPADateTimes(newDiscardReporter())
	expectFindings(t, report, err)
}

func TestValidateZPADateTimesDifferences(t *testing.T) {
	f := seedZPAFixture(t)
	f.fakeZPA([]*model.ZPAExam{
		zpaDated(100, "Analysis", "2027-01-25", "08:00:00"),
		zpaDated(101, "Algebra", "2027-01-27", "11:00:00"),
		zpaDated(102, "Physik", "2027-01-26", "13:30:00"),
		zpaDated(103, "Nicht geplant", "2027-01-28", "08:30:00"),
	}, nil)

	report, err := f.p.ValidateZPADateTimes(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "in Plexams geplant am 2027-01-25 um 08:30:00, im ZPA am 2027-01-25 um 08:00:00"),
		errAt(101, "in Plexams geplant am - um -, im ZPA am 2027-01-27 um 11:00:00"),
		errAt(102, "in Plexams geplant am - um -, im ZPA am 2027-01-26 um 13:30:00"),
		errAt(103, "in Plexams ist die Prüfung aber nicht geplant"),
	)
}

// After the switch to summer time 08:30 is 08:30 CEST in both systems.
func TestValidateZPADateTimesAcrossDSTSwitch(t *testing.T) {
	useBerlin(t)
	f := newVFix(t, time.Date(2027, 3, 22, 0, 0, 0, 0, time.Local), time.Date(2027, 4, 2, 0, 0, 0, 0, time.Local))
	e100 := zpaExam(100, "Analysis", "IF")
	f.zpa([]*model.ZPAExam{e100})
	f.assembledWith(asm(e100, nil))
	f.plan(100, f.at(2027, 3, 29, 8, 30), false)
	f.fakeZPA([]*model.ZPAExam{zpaDated(100, "Analysis", "2027-03-29", "08:30:00")}, nil)

	report, err := f.p.ValidateZPADateTimes(newDiscardReporter())
	expectFindings(t, report, err)
}

// A planned exam the ZPA does not know at all.
//
// CURRENT BEHAVIOUR, questionable: only the server log hears about it ("zpa exam not
// found"); the report stays green although the upload cannot place the exam.
func TestValidateZPADateTimesExamMissingInZPA(t *testing.T) {
	f := seedZPAFixture(t)
	f.fakeZPA([]*model.ZPAExam{
		zpaDated(101, "Algebra", "-", "-"),
		zpaDated(102, "Physik", "-", "-"),
	}, nil)

	report, err := f.p.ValidateZPADateTimes(newDiscardReporter())
	expectFindings(t, report, err)
}

func TestValidateZPAShorterName(t *testing.T) {
	for in, want := range map[string]string{
		"Muster, Anna": "Muster, A.",
		"Muster,Anna":  "Muster, A.",
		"Muster, ":     "Muster",
		"Muster":       "Muster",
		"":             "",
		"A, B, C":      "A, B, C",
		"Öz, Ümit":     "Öz, Ü.", // the initial is a letter, not its first byte
	} {
		if got := shorterName(in); got != want {
			t.Errorf("shorterName(%q) = %q, want %q", in, got, want)
		}
	}
	if !roomNameOK("ONLINE_2", "ONLINE") || !roomNameOK("R1.001", "R1.001") || roomNameOK("R1.001", "R1.002") || roomNameOK("ONLINE", "R1.001") {
		t.Error("roomNameOK")
	}
}

// An exam marked "do not publish" is never uploaded (UploadPlan skips it), so the
// ZPA has no date for it. That is what was asked for, not a difference.
func TestValidateZPADateTimesDoNotPublish(t *testing.T) {
	f := newWinterVFix(t)
	e100 := zpaExam(100, "Analysis", "IF")
	f.zpa([]*model.ZPAExam{e100})
	c := &model.Constraints{Ancode: 100, DoNotPublish: true}
	f.constraints(100, c)
	f.assembledWith(asm(e100, c))
	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.fakeZPA([]*model.ZPAExam{zpaDated(100, "Analysis", "-", "-")}, nil)

	report, err := f.p.ValidateZPADateTimes(newDiscardReporter())
	expectFindings(t, report, err)
}

// seedZPARoomsFixture: 100 planned Monday 08:30 in R1.001 (two students) with an
// online room, 9001 an external exam with a room of ours, 103 marked "do not
// publish" with a room.
func seedZPARoomsFixture(t *testing.T) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	e100, e103 := zpaExam(100, "Analysis", "IF"), zpaExam(103, "Intern", "IF")
	f.zpa([]*model.ZPAExam{e100, e103})
	f.external(9001, "Fremd")
	dnp := &model.Constraints{Ancode: 103, DoNotPublish: true}
	f.constraints(103, dnp)
	ext, err := f.pg.ExternalExam(f.ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	f.assembledWith(asm(e100, nil), asm(e103, dnp), asm(ext, &model.Constraints{NotPlannedByMe: true}))
	start := f.at(2027, 1, 25, 8, 30)
	f.plan(100, start, false)
	f.plan(103, start, false)
	f.plan(9001, start, false)
	f.room("R1.001", false)
	f.room("R1.002", false)
	f.room("ONLINE_1", false)
	f.plannedRooms(
		f.seat(100, "R1.001", "00000001", "00000002"),
		f.seat(100, "ONLINE_1", "00000003"),
		f.seat(103, "R1.002", "00000004"),
		f.seat(9001, "R1.002", "00000005"),
	)
	return f
}

func zpaPlanned(ancode int, room string, number int) *zpa.PlannedExam {
	return &zpa.PlannedExam{Ancode: ancode, Module: "Analysis", MainExamer: "Prüfer, Test", Number: number,
		Date: "2027-01-25", Starttime: "08:30:00", RoomName: room, Duration: 90}
}

func TestValidateZPARoomsClean(t *testing.T) {
	f := seedZPARoomsFixture(t)
	f.fakeZPA(nil, []*zpa.PlannedExam{zpaPlanned(100, "R1.001", 2), zpaPlanned(100, "ONLINE", 1)})

	report, err := f.p.ValidateZPARooms(newDiscardReporter())
	expectFindings(t, report, err)
}

func TestValidateZPARoomsMissing(t *testing.T) {
	f := seedZPARoomsFixture(t)
	wrongDuration := zpaPlanned(100, "ONLINE", 1)
	wrongDuration.Duration = 60
	f.fakeZPA(nil, []*zpa.PlannedExam{zpaPlanned(100, "R1.001", 1), wrongDuration})

	report, err := f.p.ValidateZPARooms(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "Raum R1.001 für 100."),
		errAt(100, "Raum ONLINE_1 für 100."),
	)
}

// The invigilators of the fixture: Prof. Muster in R1.001, Dr. Beispiel as reserve.
func (f *vfix) invigilators() {
	f.t.Helper()
	if err := f.pg.CacheTeachers([]*model.Teacher{
		{ID: 1, Shortname: "Muster, Anna", Fullname: "Anna Muster"},
		{ID: 2, Shortname: "Beispiel, Bob", Fullname: "Bob Beispiel"},
	}, "2026 WS"); err != nil {
		f.t.Fatal(err)
	}
	start := f.at(2027, 1, 25, 8, 30)
	if err := f.pg.AddInvigilationAt(f.ctx, "R1.001", start, 1); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pg.AddInvigilationAt(f.ctx, "reserve", start, 2); err != nil {
		f.t.Fatal(err)
	}
}

func zpaInvigilated(ancode int, room, supervisor, reserve string) *zpa.PlannedExam {
	pe := zpaPlanned(ancode, room, 1)
	pe.Supervisor, pe.ReserveSupervisor = supervisor, reserve
	return pe
}

// seedZPAInvigilatorsFixture: 100 planned Monday 08:30 in R1.001, 101 assembled but
// not planned yet, 103 "do not publish" and the external 9001 in R1.002.
func seedZPAInvigilatorsFixture(t *testing.T) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	e100, e101, e103 := zpaExam(100, "Analysis", "IF"), zpaExam(101, "Algebra", "IF"), zpaExam(103, "Intern", "IF")
	f.zpa([]*model.ZPAExam{e100, e101, e103})
	f.external(9001, "Fremd")
	dnp := &model.Constraints{Ancode: 103, DoNotPublish: true}
	f.constraints(103, dnp)
	ext, err := f.pg.ExternalExam(f.ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	f.assembledWith(asm(e100, nil), asm(e101, nil), asm(e103, dnp), asm(ext, &model.Constraints{NotPlannedByMe: true}))
	start := f.at(2027, 1, 25, 8, 30)
	f.plan(100, start, false)
	f.plan(103, start, false)
	f.plan(9001, start, false)
	f.room("R1.001", false)
	f.room("R1.002", false)
	f.plannedRooms(
		f.seat(100, "R1.001", "00000001"),
		f.seat(103, "R1.002", "00000004"),
		f.seat(9001, "R1.002", "00000005"),
	)
	return f
}

func TestValidateZPAInvigilatorsClean(t *testing.T) {
	f := seedZPAInvigilatorsFixture(t)
	f.invigilators()
	f.fakeZPA(nil, []*zpa.PlannedExam{zpaInvigilated(100, "R1.001", "Muster, A.", "Beispiel, B.")})

	report, err := f.p.ValidateZPAInvigilators(newDiscardReporter())
	expectFindings(t, report, err)
}

func TestValidateZPAInvigilatorsDifferences(t *testing.T) {
	f := seedZPAInvigilatorsFixture(t)
	f.invigilators()
	f.fakeZPA(nil, []*zpa.PlannedExam{zpaInvigilated(100, "R1.001", "Anders, C.", "Beispiel, B.")})

	report, err := f.p.ValidateZPAInvigilators(newDiscardReporter())
	expectFindings(t, report, err, errAt(100, "Im ZPA steht als Aufsicht Anders, C., in Plexams ist Muster, A. eingeteilt"))
}

// Before the invigilation is planned there is nobody to compare with: the ZPA
// still has its old supervisor, plexams has none.
func TestValidateZPAInvigilatorsWithoutInvigilation(t *testing.T) {
	f := seedZPAInvigilatorsFixture(t)
	f.fakeZPA(nil, []*zpa.PlannedExam{zpaInvigilated(100, "R1.001", "Muster, A.", "Beispiel, B.")})

	report, err := f.p.ValidateZPAInvigilators(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "Im ZPA steht als Reserveaufsicht Beispiel, B., in Plexams ist niemand eingeteilt"),
		errAt(100, "Im ZPA steht als Aufsicht Muster, A., in Plexams ist niemand eingeteilt"),
	)
}
