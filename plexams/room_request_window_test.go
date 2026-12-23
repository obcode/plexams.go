package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

func TestRoomRequestWindow(t *testing.T) {
	day := func(h, m int) time.Time { return time.Date(2027, 2, 1, h, m, 0, 0, time.Local) }
	ptr := func(t time.Time) *time.Time { return &t }
	minutes := func(n int) *int { return &n }
	exam := func(duration int, ntas ...*model.NTA) *model.PlannedExam {
		return &model.PlannedExam{ZpaExam: &model.ZPAExam{Duration: duration}, Ntas: ntas}
	}

	tests := []struct {
		name      string
		exam      *model.PlannedExam
		start     time.Time
		next      *time.Time
		from      time.Time
		until     time.Time
		exceeding bool
	}{
		{
			name: "90 min exam fills the slot", exam: exam(90),
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 15), until: day(10, 45),
		},
		{
			name: "last slot of the day uses the fixed 150 min", exam: exam(90),
			start: day(16, 0),
			from:  day(15, 45), until: day(18, 15),
		},
		{
			name: "earlier next start shortens the slot", exam: exam(60),
			start: day(8, 30), next: ptr(day(10, 30)),
			from: day(8, 15), until: day(10, 15),
		},
		{
			name: "NTA in the big room beyond the slot end", exam: exam(120, &model.NTA{DeltaDurationPercent: 25}),
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 15), until: day(11, 15), exceeding: true,
		},
		{
			name: "NTA within the slot changes nothing", exam: exam(90, &model.NTA{DeltaDurationPercent: 25}),
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 15), until: day(10, 45),
		},
		{
			name:  "NTA with a room of their own is not counted",
			exam:  exam(120, &model.NTA{DeltaDurationPercent: 100, NeedsRoomAlone: true}),
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 15), until: day(10, 45),
		},
		{
			name:  "deactivated NTA is not counted",
			exam:  exam(120, &model.NTA{DeltaDurationPercent: 100, Deactivated: true}),
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 15), until: day(10, 45),
		},
		{
			name: "larger pre and post constraints",
			exam: &model.PlannedExam{
				ZpaExam: &model.ZPAExam{Duration: 120},
				Constraints: &model.Constraints{RoomConstraints: &model.RoomConstraints{
					PreExamMinutes: minutes(30), PostExamMinutes: minutes(30),
				}},
			},
			start: day(8, 30), next: ptr(day(11, 0)),
			from: day(8, 0), until: day(11, 0), exceeding: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := roomRequestWindow(tt.exam, tt.start, tt.next)
			if !got.From.Equal(tt.from) || !got.Until.Equal(tt.until) || got.ExceedsSlot != tt.exceeding {
				t.Errorf("got %s–%s exceeds=%v, want %s–%s exceeds=%v",
					got.From.Format("15:04"), got.Until.Format("15:04"), got.ExceedsSlot,
					tt.from.Format("15:04"), tt.until.Format("15:04"), tt.exceeding)
			}
		})
	}
}
