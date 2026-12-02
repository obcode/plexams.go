package plexams

import (
	"strings"

	"github.com/obcode/plexams.go/graph/model"
)

// studentZpaProgram is the program to send to the ZPA with a registration: the
// program the student is enrolled in (Primuss column Stg), in the ZPA's spelling.
//
// The registration belongs to the exam's program only in the sense that it came
// with that program's Sammelliste; the ZPA checks it against the enrolment and
// rejects any other program. stg is two-letter ("DC"), so the degree from the
// AASPF code ("B", "M") picks between DC and DC-M. A program the master data does
// not know (another faculty's, e.g. "RS") is sent as Primuss spells it.
//
// It returns "" when Primuss gave no program; the caller then falls back to the
// exam's program.
func studentZpaProgram(stg, degree string, programs []*model.StudyProgram) string {
	stg = strings.TrimSpace(stg)
	if stg == "" {
		return ""
	}
	code := func(p *model.StudyProgram) string {
		if p.ZpaCode != "" {
			return p.ZpaCode
		}
		return p.Shortname
	}

	// A program named with the degree ("DC-M") wins over the plain letters.
	if degree != "" {
		for _, p := range programs {
			if p.Shortname == stg+"-"+degree {
				return code(p)
			}
		}
	}

	var fitting []*model.StudyProgram
	for _, p := range programs {
		if p.Shortname != stg && p.ZpaCode != stg {
			continue
		}
		if p.Degree == nil || *p.Degree == "" || degree == "" ||
			strings.HasPrefix(strings.ToUpper(*p.Degree), strings.ToUpper(degree)) {
			fitting = append(fitting, p)
		}
	}
	if len(fitting) == 1 {
		return code(fitting[0])
	}
	return stg
}

// zpaProgramForReg resolves the program of one registration, falling back to the
// exam's program when Primuss gave none.
func zpaProgramForReg(reg *model.StudentReg, examZpaCode string, degrees map[int]string, programs []*model.StudyProgram) string {
	degree := ""
	if reg.Aaspf != nil {
		degree = degrees[*reg.Aaspf]
	}
	if p := studentZpaProgram(reg.Program, degree, programs); p != "" {
		return p
	}
	return examZpaCode
}

// dedupeZPAStudentRegs keeps the first registration per (ancode, mtknr) and
// returns how many were dropped.
func dedupeZPAStudentRegs(regs []*model.ZPAStudentReg) ([]*model.ZPAStudentReg, int) {
	type key struct {
		ancode int
		mtknr  string
	}
	seen := make(map[key]bool, len(regs))
	out := make([]*model.ZPAStudentReg, 0, len(regs))
	for _, r := range regs {
		k := key{r.AnCode, r.Mtknr}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out, len(regs) - len(out)
}
