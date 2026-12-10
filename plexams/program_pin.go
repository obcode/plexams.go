package plexams

import (
	"context"
	"sort"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
)

// ProgramPins lists the joint study programs with our exams their students write and
// whether the program is held (pinned) for the exam-schedule generation.
func (p *Plexams) ProgramPins(ctx context.Context) ([]*model.ProgramPin, error) {
	programs, err := p.dbClient.StudyPrograms(ctx)
	if err != nil {
		return nil, err
	}
	pinned, err := p.dbClient.PinnedPrograms(ctx)
	if err != nil {
		return nil, err
	}
	isPinned := make(map[string]bool, len(pinned))
	for _, prog := range pinned {
		isPinned[prog] = true
	}
	byProgram, err := p.ownExamsByProgram(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return nil, err
	}
	hasTime := make(map[int]bool, len(entries))
	for _, e := range entries {
		if e.Starttime != nil {
			hasTime[e.Ancode] = true
		}
	}

	out := make([]*model.ProgramPin, 0)
	for _, prog := range programs {
		if prog.Category != "joint" {
			continue
		}
		pin := &model.ProgramPin{Program: prog.Shortname, JointFaculty: prog.JointFaculty,
			Pinned: isPinned[prog.Shortname], Ancodes: byProgram[prog.Shortname]}
		if pin.Ancodes == nil {
			pin.Ancodes = []int{}
		}
		for _, a := range pin.Ancodes {
			if hasTime[a] {
				pin.WithTime++
			}
		}
		out = append(out, pin)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Program < out[j].Program })
	return out, nil
}

// SetProgramPinned holds or releases a joint study program and returns all programs.
func (p *Plexams) SetProgramPinned(ctx context.Context, program string, pinned bool) ([]*model.ProgramPin, error) {
	joint := false
	for _, name := range p.jointProgramNames(ctx) {
		if name == program {
			joint = true
		}
	}
	if !joint {
		return nil, apierr.Newf(apierr.CodeInvalidInput,
			"„%s“ ist kein gemeinsamer Studiengang. Festhalten lassen sich nur Studiengänge mit anderen Fakultäten (Kategorie „joint“ unter Studiengänge).", program)
	}
	if err := p.dbClient.SetProgramPinned(ctx, program, pinned); err != nil {
		return nil, err
	}
	return p.ProgramPins(ctx)
}

// pinnedExamPrograms maps each exam of ours held by a pinned program to the held
// programs whose students write it (sorted). Empty when nothing is held.
func (p *Plexams) pinnedExamPrograms(ctx context.Context) (map[int][]string, error) {
	pinned, err := p.dbClient.PinnedPrograms(ctx)
	if err != nil || len(pinned) == 0 {
		return map[int][]string{}, err
	}
	byProgram, err := p.ownExamsByProgram(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int][]string)
	for _, prog := range pinned { // sorted
		for _, a := range byProgram[prog] {
			out[a] = append(out[a], prog)
		}
	}
	return out, nil
}

// ownExamsByProgram maps a study program to the assembled exams of ours (not planned
// by another faculty, not external) its students write, each list sorted.
func (p *Plexams) ownExamsByProgram(ctx context.Context) (map[string][]int, error) {
	students, err := p.StudentRegsPerStudentPlanned(ctx)
	if err != nil {
		return nil, err
	}
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return nil, err
	}
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return nil, err
	}
	external := make(map[int]bool)
	for _, e := range entries {
		if e.External {
			external[e.Ancode] = true
		}
	}
	own := make(map[int]bool, len(assembled))
	for _, e := range assembled {
		c := constraints[e.Ancode]
		if (c != nil && c.NotPlannedByMe) || external[e.Ancode] || e.Ancode >= externalAncodeBase {
			continue
		}
		own[e.Ancode] = true
	}

	sets := make(map[string]map[int]bool)
	for _, s := range students {
		for _, a := range s.ZpaAncodes {
			if !own[a] {
				continue
			}
			if sets[s.Program] == nil {
				sets[s.Program] = make(map[int]bool)
			}
			sets[s.Program][a] = true
		}
	}
	out := make(map[string][]int, len(sets))
	for prog, set := range sets {
		list := make([]int, 0, len(set))
		for a := range set {
			list = append(list, a)
		}
		sort.Ints(list)
		out[prog] = list
	}
	return out, nil
}
