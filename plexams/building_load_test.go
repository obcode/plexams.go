package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestSplitExamByBuilding(t *testing.T) {
	isTbau := func(name string) bool { return name[0] == 'T' }
	exahm := &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true}}

	tests := []struct {
		name         string
		exam         *model.PlannedExam
		prePlanned   int
		slotHasTbau  bool
		wantR, wantT int
		wantSource   model.BuildingLoadSource
		wantCounted  bool
	}{
		{
			name:        "not planned by me",
			exam:        &model.PlannedExam{StudentRegsCount: 30, Constraints: &model.Constraints{NotPlannedByMe: true}},
			wantSource:  model.BuildingLoadSourceRooms,
			wantCounted: false,
		},
		{
			name:        "online",
			exam:        &model.PlannedExam{StudentRegsCount: 30, Constraints: &model.Constraints{Online: true}},
			wantSource:  model.BuildingLoadSourceRooms,
			wantCounted: false,
		},
		{
			name: "room plan wins",
			exam: &model.PlannedExam{StudentRegsCount: 99, Constraints: exahm, PlannedRooms: []*model.PlannedRoom{
				{RoomName: "T3.015", StudentsInRoom: []string{"a", "b", "c"}},
				{RoomName: "R1.006", StudentsInRoom: []string{"d"}},
				{RoomName: "R1.046", Reserve: true},
			}},
			slotHasTbau: true,
			wantR:       1, wantT: 3,
			wantSource:  model.BuildingLoadSourceRooms,
			wantCounted: true,
		},
		{
			name:        "pre-planned T seats, overflow to R",
			exam:        &model.PlannedExam{StudentRegsCount: 50},
			prePlanned:  40,
			slotHasTbau: true,
			wantR:       10, wantT: 40,
			wantSource:  model.BuildingLoadSourcePreplan,
			wantCounted: true,
		},
		{
			name:       "pre-planned seats capped at the registrations",
			exam:       &model.PlannedExam{StudentRegsCount: 20},
			prePlanned: 40,
			wantR:      0, wantT: 20,
			wantSource:  model.BuildingLoadSourcePreplan,
			wantCounted: true,
		},
		{
			name:        "EXaHM with booking goes to T",
			exam:        &model.PlannedExam{StudentRegsCount: 25, Constraints: exahm},
			slotHasTbau: true,
			wantR:       0, wantT: 25,
			wantSource:  model.BuildingLoadSourceInferred,
			wantCounted: true,
		},
		{
			name:  "EXaHM without booking stays in R",
			exam:  &model.PlannedExam{StudentRegsCount: 25, Constraints: exahm},
			wantR: 25, wantT: 0,
			wantSource:  model.BuildingLoadSourceInferred,
			wantCounted: true,
		},
		{
			name:        "ordinary exam goes to R",
			exam:        &model.PlannedExam{StudentRegsCount: 80},
			slotHasTbau: true,
			wantR:       80, wantT: 0,
			wantSource:  model.BuildingLoadSourceInferred,
			wantCounted: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, tb, src, counted := splitExamByBuilding(tt.exam, isTbau, tt.prePlanned, tt.slotHasTbau)
			if r != tt.wantR || tb != tt.wantT || src != tt.wantSource || counted != tt.wantCounted {
				t.Errorf("got R=%d T=%d %s counted=%v, want R=%d T=%d %s counted=%v",
					r, tb, src, counted, tt.wantR, tt.wantT, tt.wantSource, tt.wantCounted)
			}
		})
	}
}

func TestWeakerBuildingLoadSource(t *testing.T) {
	if got := weakerBuildingLoadSource(model.BuildingLoadSourceRooms, model.BuildingLoadSourcePreplan); got != model.BuildingLoadSourcePreplan {
		t.Errorf("got %s", got)
	}
	if got := weakerBuildingLoadSource(model.BuildingLoadSourceInferred, model.BuildingLoadSourceRooms); got != model.BuildingLoadSourceInferred {
		t.Errorf("got %s", got)
	}
}

func TestPlainRbauStudents(t *testing.T) {
	isPlain := func(name string) bool { return name == "R0.007" || name == "R1.008" }
	lab := &model.Constraints{RoomConstraints: &model.RoomConstraints{Lab: true}}

	tests := []struct {
		name string
		exam *model.PlannedExam
		rbau int
		want int
	}{
		{"lab exam needs no plain rooms", &model.PlannedExam{Constraints: lab}, 20, 0},
		{"room plan: only students in plain rooms", &model.PlannedExam{PlannedRooms: []*model.PlannedRoom{
			{RoomName: "R0.007", StudentsInRoom: []string{"a", "b"}},
			{RoomName: "R3.013", StudentsInRoom: []string{"c"}},
			{RoomName: "R1.008", StudentsInRoom: []string{"d"}},
		}}, 4, 3},
		{"no plan: without NTAs in a room of their own", &model.PlannedExam{Ntas: []*model.NTA{
			{NeedsRoomAlone: true}, {NeedsRoomAlone: false},
		}}, 30, 29},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := plainRbauStudents(tt.exam, isPlain, tt.rbau); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestIsPlainRoom(t *testing.T) {
	if !isPlainRoom(&model.Room{Name: "R0.007", RequestWith: model.RoomRequestTypeNone}) {
		t.Error("ordinary room must be plain")
	}
	if !isPlainRoom(&model.Room{Name: "R1.046", RequestWith: model.RoomRequestTypeManagement}) {
		t.Error("requested ordinary room must be plain")
	}
	for _, r := range []*model.Room{
		{Name: "R1.009", Lab: true, Seb: true}, {Name: "R3.013", Handicap: true},
		{Name: "T3.015", RequestWith: model.RoomRequestTypeAnny, Exahm: true}, nil,
	} {
		if isPlainRoom(r) {
			t.Errorf("%v must not be plain", r)
		}
	}
}
