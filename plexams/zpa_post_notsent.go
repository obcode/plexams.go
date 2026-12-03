package plexams

import (
	"context"
	"fmt"
	"sort"

	"github.com/obcode/plexams.go/graph/model"
)

// ZpaRegsNotSent lists what the upload of the registrations leaves out on
// purpose, computed from the current data the way PostStudentRegsToZPA works:
// Sammellisten of programs outside the FK07 (their students are not in the ZPA)
// and registrations listed twice for the same ZPA exam.
func (p *Plexams) ZpaRegsNotSent(ctx context.Context) ([]*model.ZPARegNotSent, error) {
	programs, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		return nil, err
	}
	allZpaExams, err := p.dbClient.GetZPAExams(ctx)
	if err != nil {
		return nil, err
	}
	examsToPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
	if err != nil {
		return nil, err
	}
	toPlan := make(map[int]bool, len(examsToPlan))
	for _, e := range examsToPlan {
		toPlan[e.AnCode] = true
	}
	ancodeMap := zpaAncodeMap(allZpaExams, toPlan)

	// joint exams are not in the ZPA; their link to the Primuss exam is in the
	// connected exams
	if connected, err := p.GetConnectedExams(ctx); err == nil {
		for _, c := range connected {
			for _, pe := range c.PrimussExams {
				key := programmAndAncode{pe.Program, pe.AnCode}
				if _, ok := ancodeMap[key]; !ok {
					ancodeMap[key] = c.ZpaExam.AnCode
				}
			}
		}
	}

	fk07 := make(map[string]bool, len(p.zpa.fk07programs))
	for _, program := range p.zpa.fk07programs {
		fk07[program] = true
	}

	notes := make(map[string]*model.ZPARegNotSent)
	note := func(kind model.ZPARegNotSentKind, program string, primussAncode int, name string) {
		key := string(kind) + "/" + program + "/" + itoa(primussAncode)
		n, ok := notes[key]
		if !ok {
			n = &model.ZPARegNotSent{Kind: kind, Program: program, PrimussAncode: primussAncode, Students: []string{}}
			if a, ok := ancodeMap[programmAndAncode{program, primussAncode}]; ok {
				n.Ancode = &a
			}
			if pe, err := p.dbClient.GetPrimussExam(ctx, program, primussAncode); err == nil && pe != nil {
				n.Module, n.MainExamer = nonEmpty(pe.Module), nonEmpty(pe.MainExamer)
			}
			notes[key] = n
		}
		n.Students = append(n.Students, name)
	}

	type sent struct {
		ancode int
		mtknr  string
	}
	seen := make(map[sent]bool)
	sort.Strings(programs)
	// FK07 lists in upload order first, so the duplicate is the second listing
	for _, program := range p.zpa.fk07programs {
		regs, err := p.dbClient.StudentRegsForProgram(ctx, program)
		if err != nil {
			return nil, err
		}
		for _, reg := range regs {
			a, ok := ancodeMap[programmAndAncode{program, reg.PrimussAncode}]
			if !ok {
				continue // reported as NOT_CONNECTED among the rejections
			}
			k := sent{a, reg.Mtknr}
			if seen[k] {
				note(model.ZPARegNotSentKindDuplicate, program, reg.PrimussAncode, reg.Name)
				continue
			}
			seen[k] = true
		}
	}
	for _, program := range programs {
		if fk07[program] {
			continue
		}
		regs, err := p.dbClient.StudentRegsForProgram(ctx, program)
		if err != nil {
			return nil, err
		}
		for _, reg := range regs {
			note(model.ZPARegNotSentKindOtherFaculty, program, reg.PrimussAncode, reg.Name)
		}
	}

	out := make([]*model.ZPARegNotSent, 0, len(notes))
	for _, n := range notes {
		sort.Strings(n.Students)
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Program != out[j].Program {
			return out[i].Program < out[j].Program
		}
		return out[i].PrimussAncode < out[j].PrimussAncode
	})
	return out, nil
}

func itoa(i int) string {
	return fmt.Sprint(i)
}
