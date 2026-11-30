package plexams

import (
	"slices"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// The GUI offers ✕ only for programs listed here, so the field must be sorted,
// carry each manual mapping's program and never be nil (non-null in GraphQL).
func TestProgramsOfAddedMappings(t *testing.T) {
	if got := programsOf(nil); got == nil || len(got) != 0 {
		t.Errorf("programsOf(nil) = %#v, want empty non-nil slice", got)
	}
	got := programsOf([]model.ZPAPrimussAncodes{{Program: "IF", Ancode: 7}, {Program: "DC", Ancode: 1}})
	if want := []string{"DC", "IF"}; !slices.Equal(got, want) {
		t.Errorf("programsOf = %v, want %v", got, want)
	}
}
