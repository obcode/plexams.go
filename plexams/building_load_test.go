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
