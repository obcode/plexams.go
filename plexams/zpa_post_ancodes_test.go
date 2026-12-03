package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestZpaAncodeMap(t *testing.T) {
	exams := []*model.ZPAExam{
		// 362 lost IF/362 (switched off: 0), 434 got it by a manual mapping
		{AnCode: 362, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 0}, {Program: "DC", Ancode: 362}}},
		{AnCode: 434, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 362}, {Program: "WD", Ancode: 362}}},
		{AnCode: 429, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 161}}},
		// shared link: 500 is planned, 499 is not
		{AnCode: 499, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "WT", Ancode: 77}}},
		{AnCode: 500, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "WT", Ancode: 77}}},
		{AnCode: 600, PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "IB", Ancode: -1}}},
	}
	m := zpaAncodeMap(exams, map[int]bool{500: true})

	for key, want := range map[programmAndAncode]int{
		{"IF", 362}: 434,
		{"WD", 362}: 434,
		{"DC", 362}: 362,
		{"IF", 161}: 429,
		{"WT", 77}:  500,
	} {
		if got, ok := m[key]; !ok || got != want {
			t.Errorf("%v: want %d, got %d (%v)", key, want, got, ok)
		}
	}
	if _, ok := m[programmAndAncode{"IB", -1}]; ok {
		t.Error("placeholder ancodes must not be mapped")
	}
}

func TestRegRouter(t *testing.T) {
	r := newRegRouter(map[programmAndAncode]int{{"IF", 362}: 434, {"IF", 200}: 200})

	moved := &model.ZPAStudentReg{AnCode: 362, Mtknr: "1"}
	same := &model.ZPAStudentReg{AnCode: 200, Mtknr: "2"}
	lost := &model.ZPAStudentReg{AnCode: 161, Mtknr: "3"}

	if !r.route("IF", moved) || moved.AnCode != 434 {
		t.Errorf("IF/362 must go to 434, got %d", moved.AnCode)
	}
	if !r.route("IF", same) || same.AnCode != 200 {
		t.Errorf("IF/200 must stay 200, got %d", same.AnCode)
	}
	if r.route("IF", lost) {
		t.Error("an unconnected registration must not be sent")
	}

	if len(r.notConnected) != 1 || !r.notConnected[0].Error.NotConnected ||
		r.notConnected[0].Error.ListProgram != "IF" || r.notConnected[0].Registration.AnCode != 161 {
		t.Errorf("unexpected not-connected record: %+v", r.notConnected)
	}
	if !r.staleAncodes.Contains(362) || !r.staleAncodes.Contains(161) || r.staleAncodes.Contains(200) {
		t.Errorf("stale ancodes must be 362 and 161, got %v", r.staleAncodes)
	}
	moves := sortedMoves(r.moves)
	if len(moves) != 1 || moves[0].String() != "IF/362 → 434: 1 Anmeldungen" {
		t.Errorf("unexpected moves: %v", moves)
	}
}
