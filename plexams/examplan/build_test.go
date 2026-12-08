package examplan

import (
	"reflect"
	"testing"
)

func TestAttractPairs(t *testing.T) {
	// units 0,1,2: same module+program -> parallel sections, whoever examines them
	// unit 3: same module, other program -> a different exam, no pair
	// unit 4: fixed section of M1/IF -> pulls the movable sections toward it
	// unit 5: fixed section of M1/IF as well -> no pair with the other fixed unit 4
	// units 6,7: small exams (Seats<=5) of the same examer 99 -> attract (small kind)
	units := []Unit{
		{Module: "M1", Program: "IF", Examer: 10, Seats: 100},              // 0
		{Module: "M1", Program: "IF", Examer: 20, Seats: 100},              // 1
		{Module: "M1", Program: "IF", Examer: 10, Seats: 100},              // 2 (same examer as 0)
		{Module: "M1", Program: "WD", Examer: 10, Seats: 100},              // 3 (other program)
		{Module: "M1", Program: "IF", Examer: 30, Seats: 100, Fixed: true}, // 4
		{Module: "M1", Program: "IF", Examer: 40, Seats: 100, Fixed: true}, // 5
		{Module: "M2", Program: "IB", Examer: 99, Seats: 3},                // 6
		{Module: "M3", Program: "IB", Examer: 99, Seats: 4},                // 7
	}
	got := AttractPairs(units, 5)

	want := []AttractPair{
		{A: 0, B: 1, Weight: 1, Kind: AttractSection},
		{A: 0, B: 2, Weight: 1, Kind: AttractSection},
		{A: 0, B: 4, Weight: 1, Kind: AttractSection},
		{A: 0, B: 5, Weight: 1, Kind: AttractSection},
		{A: 1, B: 2, Weight: 1, Kind: AttractSection},
		{A: 1, B: 4, Weight: 1, Kind: AttractSection},
		{A: 1, B: 5, Weight: 1, Kind: AttractSection},
		{A: 2, B: 4, Weight: 1, Kind: AttractSection},
		{A: 2, B: 5, Weight: 1, Kind: AttractSection},
		{A: 6, B: 7, Weight: 1, Kind: AttractSmallExamer},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AttractPairs =\n  %+v\nwant\n  %+v", got, want)
	}
}

func TestAttractPairsSectionWinsOverSmallExamer(t *testing.T) {
	// two small sections of one exam with the same examer: one pair, section kind.
	units := []Unit{
		{Module: "M", Program: "P", Examer: 7, Seats: 2},
		{Module: "M", Program: "P", Examer: 7, Seats: 3},
	}
	want := []AttractPair{{A: 0, B: 1, Weight: 1, Kind: AttractSection}}
	if got := AttractPairs(units, 5); !reflect.DeepEqual(got, want) {
		t.Errorf("AttractPairs = %+v, want %+v", got, want)
	}
}

func TestAttractPairsNeedModuleAndProgram(t *testing.T) {
	units := []Unit{
		{Module: "M", Program: "", Examer: 1, Seats: 50},
		{Module: "M", Program: "", Examer: 2, Seats: 50},
		{Module: "", Program: "P", Examer: 1, Seats: 50},
		{Module: "", Program: "P", Examer: 2, Seats: 50},
	}
	if got := AttractPairs(units, 5); len(got) != 0 {
		t.Errorf("AttractPairs = %+v, want none", got)
	}
}

func TestAttractPairsSmallExamExcludesUnknownExamerAndLarge(t *testing.T) {
	units := []Unit{
		{Module: "A", Program: "P", Examer: 0, Seats: 2}, // 0: examer 0 (unknown) -> not clustered
		{Module: "B", Program: "P", Examer: 0, Seats: 2}, // 1: examer 0 (unknown)
		{Module: "C", Program: "P", Examer: 7, Seats: 6}, // 2: too large (>5) for same-examer
		{Module: "D", Program: "P", Examer: 7, Seats: 6}, // 3: too large
	}
	if got := AttractPairs(units, 5); len(got) != 0 {
		t.Errorf("AttractPairs = %+v, want none", got)
	}
}

func TestIntersectAllowed(t *testing.T) {
	tests := []struct {
		name string
		sets [][]int
		want []int
	}{
		{"all empty -> nil (all allowed)", [][]int{{}, {}}, nil},
		{"no sets -> nil", nil, nil},
		{"empty is skipped", [][]int{{}, {1, 2, 3}}, []int{1, 2, 3}},
		{"intersection", [][]int{{1, 2, 3}, {2, 3, 4}}, []int{2, 3}},
		{"three-way, sorted", [][]int{{5, 1, 2, 3}, {1, 2, 3}, {2, 3, 9}}, []int{2, 3}},
		{"disjoint -> empty", [][]int{{1, 2}, {3, 4}}, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IntersectAllowed(tt.sets)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("IntersectAllowed(%v) = %v, want %v", tt.sets, got, tt.want)
			}
		})
	}
}

func TestIntersectSlots(t *testing.T) {
	tests := []struct {
		name string
		a, b []int
		want []int
	}{
		{"empty a -> copy of b", nil, []int{1, 2, 3}, []int{1, 2, 3}},
		{"intersection preserves a's order", []int{3, 1, 2}, []int{1, 2}, []int{1, 2}},
		{"no overlap", []int{1, 2}, []int{3, 4}, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IntersectSlots(tt.a, tt.b)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("IntersectSlots(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}
