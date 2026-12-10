package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsTimeDistance: two uses of a room need the
// turnaround (timelagMin, default 15 min) between them, widened by an exam's extra
// Vorlauf/Nachlauf.

// twoExamsInRoom plans exam 100 (first, firstDur minutes) and exam 101 (second, 60
// minutes) in R1.001.
func twoExamsInRoom(t *testing.T, first time.Time, firstDur int, second time.Time) *roomFixture {
	t.Helper()
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, &first, firstDur, mtknrs(1, 10)...)
	f.exam(101, &second, 60, mtknrs(101, 10)...)
	f.plan(pr(100, "R1.001", firstDur, mtknrs(1, 10)...), pr(101, "R1.001", 60, mtknrs(101, 10)...))
	return f
}

func TestRoomsTimeDistanceSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	if r := run(t, f.p.ValidateRoomsTimeDistance); !r.Skipped {
		t.Errorf("want skipped without planned rooms")
	}
}

func TestRoomsTimeDistanceBoundary(t *testing.T) {
	useBerlin(t)
	first := lt(time.January, 25, 8, 30)
	next := lt(time.January, 25, 10, 30)
	cases := []struct {
		name     string
		first    time.Time
		firstDur int
		second   time.Time
		errs     int
		want     string
	}{
		{"usual grid, 30 min apart", first, 90, next, 0, ""},
		{"exactly the turnaround", first, 105, next, 0, ""},
		{"one minute short", first, 106, next, 1, "Dazwischen liegen 14 Minuten, nötig sind 15"},
		{"back to back", first, 120, next, 1, "Dazwischen liegen 0 Minuten"},
		{"off-grid 10:15 after 08:30+90", first, 90, lt(time.January, 25, 10, 15), 0, ""},
		{"off-grid 10:14 after 08:30+90", first, 90, lt(time.January, 25, 10, 14), 1, "nötig sind 15"},
		{"overlapping off-grid start", first, 90, lt(time.January, 25, 9, 0), 1, "die nächste beginnt um 09:00"},
		{"next day", lt(time.January, 25, 14, 30), 240, lt(time.January, 26, 8, 30), 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := twoExamsInRoom(t, c.first, c.firstDur, c.second)
			r := run(t, f.p.ValidateRoomsTimeDistance)
			wantCounts(t, r, c.errs, 0)
			if c.want != "" {
				got := wantN(t, r, 1, model.ValidationLevelError, "R1.001", c.want)
				if len(got) == 1 && (got[0].Starttime == nil || !got[0].Starttime.Equal(c.second)) {
					t.Errorf("finding starttime = %v, want the second exam's %v", got[0].Starttime, c.second)
				}
			}
		})
	}
}

func TestRoomsTimeDistanceConfiguredTimelag(t *testing.T) {
	useBerlin(t)
	f := twoExamsInRoom(t, lt(time.January, 25, 8, 30), 90, lt(time.January, 25, 10, 30))
	f.p.semesterConfig.TimelagMin = 30
	wantClean(t, run(t, f.p.ValidateRoomsTimeDistance))
	f.p.semesterConfig.TimelagMin = 31
	wantN(t, run(t, f.p.ValidateRoomsTimeDistance), 1, model.ValidationLevelError, "Dazwischen liegen 30 Minuten, nötig sind 31")
}

// Exams sharing a room at the same start and exams in different rooms need no gap.
func TestRoomsTimeDistanceSharedStartAndOtherRooms(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.room("R1.002", 30)
	f.exam(100, &start, 90, mtknrs(1, 10)...)
	f.exam(101, &start, 120, mtknrs(101, 10)...)
	f.exam(102, tp(start.Add(2*time.Hour)), 90, mtknrs(201, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...), pr(101, "R1.001", 120, mtknrs(101, 10)...), pr(102, "R1.002", 90, mtknrs(201, 10)...))
	wantClean(t, run(t, f.p.ValidateRoomsTimeDistance))

	t.Run("the longer exam at a shared start decides", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 10)...)
		f.exam(101, &start, 120, mtknrs(101, 10)...)
		f.exam(102, tp(start.Add(2*time.Hour)), 90, mtknrs(201, 10)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...), pr(101, "R1.001", 120, mtknrs(101, 10)...), pr(102, "R1.001", 90, mtknrs(201, 10)...))
		wantN(t, run(t, f.p.ValidateRoomsTimeDistance), 1, model.ValidationLevelError, "R1.001", "Dazwischen liegen 0 Minuten")
	})
}

// An NTA's time extension occupies the room longer.
func TestRoomsTimeDistanceNtaExtension(t *testing.T) {
	useBerlin(t)
	first := lt(time.January, 25, 8, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.009", 5, handicapRoom)
	f.exam(100, &first, 90, mtknrs(1, 1)...)
	f.exam(101, tp(first.Add(2*time.Hour)), 90, mtknrs(101, 1)...)
	f.nta("00000001", true, 100)
	f.plan(ntaRoom(100, "R1.009", 113, "00000001"), pr(101, "R1.009", 90, "00000101"))
	wantN(t, run(t, f.p.ValidateRoomsTimeDistance), 1, model.ValidationLevelError, "R1.009", "Dazwischen liegen 7 Minuten")
}

// A larger Vorlauf of the next exam or Nachlauf of the previous one widens the gap.
func TestRoomsTimeDistanceExtraBuffers(t *testing.T) {
	useBerlin(t)
	first := lt(time.January, 25, 8, 30)
	next := lt(time.January, 25, 10, 30)
	cases := []struct {
		name      string
		ancode    int
		rc        *model.RoomConstraints
		errs      int
		wantGapOf string
	}{
		{"Vorlauf 45 of the next exam", 101, &model.RoomConstraints{PreExamMinutes: intPtr(45)}, 1, "nötig sind 45"},
		{"Vorlauf 30 of the next exam fits exactly", 101, &model.RoomConstraints{PreExamMinutes: intPtr(30)}, 0, ""},
		{"Nachlauf 31 of the previous exam", 100, &model.RoomConstraints{PostExamMinutes: intPtr(31)}, 1, "nötig sind 31"},
		{"Vorlauf of the previous exam does not matter", 100, &model.RoomConstraints{PreExamMinutes: intPtr(60)}, 0, ""},
		{"a buffer below the default is ignored", 101, &model.RoomConstraints{PreExamMinutes: intPtr(5)}, 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := twoExamsInRoom(t, first, 90, next)
			f.constraints(c.ancode, &model.Constraints{RoomConstraints: c.rc})
			r := run(t, f.p.ValidateRoomsTimeDistance)
			wantCounts(t, r, c.errs, 0)
			if c.wantGapOf != "" {
				wantN(t, r, 1, model.ValidationLevelError, "Dazwischen liegen 30 Minuten", c.wantGapOf)
			}
		})
	}
}

// A long exam overlapping two later ones: every later use that collides with it is
// reported, not only the directly following one.
func TestRoomsTimeDistanceLongExamOverlapsSeveral(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 300, mtknrs(1, 10)...) // until 13:30
	f.exam(101, tp(lt(time.January, 25, 10, 30)), 60, mtknrs(101, 10)...)
	f.exam(102, tp(lt(time.January, 25, 12, 30)), 60, mtknrs(201, 10)...)
	f.plan(pr(100, "R1.001", 300, mtknrs(1, 10)...), pr(101, "R1.001", 60, mtknrs(101, 10)...), pr(102, "R1.001", 60, mtknrs(201, 10)...))
	r := run(t, f.p.ValidateRoomsTimeDistance)
	wantCounts(t, r, 2, 0)
	wantN(t, r, 1, model.ValidationLevelError, "die nächste beginnt um 10:30")
	wantN(t, r, 1, model.ValidationLevelError, "die nächste beginnt um 12:30")
}

// Durations are absolute: the night of the switch to summer time changes nothing.
func TestRoomsTimeDistanceAcrossDSTSwitch(t *testing.T) {
	useBerlin(t)
	fri := lt(time.March, 26, 14, 30)
	mon := lt(time.March, 29, 8, 30)
	f := newRoomFixture(t, fri, mon, mon.Add(2*time.Hour))
	f.room("R1.001", 30)
	f.exam(100, &fri, 90, mtknrs(1, 10)...)
	f.exam(101, &mon, 105, mtknrs(101, 10)...)
	f.exam(102, tp(mon.Add(2*time.Hour)), 90, mtknrs(201, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...), pr(101, "R1.001", 105, mtknrs(101, 10)...), pr(102, "R1.001", 90, mtknrs(201, 10)...))
	wantClean(t, run(t, f.p.ValidateRoomsTimeDistance))
}
