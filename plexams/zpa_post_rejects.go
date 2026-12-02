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
	// matriculation numbers in the ZPA's messages; the GUI names students instead
	reMtknrInMsg = regexp.MustCompile(`\s*\(?\b\d{6,}\b\)?`)
)

// rejectReason is one reason the ZPA gave for rejecting a registration, in the
// planner's words. Registrations with the same label are listed together; detail
// is what is specific to the single registration.
type rejectReason struct {
	label  string
	detail string
}

// rejectReasons translates the ZPA's per-field complaints about a registration.
func rejectReasons(reg *model.ZPAStudentReg, e *model.ZPAStudentRegError) []rejectReason {
	var reasons []rejectReason
	if e.Program != "" {
		if m := reProgramMismatch.FindStringSubmatch(e.Program); m != nil {
			zpaProgram := m[2]
			if m[2] == reg.Program {
				zpaProgram = m[1]
			}
			reasons = append(reasons, rejectReason{
				label:  "Studiengang passt nicht zur Einschreibung im ZPA",
				detail: fmt.Sprintf("Plexams meldet %s, laut ZPA eingeschrieben in %s", reg.Program, zpaProgram),
			})
		} else {
			reasons = append(reasons, other("Studiengang", e.Program))
		}
	}
	if e.Mtknr != "" {
		reasons = append(reasons, other("Matrikelnummer", e.Mtknr))
	}
	if e.AnCode != "" {
		reasons = append(reasons, other("Prüfungsnummer", e.AnCode))
	}
	if e.Exam != "" {
		reasons = append(reasons, other("Prüfung", e.Exam))
	}
	if e.Semester != "" {
		reasons = append(reasons, other("Semester", e.Semester))
	}
	return reasons
}

func other(field, msg string) rejectReason {
	msg = strings.TrimSpace(reMtknrInMsg.ReplaceAllString(msg, ""))
	return rejectReason{label: field + " — Meldung des ZPA: " + msg}
}

// reportRejectedRegs lists the rejected registrations grouped by reason, naming
// exam and student instead of codes and matriculation numbers.
func (p *Plexams) reportRejectedRegs(ctx context.Context, reporter Reporter, rejected []*model.RegWithError, names map[string]string) {
	if len(rejected) == 0 {
		return
	}

	examNames := make(map[int]string)
	examName := func(ancode int) string {
		if n, ok := examNames[ancode]; ok {
			return n
		}
		n := ""
		if exam, err := p.ExamByAncode(ctx, ancode); err == nil && exam != nil {
			n = exam.Module
		}
		examNames[ancode] = n
		return n
	}

	type entry struct {
		ancode int
		line   string
	}
	groups := make(map[string][]entry)
	for _, r := range rejected {
		reg := r.Registration
		student := names[reg.Mtknr]
		if student == "" {
			student = "ohne Namen"
		}
		exam := fmt.Sprintf("%d", reg.AnCode)
		if n := examName(reg.AnCode); n != "" {
			exam += " " + n
		}
		for _, reason := range rejectReasons(reg, r.Error) {
			line := fmt.Sprintf("%s — %s (%s)", exam, student, reg.Program)
			if reason.detail != "" {
				line += ": " + reason.detail
			}
			groups[reason.label] = append(groups[reason.label], entry{reg.AnCode, line})
		}
	}

	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(groups[keys[i]]) != len(groups[keys[j]]) {
			return len(groups[keys[i]]) > len(groups[keys[j]])
		}
		return keys[i] < keys[j]
	})

	reporter.Warnf("Das ZPA hat %d Anmeldungen nicht angenommen:", len(rejected))
	for _, k := range keys {
		entries := groups[k]
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].ancode < entries[j].ancode })
		reporter.Warnf("%s (%d):", k, len(entries))
		for _, e := range entries {
			reporter.Printf("  %s\n", e.line)
		}
	}
}
