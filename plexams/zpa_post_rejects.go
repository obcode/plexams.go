package plexams

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/obcode/plexams.go/graph/model"
)

var (
	// "Does not meet student's (12345678) program: DA != RS"
	reProgramMismatch = regexp.MustCompile(`program:\s*(\S+)\s*!=\s*(\S+)`)
	// "Exam does not exist: 2026 WS / 161"
	reExamUnknown = regexp.MustCompile(`(?i)exam does not exist`)
	// matriculation numbers in the ZPA's messages; the GUI names students instead
	reMtknrInMsg = regexp.MustCompile(`\s*\(?\b\d{6,}\b\)?`)
)

// rejectReason is one reason the ZPA gave for rejecting a registration.
type rejectReason struct {
	kind       model.ZPARegRejectionKind
	zpaProgram string
	reason     string // German, for display
	zpaMessage string // the ZPA's text without matriculation numbers
}

// rejectReasons translates the ZPA's per-field complaints about a registration.
func rejectReasons(reg *model.ZPAStudentReg, e *model.ZPAStudentRegError) []rejectReason {
	if e.NotConnected {
		return []rejectReason{{
			kind: model.ZPARegRejectionKindNotConnected,
			reason: fmt.Sprintf("Die Primuss-Prüfung %s/%d ist keiner ZPA-Prüfung zugeordnet und wurde nicht gesendet",
				e.ListProgram, reg.AnCode),
		}}
	}
	var reasons []rejectReason
	add := func(field, msg string) {
		if msg == "" {
			return
		}
		clean := strings.TrimSpace(reMtknrInMsg.ReplaceAllString(msg, ""))
		r := rejectReason{kind: model.ZPARegRejectionKindOther, zpaMessage: clean,
			reason: field + ": " + clean + " (Meldung des ZPA)"}
		switch {
		case field == "Studiengang" && reProgramMismatch.MatchString(msg):
			m := reProgramMismatch.FindStringSubmatch(msg)
			r.zpaProgram = m[2]
			if m[2] == reg.Program {
				r.zpaProgram = m[1]
			}
			r.kind = model.ZPARegRejectionKindProgramMismatch
			r.reason = fmt.Sprintf("Plexams meldet %s, laut ZPA eingeschrieben in %s", reg.Program, r.zpaProgram)
		case reExamUnknown.MatchString(msg):
			r.kind = model.ZPARegRejectionKindExamUnknown
			r.reason = "Das ZPA kennt diese Prüfung in diesem Semester nicht"
		}
		reasons = append(reasons, r)
	}
	add("Studiengang", e.Program)
	add("Matrikelnummer", e.Mtknr)
	add("Ancode", e.AnCode)
	add("Prüfung", e.Exam)
	add("Semester", e.Semester)
	return reasons
}

// kindLabel names a group of rejections in the upload log.
func kindLabel(k model.ZPARegRejectionKind) string {
	switch k {
	case model.ZPARegRejectionKindProgramMismatch:
		return "Studiengang passt nicht zur Einschreibung im ZPA"
	case model.ZPARegRejectionKindExamUnknown:
		return "Prüfung ist im ZPA nicht bekannt"
	case model.ZPARegRejectionKindNotConnected:
		return "keiner ZPA-Prüfung zugeordnet, nicht gesendet"
	default:
		return "sonstige Gründe"
	}
}

// ZpaRegRejections returns the registrations the ZPA refused on the last upload,
// with exam and student resolved, one entry per reason.
func (p *Plexams) ZpaRegRejections(ctx context.Context) ([]*model.ZPARegRejection, error) {
	regsWithErrors, err := p.dbClient.GetRegsWithErrors(ctx)
	if err != nil {
		return nil, err
	}
	return p.resolveRejections(ctx, regsWithErrors, nil)
}

// resolveRejections enriches the rejected registrations. names may hold known
// student names; missing ones are looked up in the prepared registrations.
func (p *Plexams) resolveRejections(ctx context.Context, regsWithErrors []*model.RegWithError, names map[string]string) ([]*model.ZPARegRejection, error) {
	toPlan := make(map[int]bool)
	if exams, err := p.dbClient.GetZPAExamsToPlan(ctx); err == nil {
		for _, e := range exams {
			toPlan[e.AnCode] = true
		}
	} else {
		return nil, err
	}

	type examInfo struct {
		exam               *model.ZPAExam
		module, mainExamer string
		inZPA, external    bool
		primussPrograms    []string
	}
	exams := make(map[int]*examInfo)
	exam := func(ancode int) *examInfo {
		if e, ok := exams[ancode]; ok {
			return e
		}
		e := &examInfo{primussPrograms: []string{}}
		if z, err := p.dbClient.GetZpaExamByAncode(ctx, ancode); err == nil && z != nil {
			e.exam, e.module, e.mainExamer, e.inZPA = z, z.Module, z.MainExamer, true
		} else if x, err := p.dbClient.ExternalExam(ctx, ancode); err == nil && x != nil {
			e.exam, e.module, e.mainExamer, e.external = x, x.Module, x.MainExamer, true
		}
		if pes, err := p.dbClient.GetPrimussExamsForAncode(ctx, ancode); err == nil {
			for _, pe := range pes {
				e.primussPrograms = append(e.primussPrograms, pe.Program)
				if e.module == "" {
					e.module, e.mainExamer = pe.Module, pe.MainExamer
				}
			}
			sort.Strings(e.primussPrograms)
		}
		exams[ancode] = e
		return e
	}

	if names == nil {
		names = make(map[string]string)
	}
	name := func(mtknr string) string {
		if n, ok := names[mtknr]; ok {
			return n
		}
		n := ""
		if s, err := p.dbClient.StudentByMtknr(ctx, mtknr); err == nil && s != nil {
			n = s.Name
		}
		names[mtknr] = n
		return n
	}

	// A registration that was not sent carries its Primuss ancode, which may be
	// the number of an unrelated ZPA exam (362 for registrations that belong to
	// 434): describe it from Primuss only.
	primussOnly := func(program string, ancode int) *examInfo {
		e := &examInfo{primussPrograms: []string{program}}
		if pe, err := p.dbClient.GetPrimussExam(ctx, program, ancode); err == nil && pe != nil {
			e.module, e.mainExamer = pe.Module, pe.MainExamer
		}
		return e
	}

	out := make([]*model.ZPARegRejection, 0, len(regsWithErrors))
	for _, rwe := range regsWithErrors {
		reg := rwe.Registration
		var e *examInfo
		if rwe.Error != nil && rwe.Error.NotConnected {
			e = primussOnly(rwe.Error.ListProgram, reg.AnCode)
		} else {
			e = exam(reg.AnCode)
		}
		for _, r := range rejectReasons(reg, rwe.Error) {
			rej := &model.ZPARegRejection{
				Ancode:          reg.AnCode,
				Exam:            e.exam,
				MainExamer:      nonEmpty(e.mainExamer),
				Module:          nonEmpty(e.module),
				ExamInZpa:       e.inZPA,
				ExamToPlan:      toPlan[reg.AnCode] && (rwe.Error == nil || !rwe.Error.NotConnected),
				ExamExternal:    e.external,
				PrimussPrograms: e.primussPrograms,
				Mtknr:           reg.Mtknr,
				Name:            name(reg.Mtknr),
				Program:         reg.Program,
				ZpaProgram:      nonEmpty(r.zpaProgram),
				Kind:            r.kind,
				Reason:          r.reason,
				ZpaMessage:      r.zpaMessage,
			}
			out = append(out, rej)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Ancode != out[j].Ancode {
			return out[i].Ancode < out[j].Ancode
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// reportRejectedRegs summarises the rejected registrations in the upload log;
// the details are on the page of rejected registrations.
func (p *Plexams) reportRejectedRegs(ctx context.Context, reporter Reporter, rejected []*model.RegWithError, names map[string]string) {
	if len(rejected) == 0 {
		return
	}
	rejections, err := p.resolveRejections(ctx, rejected, names)
	if err != nil {
		warnCodef(reporter, WarnCodeZPARegRejections, "%d Anmeldungen sind nicht im ZPA; die Gründe konnten nicht aufbereitet werden.", len(rejected))
		return
	}

	type group struct {
		count   int
		ancodes map[int]bool
	}
	groups := make(map[model.ZPARegRejectionKind]*group)
	for _, r := range rejections {
		g, ok := groups[r.Kind]
		if !ok {
			g = &group{ancodes: make(map[int]bool)}
			groups[r.Kind] = g
		}
		g.count++
		g.ancodes[r.Ancode] = true
	}

	warnCodef(reporter, WarnCodeZPARegRejections, "%d Anmeldungen sind nicht im ZPA:", len(rejected))
	for _, k := range model.AllZPARegRejectionKind {
		if g, ok := groups[k]; ok {
			reporter.Printf("  %s: %d Anmeldungen, %d Prüfungen\n", kindLabel(k), g.count, len(g.ancodes))
		}
	}
}
