package plexams

import (
	"fmt"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/anny"
)

// Database-backed tests for ValidateConstraints: every check must find the problem
// and must stay quiet when the plan honours the constraint. The exam period of the
// fixture is Mon 2027-01-25 .. Fri 2027-02-12, grid 08:30/10:30/12:30/14:30/16:30.

func TestValidateConstraintsSkipsWithoutPlan(t *testing.T) {
	f := newValFixture(t)
	if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, false); err != nil {
		t.Fatal(err)
	}
	r := runConstraints(t, f)
	if !r.Skipped {
		t.Errorf("want a skipped report without a generated plan, got %+v", r)
	}
}

// An excluded day must be matched by calendar date, whatever wall-clock time the GUI
// or an old import stored it with.
func TestValidateConstraintsExcludedDayStorageVariants(t *testing.T) {
	examDay := bt(2027, 1, 27, 10, 30)
	variants := map[string]time.Time{
		"noon (GUI)":               bt(2027, 1, 27, 12, 0),
		"local midnight":           bt(2027, 1, 27, 0, 0),
		"midnight UTC":             time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC),
		"23:00 UTC the day before": time.Date(2027, 1, 26, 23, 0, 0, 0, time.UTC),
		"late evening local":       bt(2027, 1, 27, 23, 30),
	}
	for name, day := range variants {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.commit()
			f.constrain(100, &model.Constraints{ExcludeDays: []*time.Time{ptrTime(day)}})
			f.place(100, examDay)

			r := runConstraints(t, f)
			wantLevels(t, r, 1, 0, 0)
			wantFinding(t, r, model.ValidationLevelError, "Sperrtag")
		})
	}
}

func TestValidateConstraintsExcludedDayNeighboursAreFine(t *testing.T) {
	for name, examDay := range map[string]time.Time{
		"day before, last slot": bt(2027, 1, 26, 16, 30),
		"day after, first slot": bt(2027, 1, 28, 8, 30),
	} {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.commit()
			f.constrain(100, &model.Constraints{ExcludeDays: []*time.Time{
				ptrTime(bt(2027, 1, 27, 12, 0)),
			}})
			f.place(100, examDay)
			wantLevels(t, runConstraints(t, f), 0, 0, 0)
		})
	}
}

func TestValidateConstraintsSeveralExcludedDays(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.commit()
	excluded := []*time.Time{
		ptrTime(bt(2027, 1, 25, 12, 0)),
		ptrTime(bt(2027, 1, 27, 12, 0)),
		ptrTime(bt(2027, 2, 1, 12, 0)),
	}
	for _, a := range []int{100, 101, 102} {
		f.constrain(a, &model.Constraints{ExcludeDays: excluded})
	}
	f.place(100, bt(2027, 1, 27, 14, 30)) // second excluded day
	f.place(101, bt(2027, 2, 1, 8, 30))   // third excluded day
	f.place(102, bt(2027, 1, 26, 10, 30)) // between the excluded days

	r := runConstraints(t, f)
	wantLevels(t, r, 2, 0, 0)
	if len(findingsFor(r, 100)) != 1 || len(findingsFor(r, 101)) != 1 || len(findingsFor(r, 102)) != 0 {
		t.Errorf("want one finding each for 100 and 101, none for 102%s", dumpFindings(r))
	}
}

func TestValidateConstraintsPossibleDays(t *testing.T) {
	possible := []*time.Time{
		ptrTime(bt(2027, 2, 3, 12, 0)),                        // GUI noon
		ptrTime(time.Date(2027, 2, 4, 0, 0, 0, 0, time.UTC)),  // midnight UTC
		ptrTime(time.Date(2027, 2, 4, 23, 0, 0, 0, time.UTC)), // local midnight of 02-05 as UTC
	}
	cases := []struct {
		name   string
		start  time.Time
		errors int
	}{
		{"first possible day", bt(2027, 2, 3, 8, 30), 0},
		{"second possible day", bt(2027, 2, 4, 16, 30), 0},
		{"third possible day (stored 23:00 UTC the day before)", bt(2027, 2, 5, 10, 30), 0},
		{"day before the possible days", bt(2027, 2, 2, 16, 30), 1},
		{"day after the possible days", bt(2027, 2, 8, 8, 30), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.commit()
			f.constrain(100, &model.Constraints{PossibleDays: possible})
			f.place(100, c.start)
			r := runConstraints(t, f)
			wantLevels(t, r, c.errors, 0, 0)
			if c.errors > 0 {
				// the message lists the possible days with the right dates
				wantFinding(t, r, model.ValidationLevelError, "Mi 03.02., Do 04.02., Fr 05.02.")
			}
		})
	}
}

func TestValidateConstraintsFixedTime(t *testing.T) {
	fixed := bt(2027, 2, 2, 10, 30)
	cases := []struct {
		name   string
		fixed  time.Time
		start  time.Time
		errors int
	}{
		{"exactly at the fixed time", fixed, fixed, 0},
		{"fixed time stored in UTC", fixed.UTC(), fixed, 0},
		{"same day, other slot", fixed, bt(2027, 2, 2, 12, 30), 1},
		{"same time, other day", fixed, bt(2027, 2, 3, 10, 30), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.commit()
			f.constrain(100, &model.Constraints{FixedTime: ptrTime(c.fixed)})
			f.place(100, c.start)
			r := runConstraints(t, f)
			wantLevels(t, r, c.errors, 0, 0)
			if c.errors > 0 {
				wantFinding(t, r, model.ValidationLevelError, "festen Termin")
			}
		})
	}
}

// A fixed day is met by any time on that date, however the day is stored.
func TestValidateConstraintsFixedDay(t *testing.T) {
	run := func(name string, fixedDay, planned time.Time, wantErrors int) {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.commit()
			f.constrain(100, &model.Constraints{FixedDay: ptrTime(fixedDay)})
			f.place(100, planned)
			r := runConstraints(t, f)
			wantLevels(t, r, wantErrors, 0, 0)
			if wantErrors > 0 {
				wantFinding(t, r, model.ValidationLevelError, "per Vorgabe auf Di 02.02. festgelegt")
			}
		})
	}
	planned := bt(2027, 2, 2, 10, 30)
	run("stored at noon", bt(2027, 2, 2, 12, 0), planned, 0)
	run("stored at local midnight", bt(2027, 2, 2, 0, 0), planned, 0)
	run("stored at midnight UTC", time.Date(2027, 2, 2, 0, 0, 0, 0, time.UTC), planned, 0)
	run("stored as local midnight in UTC", time.Date(2027, 2, 1, 23, 0, 0, 0, time.UTC), planned, 0)
	run("late in the evening", bt(2027, 2, 2, 12, 0), bt(2027, 2, 2, 18, 0), 0)
	run("another week", bt(2027, 2, 2, 12, 0), bt(2027, 2, 9, 10, 30), 1)
	run("the day before", bt(2027, 2, 2, 12, 0), bt(2027, 2, 1, 15, 0), 1)
	run("the day after", bt(2027, 2, 2, 12, 0), bt(2027, 2, 3, 8, 30), 1)
}

func TestValidateConstraintsSameSlot(t *testing.T) {
	t.Run("together", func(t *testing.T) {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 60)
		f.commit()
		f.constrain(100, &model.Constraints{SameSlot: []int{101}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		f.place(101, bt(2027, 1, 26, 10, 30))
		wantLevels(t, runConstraints(t, f), 0, 0, 0)
	})
	t.Run("apart", func(t *testing.T) {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 60)
		f.commit()
		f.constrain(100, &model.Constraints{SameSlot: []int{101}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		f.place(101, bt(2027, 1, 26, 12, 30))
		r := runConstraints(t, f)
		// reported once, from the exam that carries the constraint
		wantLevels(t, r, 1, 0, 0)
		wantFinding(t, r, model.ValidationLevelError, "soll zur selben Zeit liegen")
	})
	t.Run("one unplanned", func(t *testing.T) {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 60)
		f.commit()
		f.constrain(100, &model.Constraints{SameSlot: []int{101}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		r := runConstraints(t, f)
		wantLevels(t, r, 1, 0, 0)
		wantFinding(t, r, model.ValidationLevelError, "die zweite hat keinen Termin")
	})
	t.Run("unplanned partner planned by another faculty", func(t *testing.T) {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 60)
		f.commit()
		f.constrain(100, &model.Constraints{SameSlot: []int{101}})
		f.constrain(101, &model.Constraints{NotPlannedByMe: true, SameSlot: []int{100}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		wantLevels(t, runConstraints(t, f), 0, 0, 0)
	})
}

// Online exams carry no extra check: an online exam with no other constraints is fine,
// and its excluded days still count.
func TestValidateConstraintsOnline(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.commit()
	f.constrain(100, &model.Constraints{Online: true})
	f.constrain(101, &model.Constraints{Online: true, ExcludeDays: []*time.Time{ptrTime(bt(2027, 1, 28, 12, 0))}})
	f.place(100, bt(2027, 1, 28, 8, 30))
	f.place(101, bt(2027, 1, 28, 8, 30))
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	if len(findingsFor(r, 100)) != 0 {
		t.Errorf("online exam without constraints must not be reported%s", dumpFindings(r))
	}
}

// The exam period crosses the switch to summer time (Sun 2027-03-28): the grid after
// the switch is still 08:30 local, and days are still matched by local date.
func TestValidateConstraintsAcrossDSTSwitch(t *testing.T) {
	f := newValFixture(t)
	from, until := bt(2027, 3, 22, 0, 0), bt(2027, 4, 2, 0, 0)
	f.p.semesterConfig.From, f.p.semesterConfig.Until = from, until
	f.p.semesterConfig.Slots = gridSlots(from, until)
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.exam(103, 90)
	f.commit()
	// summer time: local midnight of 03-29 is 22:00 UTC on 03-28
	f.constrain(100, &model.Constraints{ExcludeDays: []*time.Time{ptrTime(time.Date(2027, 3, 28, 22, 0, 0, 0, time.UTC))}})
	f.constrain(101, &model.Constraints{ExcludeDays: []*time.Time{ptrTime(time.Date(2027, 3, 28, 22, 0, 0, 0, time.UTC))}})
	f.constrain(102, &model.Constraints{PossibleDays: []*time.Time{ptrTime(bt(2027, 3, 26, 12, 0)), ptrTime(bt(2027, 3, 29, 12, 0))}})
	f.constrain(103, &model.Constraints{FixedTime: ptrTime(bt(2027, 3, 29, 8, 30).UTC())})
	f.place(100, bt(2027, 3, 29, 8, 30))  // on the excluded day -> error
	f.place(101, bt(2027, 3, 26, 16, 30)) // Friday before -> fine
	f.place(102, bt(2027, 3, 29, 8, 30))  // possible day after the switch -> fine
	f.place(103, bt(2027, 3, 29, 8, 30))  // fixed time after the switch -> fine
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	if len(findingsFor(r, 100)) != 1 {
		t.Errorf("want the excluded day of 100 reported%s", dumpFindings(r))
	}
}

func TestValidateConstraintsAllowedRooms(t *testing.T) {
	f := newValFixture(t)
	if _, err := f.pg.AddRoom(f.ctx, &model.Room{Name: "R1.046", Seats: 40, RequestWith: model.RoomRequestTypeNone}); err != nil {
		t.Fatal(err)
	}
	f.exam(100, 90)
	f.commit()
	f.constrain(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{AllowedRooms: []string{"R1.046"}}})
	f.place(100, bt(2027, 1, 26, 10, 30))
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "hat noch keinen Raum")
}

// annyFixture adds one Anny EXaHM room and our personalization name.
func annyFixture(t *testing.T, f *valFixture) func(from, until time.Time) {
	t.Helper()
	f.p.anny = anny.New(f.pg, anny.Config{})
	if _, err := f.pg.AddRoom(f.ctx, &model.Room{Name: "T3.014", Seats: 30, RequestWith: model.RoomRequestTypeAnny, Exahm: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.SetAnnyConfig(f.ctx, &model.AnnyConfig{PersonalizationNames: []string{"Planerin"}}); err != nil {
		t.Fatal(err)
	}
	n := 0
	return func(from, until time.Time) {
		n++
		if err := f.pg.SaveAnnyBookings(f.ctx, []*model.AnnyBooking{{
			Number: fmt.Sprintf("C%03d", n), Room: "T3.014", PersonalizationName: "Planerin",
			StartDate: from, EndDate: until, Status: "accepted",
		}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidateConstraintsExahmAnnyBooking(t *testing.T) {
	t.Run("booked", func(t *testing.T) {
		f := newValFixture(t)
		book := annyFixture(t, f)
		f.exam(100, 90)
		f.commit()
		f.constrain(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		book(bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 30))
		wantLevels(t, runConstraints(t, f), 0, 0, 0)
	})
	t.Run("not booked", func(t *testing.T) {
		f := newValFixture(t)
		book := annyFixture(t, f)
		f.exam(100, 90)
		f.commit()
		f.constrain(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true}})
		f.place(100, bt(2027, 1, 26, 10, 30))
		book(bt(2027, 1, 27, 10, 0), bt(2027, 1, 27, 12, 30)) // the next day
		r := runConstraints(t, f)
		wantLevels(t, r, 1, 0, 0)
		wantFinding(t, r, model.ValidationLevelError, "in Anny ist das nicht abgedeckt")
	})
	// The booking must cover Vorlauf + the exam's real duration + Nachlauf (30/30 by
	// default, the exam's own values when set) -- not a fixed 90 minutes.
	window := func(name string, duration int, rc *model.RoomConstraints, from, until time.Time, wantErrors int, wantText string) {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			book := annyFixture(t, f)
			f.exam(100, duration)
			f.commit()
			f.constrain(100, &model.Constraints{RoomConstraints: rc})
			f.place(100, bt(2027, 1, 26, 10, 30))
			book(from, until)
			r := runConstraints(t, f)
			wantLevels(t, r, wantErrors, 0, 0)
			if wantText != "" {
				wantFinding(t, r, model.ValidationLevelError, wantText)
			}
		})
	}
	exahm := &model.RoomConstraints{Exahm: true}
	window("90 min, booking exactly Vorlauf to Nachlauf", 90, exahm, bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 30), 0, "")
	window("90 min, booking ends one minute early", 90, exahm, bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 29), 1, "von 10:00 bis 12:30")
	window("90 min, booking starts one minute late", 90, exahm, bt(2027, 1, 26, 10, 1), bt(2027, 1, 26, 12, 30), 1, "30 Minuten Vorlauf")
	window("120 min, booking long enough for 90 only", 120, exahm, bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 30), 1, "von 10:00 bis 13:00")
	window("120 min, booking covers it", 120, exahm, bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 13, 0), 0, "")
	window("60 min, booking covers it", 60, exahm, bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 0), 0, "")
	window("60 min, booking covers only the exam", 60, exahm, bt(2027, 1, 26, 10, 30), bt(2027, 1, 26, 11, 30), 1, "")
	pre60 := 60
	window("own Vorlauf of 60 min, booking from 10:00", 90, &model.RoomConstraints{Exahm: true, PreExamMinutes: &pre60},
		bt(2027, 1, 26, 10, 0), bt(2027, 1, 26, 12, 30), 1, "von 09:30 bis 12:30")
	window("own Vorlauf of 60 min, booking from 09:30", 90, &model.RoomConstraints{Exahm: true, PreExamMinutes: &pre60},
		bt(2027, 1, 26, 9, 30), bt(2027, 1, 26, 12, 30), 0, "")
}

// The longest NTA extension of an EXaHM/SEB exam that does not fit into the Nachlauf
// with ntaNachlaufSlack (5 min) to spare is only a heads-up here: which room the NTA
// students sit in -- and so which booking must be longer -- is checked in the room plan
// (TestRoomsNeedRequestExahmWindowPerRoom).
func TestValidateConstraintsExahmNtaFitsIntoNachlauf(t *testing.T) {
	run := func(name string, percent int, post *int, until time.Time, wantText string) {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			book := annyFixture(t, f)
			f.exam(100, 90)
			if percent > 0 {
				f.nta(100, "00000001", percent)
			}
			f.commit()
			f.constrain(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true, PostExamMinutes: post}})
			f.place(100, bt(2027, 1, 26, 10, 30))
			book(bt(2027, 1, 26, 10, 0), until)
			r := runConstraints(t, f)
			if wantText == "" {
				wantLevels(t, r, 0, 0, 0)
				return
			}
			wantLevels(t, r, 0, 0, 1)
			wantFinding(t, r, model.ValidationLevelInfo, wantText)
		})
	}
	until := bt(2027, 1, 26, 12, 30) // exactly Vorlauf + 90 + 30 Nachlauf
	run("no NTA", 0, nil, until, "")
	run("+25 % = 22 min, 8 min to spare", 25, nil, until, "")
	run("+28 % = 25 min, exactly 5 min to spare", 28, nil, until, "")
	run("+29 % = 26 min, only 4 min to spare", 29, nil, until, "dauert 26 Minuten und passt nicht mit 5 Minuten Luft in den Nachlauf von 30")
	run("+50 % = 45 min", 50, nil, until, "dauert 45 Minuten")
	post60 := 60
	run("+50 % with a Nachlauf of 60 min", 50, &post60, bt(2027, 1, 26, 13, 0), "")
}
