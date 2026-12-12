package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestCountRegistrations(t *testing.T) {
	own := map[int]bool{1: true, 2: true}
	other := map[int]bool{90001: true, 3: true}
	students := []*model.Student{
		{Mtknr: "a", ZpaAncodes: []int{1, 2, 90001}}, // 2 own, 1 other
		{Mtknr: "b", ZpaAncodes: []int{3}},           // only other
		{Mtknr: "c", ZpaAncodes: []int{99}},          // neither: not counted
		{Mtknr: "d", ZpaAncodes: []int{2}},
	}
	got := countRegistrations(students, own, other)
	want := model.RegistrationCounts{
		OwnRegistrations: 3, OtherFkRegistrations: 2, TotalRegistrations: 5,
		Students: 3, OwnStudents: 2,
	}
	if *got != want {
		t.Errorf("got %+v, want %+v", *got, want)
	}
}
