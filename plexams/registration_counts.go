package plexams

import (
	"context"

	"github.com/obcode/plexams.go/graph/model"
)

// RegistrationCounts gives the headline numbers of the semester: the exams we plan
// ourselves, the exams of other faculties we have to take into account, and the
// registrations on each. It replaces the former CLI command "statistics".
//
// Our exams are the to-plan ZPA exams without notPlannedByMe. The other faculties'
// exams are the to-plan ZPA exams with notPlannedByMe plus the exams of joint study
// programs planned by another faculty -- the same set as the page "Prüfungen anderer
// FKs". Registrations are those of the prepared students (PrepareStudentRegs already
// dropped not-to-plan exams and orphan registrations), over all students.
func (p *Plexams) RegistrationCounts(ctx context.Context) (*model.RegistrationCounts, error) {
	toPlan, err := p.GetZpaExamsToPlan(ctx)
	if err != nil {
		return nil, err
	}
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	own := make(map[int]bool, len(toPlan))
	other := make(map[int]bool)
	for _, exam := range toPlan {
		if c := constraints[exam.AnCode]; c != nil && c.NotPlannedByMe {
			other[exam.AnCode] = true
		} else {
			own[exam.AnCode] = true
		}
	}

	jointExams, err := p.JointExams(ctx)
	if err != nil {
		return nil, err
	}
	for _, je := range jointExams {
		if je.PlannedBy != jointPlannerFK07 && je.Ancode != nil {
			other[*je.Ancode] = true
		}
	}

	students, err := p.StudentRegsPerStudentPlanned(ctx)
	if err != nil {
		return nil, err
	}
	counts := countRegistrations(students, own, other)
	counts.OwnExams = len(own)
	counts.OtherFkExams = len(other)
	return counts, nil
}

// countRegistrations counts the students' registrations on our own and on the other
// faculties' exams; registrations on any other exam are ignored. An ancode in both sets
// counts as our own.
func countRegistrations(students []*model.Student, own, other map[int]bool) *model.RegistrationCounts {
	counts := &model.RegistrationCounts{}
	for _, s := range students {
		ownRegs, otherRegs := 0, 0
		for _, ancode := range s.ZpaAncodes {
			switch {
			case own[ancode]:
				ownRegs++
			case other[ancode]:
				otherRegs++
			}
		}
		counts.OwnRegistrations += ownRegs
		counts.OtherFkRegistrations += otherRegs
		if ownRegs > 0 {
			counts.OwnStudents++
		}
		if ownRegs+otherRegs > 0 {
			counts.Students++
		}
	}
	counts.TotalRegistrations = counts.OwnRegistrations + counts.OtherFkRegistrations
	return counts
}
