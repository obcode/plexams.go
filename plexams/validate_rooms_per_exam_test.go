package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsPerExam: every registered student has a seat,
// the rooms satisfy the exam's room constraints, and NTAs entitled to a room of their
// own sit alone.

func TestRoomsPerExamSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	if r := run(t, f.p.ValidateRoomsPerExam); !r.Skipped {
		t.Errorf("want skipped without planned rooms")
	}
}

func TestRoomsPerExamEveryStudentHasASeat(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	t.Run("all seated over two rooms", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.room("R1.002", 30)
		f.exam(100, &start, 90, mtknrs(1, 40)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), pr(100, "R1.002", 90, mtknrs(31, 10)...))
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
	t.Run("one registration without a seat", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 31)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...))
		r := run(t, f.p.ValidateRoomsPerExam)
		wantCounts(t, r, 1, 0)
		got := wantN(t, r, 1, model.ValidationLevelError, "00000031", "keinen Platz")
		if len(got) == 1 && (got[0].StudentMtknr == nil || *got[0].StudentMtknr != "00000031") {
			t.Errorf("StudentMtknr = %v, want 00000031", got[0].StudentMtknr)
		}
	})
	t.Run("seated in another exam's room does not count", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.room("R1.002", 30)
		f.exam(100, &start, 90, mtknrs(1, 2)...)
		f.exam(101, &start, 90, mtknrs(101, 2)...)
		f.plan(pr(100, "R1.001", 90, "00000001"), pr(101, "R1.002", 90, "00000002", "00000101", "00000102"))
		wantN(t, run(t, f.p.ValidateRoomsPerExam), 1, model.ValidationLevelError, "00000002", "keinen Platz")
	})
	t.Run("exam without a time is not checked", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 2)...)
		f.exam(101, nil, 90, mtknrs(101, 2)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 2)...))
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
	t.Run("exam not planned by me is not checked", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 2)...)
		f.exam(101, &start, 90, mtknrs(101, 2)...)
		f.constraints(101, &model.Constraints{NotPlannedByMe: true})
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 2)...))
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
}

func TestRoomsPerExamRoomConstraints(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	cases := []struct {
		name string
		rc   *model.RoomConstraints
		room func(*model.Room)
		errs int
		want string
	}{
		{"allowed room", &model.RoomConstraints{AllowedRooms: []string{"R1.002", "R1.001"}}, nil, 0, ""},
		{"room not allowed", &model.RoomConstraints{AllowedRooms: []string{"R1.002"}}, nil, 1, "erlaubt sind laut Vorgabe aber nur: R1.002"},
		{"EXaHM room", &model.RoomConstraints{Exahm: true}, exahmRoom, 0, ""},
		{"EXaHM needed, ordinary room", &model.RoomConstraints{Exahm: true}, nil, 1, "einen EXaHM-Raum"},
		{"SEB room", &model.RoomConstraints{Seb: true}, sebRoom, 0, ""},
		{"SEB needed, EXaHM room", &model.RoomConstraints{Seb: true}, exahmRoom, 1, "einen SEB-Raum"},
		{"lab", &model.RoomConstraints{Lab: true}, labRoom, 0, ""},
		{"lab needed, ordinary room", &model.RoomConstraints{Lab: true}, nil, 1, "ein Labor"},
		{"sockets in a lab", &model.RoomConstraints{PlacesWithSocket: true}, labRoom, 0, ""},
		{"sockets", &model.RoomConstraints{PlacesWithSocket: true}, func(r *model.Room) { r.PlacesWithSocket = true }, 0, ""},
		{"sockets needed, ordinary room", &model.RoomConstraints{PlacesWithSocket: true}, nil, 1, "Plätze mit Steckdose"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRoomFixture(t, roomGridSlots()...)
			mods := []func(*model.Room){}
			if c.room != nil {
				mods = append(mods, c.room)
			}
			f.room("R1.001", 30, mods...)
			f.room("R1.002", 30)
			f.exam(100, &start, 90, mtknrs(1, 10)...)
			f.constraints(100, &model.Constraints{RoomConstraints: c.rc})
			f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
			r := run(t, f.p.ValidateRoomsPerExam)
			wantCounts(t, r, c.errs, 0)
			if c.want != "" {
				wantN(t, r, 1, model.ValidationLevelError, "R1.001", c.want)
			}
		})
	}
}

// ntaFixture plans exam 100 at start with 20 students in R1.001 and an NTA
// (00000021, own room) in R1.009.
func ntaFixture(t *testing.T, start time.Time) *roomFixture {
	t.Helper()
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.room("R1.009", 5, handicapRoom)
	f.exam(100, &start, 90, mtknrs(1, 21)...)
	f.nta("00000021", true, 100)
	return f
}

func TestRoomsPerExamNtaRoomAlone(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	t.Run("alone in the own room", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 20)...), ntaRoom(100, "R1.009", 113, "00000021"))
		r := run(t, f.p.ValidateRoomsPerExam)
		wantClean(t, r)
		if r.InfoCount != 0 {
			t.Errorf("want no infos:\n%s", dumpFindings(r))
		}
	})
	t.Run("another student in the own room", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 19)...), ntaRoom(100, "R1.009", 113, "00000021", "00000020"))
		r := run(t, f.p.ValidateRoomsPerExam)
		wantCounts(t, r, 1, 0)
		got := wantN(t, r, 1, model.ValidationLevelError, "NTA 00000021", "nicht allein", "R1.009")
		if len(got) == 1 && (got[0].Code == nil || *got[0].Code != FindingNTARoomNotAlone) {
			t.Errorf("Code = %v, want %s", got[0].Code, FindingNTARoomNotAlone)
		}
	})
	t.Run("not alone, but waived", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 19)...), ntaRoom(100, "R1.009", 113, "00000021", "00000020"))
		if err := f.pg.AddNtaRoomAloneWaiver(f.ctx, &model.NtaRoomAloneWaiver{Mtknr: "00000021", Ancode: 100, Reason: "möchte nicht allein sitzen"}); err != nil {
			t.Fatal(err)
		}
		r := run(t, f.p.ValidateRoomsPerExam)
		wantClean(t, r)
		got := wantN(t, r, 1, model.ValidationLevelInfo, "verzichtet", "möchte nicht allein sitzen")
		if len(got) == 1 && (got[0].Code == nil || *got[0].Code != FindingNTARoomWaived) {
			t.Errorf("Code = %v, want %s", got[0].Code, FindingNTARoomWaived)
		}
	})
	t.Run("a waiver for another exam does not count", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.exam(101, tp(start.Add(2*time.Hour)), 90, "00000021")
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 19)...), ntaRoom(100, "R1.009", 113, "00000021", "00000020"))
		if err := f.pg.AddNtaRoomAloneWaiver(f.ctx, &model.NtaRoomAloneWaiver{Mtknr: "00000021", Ancode: 101, Reason: "nur in 101"}); err != nil {
			t.Fatal(err)
		}
		wantN(t, run(t, f.p.ValidateRoomsPerExam), 1, model.ValidationLevelError, "NTA 00000021", "nicht allein")
	})
	t.Run("an NTA without own-room entitlement may share", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 21)...)
		f.nta("00000021", false, 100)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 21)...))
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
}

// The NTA's own room must not be used by another exam at the same time either.
func TestRoomsPerExamNtaRoomSharedWithAnotherExam(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := ntaFixture(t, start)
	f.exam(101, &start, 60, mtknrs(101, 2)...)
	f.plan(
		pr(100, "R1.001", 90, mtknrs(1, 20)...),
		ntaRoom(100, "R1.009", 113, "00000021"),
		pr(101, "R1.009", 60, mtknrs(101, 2)...),
	)
	r := run(t, f.p.ValidateRoomsPerExam)
	wantCounts(t, r, 1, 0)
	got := wantN(t, r, 1, model.ValidationLevelError, "NTA 00000021", "nicht allein", "R1.009")
	if len(got) == 1 && (got[0].Code == nil || *got[0].Code != FindingNTARoomNotAlone) {
		t.Errorf("Code = %v, want %s", got[0].Code, FindingNTARoomNotAlone)
	}

	t.Run("an empty reserve room of another exam is fine", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.exam(101, &start, 60, mtknrs(101, 2)...)
		f.room("R1.002", 30)
		f.plan(
			pr(100, "R1.001", 90, mtknrs(1, 20)...),
			ntaRoom(100, "R1.009", 113, "00000021"),
			pr(101, "R1.002", 60, mtknrs(101, 2)...),
			reserve(101, "R1.009", 60),
		)
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
	t.Run("the same room at the next start is fine", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.exam(101, tp(start.Add(2*time.Hour)), 60, mtknrs(101, 2)...)
		f.plan(
			pr(100, "R1.001", 90, mtknrs(1, 20)...),
			ntaRoom(100, "R1.009", 113, "00000021"),
			pr(101, "R1.009", 60, mtknrs(101, 2)...),
		)
		wantClean(t, run(t, f.p.ValidateRoomsPerExam))
	})
}

// An NTA entitled to an own room who sits in an ordinary room with the others (no
// room of their own planned, e.g. pre-planned by hand or the NTA was entered after
// the room generation) does not sit alone.
func TestRoomsPerExamNtaWithoutOwnRoomSitsWithOthers(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := ntaFixture(t, start)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 21)...))
	r := run(t, f.p.ValidateRoomsPerExam)
	wantCounts(t, r, 1, 0)
	wantN(t, r, 1, model.ValidationLevelError, "NTA 00000021", "nicht allein", "R1.001")

	t.Run("not seated at all: only the missing seat", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 20)...))
		r := run(t, f.p.ValidateRoomsPerExam)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "00000021", "keinen Platz")
	})
	t.Run("waived", func(t *testing.T) {
		f := ntaFixture(t, start)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 21)...))
		if err := f.pg.AddNtaRoomAloneWaiver(f.ctx, &model.NtaRoomAloneWaiver{Mtknr: "00000021", Ancode: 100, Reason: "Verzicht"}); err != nil {
			t.Fatal(err)
		}
		r := run(t, f.p.ValidateRoomsPerExam)
		wantClean(t, r)
		wantN(t, r, 1, model.ValidationLevelInfo, "verzichtet")
	})
	t.Run("in an ordinary EXaHM room with others: no R-building hint", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30, exahmRoom)
		f.exam(100, &start, 90, mtknrs(1, 21)...)
		f.nta("00000021", true, 100)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 21)...))
		r := run(t, f.p.ValidateRoomsPerExam)
		wantCounts(t, r, 1, 0)
		if n := len(matching(r, model.ValidationLevelInfo, "T3.021")); n != 0 {
			t.Errorf("unexpected hint to book T3.021 for an NTA sitting with others:\n%s", dumpFindings(r))
		}
	})
}

// An NTA alone in an own (R-building) EXaHM room gets a hint to book T3.021 instead.
func TestRoomsPerExamNtaInOwnExahmRoomGetsHint(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30, exahmRoom)
	f.room("R1.011", 30, exahmRoom)
	f.exam(100, &start, 90, mtknrs(1, 21)...)
	f.nta("00000021", true, 100)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 20)...), ntaRoom(100, "R1.011", 113, "00000021"))
	r := run(t, f.p.ValidateRoomsPerExam)
	wantClean(t, r)
	wantN(t, r, 1, model.ValidationLevelInfo, "R1.011", "T3.021")
}
