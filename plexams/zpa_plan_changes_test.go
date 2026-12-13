package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
)

func TestDiffZPAPlan(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2027, 1, day, hour, 0, 0, 0, time.Local) }
	before := []db.ZPAPlanUploadExam{
		{Ancode: 1, Starttime: at(18, 10)},                            // unchanged
		{Ancode: 2, Starttime: at(25, 10)},                            // moved earlier
		{Ancode: 3, Starttime: at(19, 15)},                            // removed
		{Ancode: 4, Starttime: at(20, 10), Rooms: []string{"R0.007"}}, // other rooms
	}
	now := map[int]db.ZPAPlanUploadExam{
		1: {Ancode: 1, Starttime: at(18, 10)},
		2: {Ancode: 2, Starttime: at(18, 15)},
		4: {Ancode: 4, Starttime: at(20, 10), Rooms: []string{"R1.046"}},
		5: {Ancode: 5, Starttime: at(21, 10)}, // added
	}

	got := diffZPAPlan(before, now, false)
	want := []struct {
		ancode int
		kind   model.ZPAPlanChangeKind
	}{
		{2, model.ZPAPlanChangeKindMoved}, // sorted by its earlier time, 18.01. 15:00
		{3, model.ZPAPlanChangeKindRemoved},
		{5, model.ZPAPlanChangeKindAdded},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d changes, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Ancode != w.ancode || got[i].Kind != w.kind {
			t.Errorf("change %d = %d %s, want %d %s", i, got[i].Ancode, got[i].Kind, w.ancode, w.kind)
		}
	}
	if got[0].Before == nil || !got[0].Before.Equal(at(25, 10)) || got[0].After == nil || !got[0].After.Equal(at(18, 15)) {
		t.Errorf("moved: before %v after %v", got[0].Before, got[0].After)
	}
	if got[1].After != nil || got[2].Before != nil {
		t.Errorf("removed must have no after, added no before: %+v %+v", got[1], got[2])
	}

	withRooms := diffZPAPlan(before, now, true)
	if len(withRooms) != 4 || withRooms[2].Ancode != 4 || withRooms[2].Kind != model.ZPAPlanChangeKindRooms {
		t.Errorf("with rooms: %+v", withRooms)
	}
}

func TestParseZPAPlanTime(t *testing.T) {
	want := time.Date(2027, 1, 18, 15, 0, 0, 0, time.Local)
	for _, in := range [][2]string{{"18.01.2027", "15:00"}, {"2027-01-18", "15:00:00"}, {"2027-01-18", "15:00"}} {
		got, err := parseZPAPlanTime(in[0], in[1])
		if err != nil || !got.Equal(want) {
			t.Errorf("parseZPAPlanTime(%q, %q) = %v, %v", in[0], in[1], got, err)
		}
	}
	if _, err := parseZPAPlanTime("-", "-"); err == nil {
		t.Error("no time must be an error")
	}
}

func TestZpaUploadStart(t *testing.T) {
	start := time.Date(2027, 1, 18, 15, 0, 0, 0, time.Local)
	planned := &model.PlanEntry{Starttime: &start}
	tests := []struct {
		name             string
		exam             *model.PlannedExam
		wantOK, wantSkip bool
	}{
		{"planned", &model.PlannedExam{Ancode: 134, PlanEntry: planned}, true, false},
		{"no time", &model.PlannedExam{Ancode: 134}, false, false},
		{"other faculty", &model.PlannedExam{Ancode: 134, PlanEntry: planned, Constraints: &model.Constraints{NotPlannedByMe: true}}, false, false},
		{"pseudo exam", &model.PlannedExam{Ancode: 1001, PlanEntry: planned}, false, false},
		{"do not publish", &model.PlannedExam{Ancode: 134, PlanEntry: planned, Constraints: &model.Constraints{DoNotPublish: true}}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, skip := zpaUploadStart(tt.exam)
			if ok != tt.wantOK || skip != tt.wantSkip || (ok && !got.Equal(start)) {
				t.Errorf("got %v ok=%v skip=%v", got, ok, skip)
			}
		})
	}
}
