package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// seedRoomsFixture: exams 100 and 101 (IF) planned on Monday 08:30; students
// 00000001-00000003 registered for 100, 00000004 for 101; 00000003 has an NTA with a
// room of their own. Rooms R1.001-R1.003 active, R0.009 deactivated.
func seedRoomsFixture(t *testing.T) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")})
	f.primussExams("IF", 100, 101)
	f.primussRegs(
		reg{"IF", 100, "00000001", "IF"},
		reg{"IF", 100, "00000002", "IF"},
		reg{"IF", 100, "00000003", "IF"},
		reg{"IF", 101, "00000004", "IF"},
	)
	f.nta(&model.NTA{Name: "Muster, Erika", Mtknr: "00000003", Compensation: "25% Zeitverlängerung, eigener Raum",
		DeltaDurationPercent: 25, NeedsRoomAlone: true, Program: "IF"})
	f.prepare()
	f.assembled(100, 101)
	start := f.at(2027, 1, 25, 8, 30)
	f.plan(100, start, false)
	f.plan(101, start, false)
	for _, r := range []string{"R1.001", "R1.002", "R1.003"} {
		f.room(r, false)
	}
	f.room("R0.009", true)
	return f
}

func (f *vfix) monday() *model.PlannedRoom {
	start := f.at(2027, 1, 25, 8, 30)
	return &model.PlannedRoom{Starttime: &start, Duration: 90, StudentsInRoom: []string{}}
}

func (f *vfix) seat(ancode int, room string, mtknrs ...string) *model.PlannedRoom {
	pr := f.monday()
	pr.Ancode, pr.RoomName = ancode, room
	pr.StudentsInRoom = append(pr.StudentsInRoom, mtknrs...)
	return pr
}

// A room plan as the generator writes it: nothing to report.
func TestValidateDBRoomsClean(t *testing.T) {
	f := seedRoomsFixture(t)
	nta := "00000003"
	ntaRoom := f.seat(100, "R1.002", "00000003")
	ntaRoom.NtaMtknr, ntaRoom.Duration, ntaRoom.HandicapRoomAlone = &nta, 113, true
	reserve := f.seat(100, "R1.003")
	reserve.Reserve = true
	f.plannedRooms(
		f.seat(100, "R1.001", "00000001", "00000002"),
		ntaRoom,
		reserve,
		f.seat(101, "R1.001", "00000004"),
	)

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err)
}

func TestValidateDBRoomsDeactivatedRoom(t *testing.T) {
	f := seedRoomsFixture(t)
	f.plannedRooms(f.seat(100, "R0.009", "00000001", "00000002", "00000003"))

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "R0.009 (Ancode 100) ist in den Stammdaten deaktiviert"))
	if r := report.Findings[0].Room; r == nil || *r != "R0.009" {
		t.Errorf("room = %v, want R0.009", r)
	}
}

func TestValidateDBRoomsReserveWithStudents(t *testing.T) {
	f := seedRoomsFixture(t)
	reserve := f.seat(100, "R1.003", "00000002")
	reserve.Reserve = true
	f.plannedRooms(f.seat(100, "R1.001", "00000001", "00000003"), reserve)

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "Reserveraum R1.003"))
}

func TestValidateDBRoomsDeactivatedNta(t *testing.T) {
	f := seedRoomsFixture(t)
	nta := "00000003"
	ntaRoom := f.seat(100, "R1.002", "00000003")
	ntaRoom.NtaMtknr = &nta
	f.plannedRooms(f.seat(100, "R1.001", "00000001", "00000002"), ntaRoom)
	if _, err := f.pg.SetNtaDeactivated(f.ctx, "00000003", true); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "inzwischen deaktiviert"))
}

// A room booked for an NTA student who sits elsewhere: the room of their own is
// wasted and the student is not in it.
func TestValidateDBRoomsNtaNotInTheirRoom(t *testing.T) {
	f := seedRoomsFixture(t)
	nta := "00000003"
	ntaRoom := f.seat(100, "R1.002", "00000002")
	ntaRoom.NtaMtknr = &nta
	f.plannedRooms(f.seat(100, "R1.001", "00000001", "00000003"), ntaRoom)

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "Matrikelnummer 00000003 eingeplant, die Person sitzt aber nicht in diesem Raum"))
}

// A student seated for an exam they are not registered for (for instance after a
// re-import of the registrations), and a student with two seats for one exam.
func TestValidateDBRoomsSeatedStudents(t *testing.T) {
	f := seedRoomsFixture(t)
	f.plannedRooms(
		f.seat(100, "R1.001", "00000001", "00000002", "00000004"), // 04 is registered for 101 only
		f.seat(100, "R1.002", "00000003", "00000001"),             // 01 seated twice
		f.seat(101, "R1.003", "00000004"),
	)

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(100, "00000004 hat einen Platz in Raum R1.001"),
		errAt(100, "00000001 hat für die Prüfung mit Ancode 100 zwei Plätze"),
	)
}

// Before the registrations are prepared, there is nothing to compare seats with.
func TestValidateDBRoomsWithoutPreparedRegistrations(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.room("R1.001", false)
	f.plannedRooms(f.seat(100, "R1.001", "00000001"))

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err)
}

// A follower exam (sameTimeAndRoomAs) and an external exam get rooms without
// students; that is no finding.
func TestValidateDBRoomsRoomsWithoutStudents(t *testing.T) {
	f := seedRoomsFixture(t)
	f.external(9001, "Fremd")
	f.plan(9001, f.at(2027, 1, 25, 8, 30), true)
	f.plannedRooms(
		f.seat(100, "R1.001", "00000001", "00000002", "00000003"),
		f.seat(101, "R1.001"),
		f.seat(9001, "R1.002"),
	)

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err)
}

// The room plan of an exam whose registrations are all gone (the exam lost its
// Primuss connection after the rooms were generated): every seated student is
// someone who is not registered.
func TestValidateDBRoomsExamWithoutRegistrations(t *testing.T) {
	f := seedRoomsFixture(t)
	f.plannedRooms(f.seat(101, "R1.001", "00000004"))

	// the registrations for 101 disappear from Primuss
	f.primussRegs(
		reg{"IF", 100, "00000001", "IF"},
		reg{"IF", 100, "00000002", "IF"},
		reg{"IF", 100, "00000003", "IF"},
	)
	f.prepare()

	report, err := f.p.ValidateDBRooms(newDiscardReporter())
	expectFindings(t, report, err, warnAt(101, "00000004 hat einen Platz in Raum R1.001"))
}
