package graph

import (
	"sort"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams"
)

// examScheduleReport maps the plexams result to the GraphQL ExamScheduleReport.
func examScheduleReport(r *plexams.ExamScheduleResult) *model.ExamScheduleReport {
	costs := make([]*model.ConstraintCost, 0, len(r.CostByConstraint))
	for name, cost := range r.CostByConstraint {
		c := &model.ConstraintCost{Name: name, Cost: cost}
		if title, ok := r.CostTitles[name]; ok && title != "" {
			c.Title = &title
		}
		costs = append(costs, c)
	}
	sort.Slice(costs, func(i, j int) bool { return costs[i].Cost > costs[j].Cost })

	d := r.Diagnostics
	return &model.ExamScheduleReport{
		Units:            r.Units,
		Fixed:            r.Fixed,
		Placed:           r.Placed,
		Unplaced:         r.Unplaced,
		UnplacedAncodes:  r.UnplacedAncodes,
		HardViolations:   r.HardViolations,
		Cost:             r.Cost,
		CostByConstraint: costs,
		Iterations:       r.Iterations,
		Seed:             r.Seed,
		StoppedEarly:     r.StoppedEarly,
		Written:          r.Written,
		Diagnostics: &model.ExamScheduleDiagnostics{
			Students:             d.Students,
			Pairs:                d.Pairs,
			Overlaps:             d.SameSlot,
			TooClose:             d.Adjacent,
			SameDay:              d.SameDay,
			NextDay:              d.NextDay,
			Within3:              d.Within3,
			Further:              d.Further,
			StudentsWithTooClose: d.StudentsWithAdjacent,
			StudentsWithSameDay:  d.StudentsWithSameDay,
			WorstStudentPenalty:  d.WorstStudentPenalty,
			MaxSeatsAt:           d.MaxSlotSeats,
			StarttimesUsed:       d.SlotsUsed,
			SlotsOverThreshold:   d.SlotsOverThreshold,
			MaxExamsAt:           d.MaxExamsPerSlot,
		},
		Conflicts:         r.Conflicts,
		ResolvedConflicts: r.ResolvedConflicts,
		Moves:             nonNilMoves(r.Moves),
		ExahmNtaAncodes:   r.ExahmNtaAncodes,
		UnplacedReasons:   unplacedReasons(r.UnplacedReasons),
		RoomsPhase:        r.RoomsPhase,
	}
}

// unplacedReasons maps the plexams per-exam unplaced reasons to the GraphQL type.
func unplacedReasons(rs []*plexams.UnplacedExamReason) []*model.UnplacedExamReason {
	out := make([]*model.UnplacedExamReason, 0, len(rs))
	for _, r := range rs {
		out = append(out, &model.UnplacedExamReason{Ancode: r.Ancode, Module: r.Module, MainExamer: r.MainExamer, Reason: r.Reason})
	}
	return out
}

// nonNilMoves keeps the non-null list non-null for a result built without moves.
func nonNilMoves(m []*model.ExamScheduleMove) []*model.ExamScheduleMove {
	if m == nil {
		return make([]*model.ExamScheduleMove, 0)
	}
	return m
}
