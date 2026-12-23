package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

func TestRoomRequestChanges(t *testing.T) {
	start := time.Date(2027, 2, 1, 8, 30, 0, 0, time.Local)
	from, until := start.Add(-15*time.Minute), start.Add(135*time.Minute)
	oldUntil := start.Add(105 * time.Minute)
	yes, no := true, false

	req := func(room string, active bool, sentFrom, sentUntil *time.Time, sentActive *bool) *model.RoomRequest {
		return &model.RoomRequest{
			Room: room, Starttime: &start, From: from, Until: until, Active: active,
			SentFrom: sentFrom, SentUntil: sentUntil, SentActive: sentActive,
		}
	}
	requests := []*model.RoomRequest{
		req("new", true, nil, nil, nil),
		req("reactivated", true, &from, &until, &no),
		req("unchanged", true, &from, &until, &yes),
		req("longer", true, &from, &oldUntil, &yes),
		req("cancelled", false, &from, &until, &yes),
		req("never-wanted", false, nil, nil, nil),
		req("cancelled-before", false, &from, &until, &no),
	}

	got := roomRequestChanges(requests)
	names := func(list []*model.RoomRequest) []string {
		out := make([]string, 0, len(list))
		for _, r := range list {
			out = append(out, r.Room)
		}
		return out
	}
	check := func(section string, list []*model.RoomRequest, want ...string) {
		t.Helper()
		g := names(list)
		if len(g) != len(want) {
			t.Errorf("%s = %v, want %v", section, g, want)
			return
		}
		for i := range want {
			if g[i] != want[i] {
				t.Errorf("%s = %v, want %v", section, g, want)
				return
			}
		}
	}
	check("added", got.Added, "new", "reactivated")
	check("changed", got.Changed, "longer")
	check("cancelled", got.Cancelled, "cancelled")
}
