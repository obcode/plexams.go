package plexams

import (
	"sort"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// scheduleMoves lists the exams whose time in a generation run differs from the saved
// plan. saved holds the saved start times, generated the times of this run for every
// exam the run was free to move (nil = left unplaced). Exams the run did not move freely
// (fixed ones) are not in generated and so never show up. Ordered by the new time,
// unplaced last, then by ancode.
func scheduleMoves(saved map[int]time.Time, generated map[int]*time.Time, info map[int]examInfo) []*model.ExamScheduleMove {
	moves := make([]*model.ExamScheduleMove, 0)
	for ancode, to := range generated {
		from, hadTime := saved[ancode]
		switch {
		case to == nil && !hadTime:
			continue
		case to != nil && hadTime && to.Equal(from):
			continue
		}
		m := &model.ExamScheduleMove{
			Ancode:     ancode,
			Module:     info[ancode].module,
			MainExamer: info[ancode].examer,
		}
		if hadTime {
			f := from
			m.From = &f
		}
		if to != nil {
			t := *to
			m.To = &t
		}
		moves = append(moves, m)
	}
	sort.Slice(moves, func(i, j int) bool {
		a, b := moves[i], moves[j]
		if (a.To == nil) != (b.To == nil) {
			return a.To != nil
		}
		if a.To != nil && !a.To.Equal(*b.To) {
			return a.To.Before(*b.To)
		}
		return a.Ancode < b.Ancode
	})
	return moves
}
