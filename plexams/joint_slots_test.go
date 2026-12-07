package plexams

import (
	"reflect"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/examplan"
)

func TestDeriveJointProgramSlots(t *testing.T) {
	at := func(day, hour, min int) time.Time {
		return time.Date(2026, 7, day, hour, min, 0, 0, time.Local)
	}
	// grid slots: two days × two start times
	slots := []*model.Slot{
		{Starttime: at(6, 8, 30)},
		{Starttime: at(6, 10, 30)},
		{Starttime: at(7, 8, 30)},
		{Starttime: at(7, 10, 30)},
	}

	jpts := []*model.JointProgramTimes{
		// DE reserves the two 08:30 slots
		{Program: "DE", AllowedTimes: []time.Time{at(6, 8, 30), at(7, 8, 30)}},
		// HE (MUC.HEALTH) reserves a single 10:30 slot + one time NOT on the grid (dropped)
		{Program: "HE", AllowedTimes: []time.Time{at(6, 10, 30), at(6, 12, 30)}},
		// a program with no reserved times → empty slot list
		{Program: "GS", AllowedTimes: nil},
	}

	got := deriveJointProgramSlots(slots, jpts)
	if len(got) != 3 {
		t.Fatalf("expected 3 program entries, got %d", len(got))
	}

	byProg := make(map[string][]time.Time)
	for _, jps := range got {
		for _, s := range jps.Slots {
			byProg[jps.Program] = append(byProg[jps.Program], s.Starttime)
		}
	}

	wantDE := []time.Time{at(6, 8, 30), at(7, 8, 30)}
	if !sameTimes(byProg["DE"], wantDE) {
		t.Errorf("DE slots = %v, want %v", byProg["DE"], wantDE)
	}
	// the off-grid 12:30 time is dropped, only the matching 10:30 slot remains
	wantHE := []time.Time{at(6, 10, 30)}
	if !sameTimes(byProg["HE"], wantHE) {
		t.Errorf("HE slots = %v, want %v", byProg["HE"], wantHE)
	}
	if len(byProg["GS"]) != 0 {
		t.Errorf("GS should have no reserved slots, got %v", byProg["GS"])
	}
}

func sameTimes(a, b []time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

// A joint-program student restricts an exam to the program's reserved slots; the
// planner's ignoreJointSlots lifts exactly that, per exam.
func TestRestrictToJointSlots(t *testing.T) {
	jointProg := map[string]bool{"DE": true, "GS": true, "HE": true}
	// HE is a joint program without reserved times
	progSlotIdx := map[string][]int{"DE": {1, 3}, "GS": {3, 5}}
	students := []*model.Student{
		{Program: "DE", RegsWithProgram: []*model.RegWithProgram{
			{Program: "DE", ZpaAncode: 111}, {Program: "DE", ZpaAncode: 246}, {Program: "DE", ZpaAncode: 300},
			{Program: "DE", ZpaAncode: 900},
		}},
		{Program: "GS", RegsWithProgram: []*model.RegWithProgram{
			{Program: "GS", ZpaAncode: 246}, {Program: "GS", ZpaAncode: 401},
		}},
		{Program: "HE", RegsWithProgram: []*model.RegWithProgram{{Program: "HE", ZpaAncode: 500}}},
		{Program: "IF", RegsWithProgram: []*model.RegWithProgram{
			{Program: "IF", ZpaAncode: 111}, {Program: "IF", ZpaAncode: 500},
		}},
	}
	build := func() ([]examplan.Unit, map[int]int) {
		units := []examplan.Unit{
			{ID: 111, Ancodes: []int{111}},                             // DE student, all slots allowed
			{ID: 246, Ancodes: []int{246}, Allowed: []int{0, 1, 2, 3}}, // DE + GS students
			{ID: 300, Ancodes: []int{300, 301}},                        // sameSlot group, DE student in 300
			{ID: 401, Ancodes: []int{401}, Allowed: []int{0, 2}},       // GS student, no reserved slot allowed
			{ID: 500, Ancodes: []int{500}},                             // only HE (no reserved times) and IF
			{ID: 900, Ancodes: []int{900}, Fixed: true, FixedSlot: 0},
		}
		unitOf := map[int]int{111: 0, 246: 1, 300: 2, 301: 2, 401: 3, 500: 4, 900: 5}
		return units, unitOf
	}

	t.Run("restricted to the reserved slots", func(t *testing.T) {
		units, unitOf := build()
		noSlot, ignored := restrictToJointSlots(units, unitOf, students, jointProg, progSlotIdx, nil)
		want := [][]int{{1, 3}, {3}, {1, 3}, {-1}, nil, nil}
		for i, w := range want {
			if !reflect.DeepEqual(units[i].Allowed, w) {
				t.Errorf("unit %d allowed = %v, want %v", units[i].ID, units[i].Allowed, w)
			}
		}
		if !reflect.DeepEqual(noSlot, []int{401}) || len(ignored) != 0 {
			t.Errorf("noSlot = %v, ignored = %v, want [401] and none", noSlot, ignored)
		}
	})

	t.Run("ignoreJointSlots lifts the restriction for that exam only", func(t *testing.T) {
		units, unitOf := build()
		// 500 has no restricting joint student, 900 is fixed: neither is reported
		ignore := map[int]bool{111: true, 246: true, 401: true, 500: true, 900: true}
		noSlot, ignored := restrictToJointSlots(units, unitOf, students, jointProg, progSlotIdx, ignore)
		want := [][]int{nil, {0, 1, 2, 3}, {1, 3}, {0, 2}, nil, nil}
		for i, w := range want {
			if !reflect.DeepEqual(units[i].Allowed, w) {
				t.Errorf("unit %d allowed = %v, want %v", units[i].ID, units[i].Allowed, w)
			}
		}
		if len(noSlot) != 0 || !reflect.DeepEqual(ignored, []int{111, 246, 401}) {
			t.Errorf("noSlot = %v, ignored = %v, want none and [111 246 401]", noSlot, ignored)
		}
	})

	t.Run("a sameSlot partner without the constraint still restricts the group", func(t *testing.T) {
		units, unitOf := build()
		_, ignored := restrictToJointSlots(units, unitOf, students, jointProg, progSlotIdx, map[int]bool{301: true})
		if !reflect.DeepEqual(units[2].Allowed, []int{1, 3}) || len(ignored) != 0 {
			t.Errorf("allowed = %v, ignored = %v, want [1 3] and none", units[2].Allowed, ignored)
		}
	})
}
