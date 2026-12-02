package plexams

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/agnivade/levenshtein"
	set "github.com/deckarep/golang-set/v2"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

func (p *Plexams) ExamerInPlan(ctx context.Context) ([]*model.ExamerInPlan, error) {
	return p.dbClient.ExamerInPlan(ctx)
}

// ExamersWithExamsPlannedByMe returns the main examers of all planned exams that
// are planned by me (i.e. not flagged NotPlannedByMe), as full teachers, sorted
// by short name. This is the set of examers the planner is responsible for (e.g.
// for cover-page mails).
func (p *Plexams) ExamersWithExamsPlannedByMe(ctx context.Context) ([]*model.Teacher, error) {
	plannedExams, err := p.PlannedExams(ctx)
	if err != nil {
		return nil, err
	}

	examerIDs := set.NewSet[int]()
	for _, exam := range plannedExams {
		if exam.PlanEntry == nil {
			continue
		}
		if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
			continue
		}
		examerIDs.Add(exam.ZpaExam.MainExamerID)
	}

	teachers := make([]*model.Teacher, 0, examerIDs.Cardinality())
	for examerID := range examerIDs.Iter() {
		teacher, err := p.GetTeacher(ctx, examerID)
		if err != nil {
			log.Error().Err(err).Int("examerID", examerID).Msg("cannot get teacher")
			continue
		}
		teachers = append(teachers, teacher)
	}

	sort.Slice(teachers, func(i, j int) bool { return teachers[i].Shortname < teachers[j].Shortname })

	return teachers, nil
}

// primussExamIndex holds all Primuss exams of all programs loaded once, indexed by
// program -> ancode and program -> all exams. It lets connected exams be computed
// on the fly without per-exam/per-program DB lookups.
type primussExamIndex struct {
	byAncode  map[string]map[int]*model.PrimussExam
	byProgram map[string][]*model.PrimussExam
}

// buildPrimussExamIndex loads every program's Primuss exams once (~one query per
// program) and indexes them in memory.
func (p *Plexams) buildPrimussExamIndex(ctx context.Context, programs []string) (*primussExamIndex, error) {
	idx := &primussExamIndex{
		byAncode:  make(map[string]map[int]*model.PrimussExam, len(programs)),
		byProgram: make(map[string][]*model.PrimussExam, len(programs)),
	}
	for _, program := range programs {
		exams, err := p.dbClient.PrimussExamsForProgram(ctx, program)
		if err != nil {
			// a program may not be (fully) imported yet — treat as empty, do not fail
			log.Debug().Err(err).Str("program", program).Msg("cannot get primuss exams for program")
			continue
		}
		byAncode := make(map[int]*model.PrimussExam, len(exams))
		for _, exam := range exams {
			byAncode[exam.AnCode] = exam
		}
		idx.byAncode[program] = byAncode
		idx.byProgram[program] = exams
	}
	return idx, nil
}

// get returns the Primuss exam of a program/ancode from the index, if present.
func (idx *primussExamIndex) get(program string, ancode int) (*model.PrimussExam, bool) {
	if byAncode, ok := idx.byAncode[program]; ok {
		exam, ok := byAncode[ancode]
		return exam, ok
	}
	return nil, false
}

// computeConnectedZPAExam connects one ZPA exam to its Primuss registrations using
// the preloaded index (pure, no DB access).
func (p *Plexams) computeConnectedZPAExam(zpaExam *model.ZPAExam, allPrograms []string, idx *primussExamIndex, claimed map[primussKey]bool) *model.ConnectedExam {
	primussExams := make([]*model.PrimussExam, 0)
	warnings := make([]*model.ConnectedExamWarning, 0)

	// Connect via the primuss ancodes the ZPA exam carries.
	for _, primussAncode := range zpaExam.PrimussAncodes {
		if primussAncode.Ancode == 0 || primussAncode.Ancode == -1 {
			continue
		}

		// Skip old (retired) programs
		skipProgram := false
		for _, oldProgram := range p.zpa.oldprograms {
			if primussAncode.Program == oldProgram {
				skipProgram = true
				break
			}
		}
		if skipProgram {
			continue
		}

		primussExam, ok := idx.get(primussAncode.Program, primussAncode.Ancode)
		if !ok {
			warnings = append(warnings, primussNotFoundWarning(zpaExam, primussAncode.Program, primussAncode.Ancode, idx))
		} else {
			primussExams = append(primussExams, primussExam)
			if w := examerMismatchWarning(primussAncode.Program, primussAncode.Ancode, zpaExam.MainExamer, primussExam.MainExamer); w != nil {
				warnings = append(warnings, w)
			}
		}
	}

	// cap is only a hint; clamp it, as an exam can reference more primuss ancodes than
	// there are programs (e.g. before Primuss is imported) — a negative cap panics.
	otherProgramsCap := len(allPrograms) - len(zpaExam.PrimussAncodes)
	if otherProgramsCap < 0 {
		otherProgramsCap = 0
	}
	otherPrograms := make([]string, 0, otherProgramsCap)
OUTER:
	for _, aP := range allPrograms {
		for _, pe := range primussExams {
			if aP == pe.Program {
				continue OUTER
			}
		}
		otherPrograms = append(otherPrograms, aP)
	}

	var otherPrimussExams []*model.PrimussExam

	// A primuss exam with the same ancode in another program: a real additional
	// program when the examer matches, otherwise most likely a coincidental number
	// (e.g. MUC.DAI) — only a hint.
	for _, program := range otherPrograms {
		primussExam, ok := idx.get(program, zpaExam.AnCode)
		if ok {
			if claimed[primussKey{program, zpaExam.AnCode}] {
				continue // already connected to another exam — don't suggest
			}
			if otherPrimussExams == nil {
				otherPrimussExams = make([]*model.PrimussExam, 0)
			}
			otherPrimussExams = append(otherPrimussExams, primussExam)
			if sameExamer(zpaExam.MainExamer, primussExam.MainExamer) {
				warnings = append(warnings, primussRefWarning("warning",
					fmt.Sprintf("gleiche Nummer auch in %s/%d (%s: %s) — zusätzlicher Studiengang?",
						program, zpaExam.AnCode, primussExam.MainExamer, primussExam.Module),
					program, primussExam.AnCode, primussExam.Module, primussExam.MainExamer))
			} else {
				warnings = append(warnings, primussRefWarning("info",
					fmt.Sprintf("gleiche Nummer in %s/%d (anderer Prüfer: %s, %s) — vermutlich Zufall",
						program, zpaExam.AnCode, primussExam.MainExamer, primussExam.Module),
					program, primussExam.AnCode, primussExam.Module, primussExam.MainExamer))
			}
		}
	}

	// Fallback suggestion: for a program the exam belongs to (its groups) that we could
	// not connect at all, propose a primuss exam with the same examer and a similar
	// module — even with a different number (ZPA sometimes carries no primuss number,
	// e.g. an empty primussancodes list).
	covered := make(map[string]bool)
	for _, pe := range primussExams {
		covered[pe.Program] = true
	}
	for _, pe := range otherPrimussExams {
		covered[pe.Program] = true
	}
	allProgSet := make(map[string]bool, len(allPrograms))
	for _, ap := range allPrograms {
		allProgSet[ap] = true
	}
	for _, g := range zpaExam.Groups {
		if !allProgSet[g] || covered[g] {
			continue
		}
		if sug := suggestPrimussExam(idx, g, zpaExam.MainExamer, zpaExam.Module); sug != nil {
			if claimed[primussKey{g, sug.AnCode}] {
				continue // the suggestion is already connected to another exam
			}
			covered[g] = true
			warnings = append(warnings, primussRefWarning("warning",
				fmt.Sprintf("kein ZPA-Eintrag für %s — evtl. %s/%d (gleicher Prüfer %s, Modul „%s“)?",
					g, g, sug.AnCode, sug.MainExamer, sug.Module),
				g, sug.AnCode, sug.Module, sug.MainExamer))
		}
	}

	return &model.ConnectedExam{
		AddedPrograms:        []string{},
		DisconnectedPrograms: []string{},
		ZpaExam:              zpaExam,
		PrimussExams:         primussExams,
		OtherPrimussExams:    otherPrimussExams,
		Warnings:             warnings,
	}
}

// primussNotFoundWarning classifies a missing mapped primuss exam: when a likely
// counterpart (same examer, similar module) exists in the program it is a warning
// with a concrete suggestion, otherwise just an info (e.g. a program that isn't
// (fully) imported this semester).
func primussNotFoundWarning(zpaExam *model.ZPAExam, program string, ancode int, idx *primussExamIndex) *model.ConnectedExamWarning {
	if suggestion := suggestPrimussExam(idx, program, zpaExam.MainExamer, zpaExam.Module); suggestion != nil {
		return primussRefWarning("warning",
			fmt.Sprintf("%s/%d nicht gefunden — evtl. %s/%d (gleicher Prüfer, Modul „%s“)",
				program, ancode, program, suggestion.AnCode, suggestion.Module),
			program, suggestion.AnCode, suggestion.Module, suggestion.MainExamer)
	}
	return primussRefWarning("info",
		fmt.Sprintf("%s/%d nicht gefunden", program, ancode),
		program, ancode, "", "")
}

// primussRefWarning builds a warning that references a specific Primuss exam, so
// the GUI can offer an add/fix action and show the module name.
func primussRefWarning(level, message, program string, ancode int, module, examer string) *model.ConnectedExamWarning {
	w := &model.ConnectedExamWarning{Level: level, Message: message}
	if program != "" {
		w.Program = &program
	}
	if ancode != 0 {
		a := ancode
		w.Ancode = &a
	}
	if module != "" {
		w.Module = &module
	}
	if examer != "" {
		w.Examer = &examer
	}
	return w
}

// suggestPrimussExam looks in one program for a primuss exam with the same examer
// (surname) and a similar module name as the given ZPA exam.
func suggestPrimussExam(idx *primussExamIndex, program, zpaExamer, zpaModule string) *model.PrimussExam {
	for _, exam := range idx.byProgram[program] {
		if sameExamer(zpaExamer, exam.MainExamer) && similarModule(zpaModule, exam.Module) {
			return exam
		}
	}
	return nil
}

// examerMismatchWarning compares the ZPA and Primuss examer of a matched exam:
// identical -> nil (silent); same surname, different spelling -> info; different
// surname -> warning.
func examerMismatchWarning(program string, ancode int, zpaExamer, primussExamer string) *model.ConnectedExamWarning {
	if strings.TrimSpace(zpaExamer) == strings.TrimSpace(primussExamer) {
		return nil
	}
	if sameExamer(zpaExamer, primussExamer) {
		return primussRefWarning("info",
			fmt.Sprintf("Prüfer-Schreibweise weicht ab (%s/%d): ZPA „%s“ / Primuss „%s“", program, ancode, zpaExamer, primussExamer),
			program, ancode, "", primussExamer)
	}
	return primussRefWarning("warning",
		fmt.Sprintf("Prüfer unterschiedlich (%s/%d): ZPA „%s“ / Primuss „%s“", program, ancode, zpaExamer, primussExamer),
		program, ancode, "", primussExamer)
}

// examerSurname reduces a name to its lowercased surname for comparison:
// "Orehek, Martin" and "Orehek M." both -> "orehek".
func examerSurname(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.IndexAny(name, ","); i >= 0 {
		name = name[:i]
	} else if i := strings.IndexAny(name, " "); i >= 0 {
		name = name[:i]
	}
	return foldUmlauts(strings.ToLower(strings.TrimSpace(name)))
}

// foldUmlauts normalizes German umlaut spellings so that ASCII (ZPA) and umlaut
// (Primuss) variants of a name compare equal, e.g. "böhm" == "boehm".
func foldUmlauts(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
	return r.Replace(s)
}

func sameExamer(a, b string) bool {
	sa, sb := examerSurname(a), examerSurname(b)
	return sa != "" && sa == sb
}

// similarModule reports whether two module names are close (case-insensitive,
// whitespace-normalized): equal, one contains the other, or small edit distance.
func similarModule(a, b string) bool {
	na, nb := normalizeModule(a), normalizeModule(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb || strings.Contains(na, nb) || strings.Contains(nb, na) {
		return true
	}
	longer := len(na)
	if len(nb) > longer {
		longer = len(nb)
	}
	threshold := longer / 4
	if threshold < 2 {
		threshold = 2
	}
	return levenshtein.ComputeDistance(na, nb) <= threshold
}

func normalizeModule(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}

// withAddedPrimussAncodes returns a copy of an external exam whose Primuss ancodes
// are overridden per program by the manual mappings (source 'added'), exactly as
// mergePrimussAncodes does for ZPA exams. The stored external mapping stays the
// exam's identity for the joint import; only the connection follows the override.
func withAddedPrimussAncodes(exam *model.ZPAExam, added []model.ZPAPrimussAncodes) *model.ZPAExam {
	if len(added) == 0 {
		return exam
	}
	byProgram := make(map[string]int, len(exam.PrimussAncodes)+len(added))
	for _, pa := range append(slices.Clone(exam.PrimussAncodes), added...) {
		byProgram[pa.Program] = pa.Ancode
	}
	programs := make([]string, 0, len(byProgram))
	for program := range byProgram {
		programs = append(programs, program)
	}
	sort.Strings(programs)
	merged := make([]model.ZPAPrimussAncodes, 0, len(programs))
	for _, program := range programs {
		merged = append(merged, model.ZPAPrimussAncodes{Program: program, Ancode: byProgram[program]})
	}
	cp := *exam
	cp.PrimussAncodes = merged
	return &cp
}

// computeConnectedExternalExam connects one non-ZPA (locally created) exam to its
// Primuss registrations using the preloaded index (pure, no DB access). Manual
// mappings (added) override the imported Primuss ancode per program.
func computeConnectedExternalExam(stored *model.ZPAExam, added []model.ZPAPrimussAncodes, idx *primussExamIndex) *model.ConnectedExam {
	externalExam := withAddedPrimussAncodes(stored, added)
	primussExams := make([]*model.PrimussExam, 0)
	warnings := make([]*model.ConnectedExamWarning, 0)
	if isJointOrphan(stored) {
		warnings = append(warnings, primussRefWarning("warning",
			"Diese Prüfung gehört zu keiner Zeile aus dem Import des gemeinsamen Studiengangs mehr. Ein erneuter Import erkennt sie nicht wieder und legt die Prüfung womöglich ein zweites Mal an. Die passende Zeile auswählen und „Mit Import-Zeile verbinden“ klicken.",
			"", 0, "", ""))
	}
	for _, primuss := range externalExam.PrimussAncodes {
		if primuss.Ancode <= 0 {
			continue // switched off by hand (DisconnectPrimussAncode)
		}
		primussExam, ok := idx.get(primuss.Program, primuss.Ancode)
		if !ok {
			warnings = append(warnings, primussRefWarning("info",
				fmt.Sprintf("%s/%d nicht gefunden", primuss.Program, primuss.Ancode),
				primuss.Program, primuss.Ancode, "", ""))
			continue
		}
		primussExams = append(primussExams, primussExam)
	}

	return &model.ConnectedExam{
		AddedPrograms:        programsOf(added, false),
		DisconnectedPrograms: programsOf(added, true),
		ZpaExam:              externalExam,
		PrimussExams:         primussExams,
		OtherPrimussExams:    nil,
		Warnings:             warnings,
	}
}

// claimedPrimussKeys returns the (program, ancode) of every Primuss exam already mapped
// to some exam (any ZPA exam's primussAncodes — incl. manually added — and the external
// MUC.DAI exams), so suggestions never propose an already-connected Primuss exam.
func (p *Plexams) claimedPrimussKeys(ctx context.Context) (map[primussKey]bool, error) {
	fromZPA := false
	zpaExams, err := p.GetZPAExams(ctx, &fromZPA)
	if err != nil {
		return nil, err
	}
	claimed := make(map[primussKey]bool)
	add := func(exams []*model.ZPAExam) {
		for _, e := range exams {
			for _, pa := range e.PrimussAncodes {
				if pa.Ancode > 0 {
					claimed[primussKey{pa.Program, pa.Ancode}] = true
				}
			}
		}
	}
	add(zpaExams)
	if external, err := p.dbClient.ExternalExams(ctx); err == nil {
		added, err := p.dbClient.GetAddedAncodes(ctx)
		if err != nil {
			return nil, err
		}
		for i, e := range external {
			external[i] = withAddedPrimussAncodes(e, added[e.AnCode])
		}
		add(external)
	}
	return claimed, nil
}

// primussOwner is an exam a Primuss exam is connected to.
type primussOwner struct {
	ancode int
	module string
}

// primussOwners maps every Primuss exam (program, ancode) to the exams to plan and
// external exams it is connected to, with manual mappings applied.
func (p *Plexams) primussOwners(ctx context.Context) (map[primussKey][]primussOwner, error) {
	zpaExams, err := p.GetZpaExamsToPlan(ctx)
	if err != nil {
		return nil, err
	}
	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		return nil, err
	}
	added, err := p.dbClient.GetAddedAncodes(ctx)
	if err != nil {
		return nil, err
	}
	exams := slices.Clone(zpaExams)
	for _, e := range external {
		exams = append(exams, withAddedPrimussAncodes(e, added[e.AnCode]))
	}
	owners := make(map[primussKey][]primussOwner)
	for _, e := range exams {
		for _, pa := range e.PrimussAncodes {
			if pa.Ancode > 0 {
				key := primussKey{pa.Program, pa.Ancode}
				owners[key] = append(owners[key], primussOwner{e.AnCode, e.Module})
			}
		}
	}
	return owners, nil
}

// addSharedPrimussWarnings warns on an exam whose Primuss exam is also connected to
// another exam: its registrations would be counted for both, and the two exams
// would look like a conflict of every student with themselves.
func addSharedPrimussWarnings(exam *model.ConnectedExam, owners map[primussKey][]primussOwner) {
	for _, pe := range exam.PrimussExams {
		others := make([]string, 0)
		for _, o := range owners[primussKey{pe.Program, pe.AnCode}] {
			if o.ancode != exam.ZpaExam.AnCode {
				others = append(others, fmt.Sprintf("%d (%s)", o.ancode, o.module))
			}
		}
		if len(others) == 0 {
			continue
		}
		exam.Warnings = append(exam.Warnings, primussRefWarning("error",
			fmt.Sprintf("Primuss %s/%d ist auch mit %s verbunden. Die Anmeldungen würden doppelt gezählt; bitte nur eine Prüfung damit verbinden.",
				pe.Program, pe.AnCode, strings.Join(others, ", ")),
			pe.Program, pe.AnCode, pe.Module, pe.MainExamer))
	}
}

// GetConnectedExams computes all connected exams on the fly: it loads all Primuss
// exams once into an index and connects every ZPA-exam-to-plan and non-ZPA exam in
// memory, so the result is always consistent with the current data (no cache).
func (p *Plexams) GetConnectedExams(ctx context.Context) ([]*model.ConnectedExam, error) {
	allPrograms, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get programs")
		return nil, err
	}

	idx, err := p.buildPrimussExamIndex(ctx, allPrograms)
	if err != nil {
		return nil, err
	}

	claimed, err := p.claimedPrimussKeys(ctx)
	if err != nil {
		return nil, err
	}

	zpaExams, err := p.GetZpaExamsToPlan(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get zpa exams to plan")
		return nil, err
	}

	added, err := p.dbClient.GetAddedAncodes(ctx)
	if err != nil {
		return nil, err
	}

	exams := make([]*model.ConnectedExam, 0, len(zpaExams))
	for _, zpaExam := range zpaExams {
		exam := p.computeConnectedZPAExam(zpaExam, allPrograms, idx, claimed)
		exam.AddedPrograms = programsOf(added[zpaExam.AnCode], false)
		exam.DisconnectedPrograms = programsOf(added[zpaExam.AnCode], true)
		dropSuggestionsFor(exam, exam.DisconnectedPrograms)
		exams = append(exams, exam)
	}

	externalExams, err := p.dbClient.ExternalExams(ctx)
	orphans := make(map[int]*model.ZPAExam)
	if err == nil {
		for _, externalExam := range externalExams {
			exams = append(exams, computeConnectedExternalExam(externalExam, added[externalExam.AnCode], idx))
			if isJointOrphan(externalExam) {
				orphans[externalExam.AnCode] = externalExam
			}
		}
	}
	if err := p.addJointOrphanCandidates(ctx, exams, orphans); err != nil {
		return nil, err
	}

	owners, err := p.primussOwners(ctx)
	if err != nil {
		return nil, err
	}
	for _, exam := range exams {
		addSharedPrimussWarnings(exam, owners)
	}

	sort.Slice(exams, func(i, j int) bool { return exams[i].ZpaExam.AnCode < exams[j].ZpaExam.AnCode })

	return exams, nil
}

// programsOf returns the sorted programs of manually added Primuss mappings; never
// nil, as the GraphQL field is non-null. With disconnected it returns the programs
// whose mapping was switched off (manual mapping to ancode 0, see
// DisconnectPrimussAncode), otherwise those mapped to a real Primuss exam.
func programsOf(added []model.ZPAPrimussAncodes, disconnected bool) []string {
	programs := make([]string, 0, len(added))
	for _, a := range added {
		if (a.Ancode <= 0) == disconnected {
			programs = append(programs, a.Program)
		}
	}
	sort.Strings(programs)
	return programs
}

// dropSuggestionsFor removes the "same number in program X" / "maybe X/n" hints and
// candidates for programs a planner switched off on purpose: they would only
// suggest connecting the very Primuss exam that was just disconnected.
func dropSuggestionsFor(exam *model.ConnectedExam, programs []string) {
	if len(programs) == 0 {
		return
	}
	exam.OtherPrimussExams = slices.DeleteFunc(exam.OtherPrimussExams, func(pe *model.PrimussExam) bool {
		return slices.Contains(programs, pe.Program)
	})
	exam.Warnings = slices.DeleteFunc(exam.Warnings, func(w *model.ConnectedExamWarning) bool {
		return w.Program != nil && slices.Contains(programs, *w.Program)
	})
}

// GetConnectedExam computes a single connected exam on the fly.
func (p *Plexams) GetConnectedExam(ctx context.Context, ancode int) (*model.ConnectedExam, error) {
	allPrograms, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get programs")
		return nil, err
	}

	idx, err := p.buildPrimussExamIndex(ctx, allPrograms)
	if err != nil {
		return nil, err
	}

	claimed, err := p.claimedPrimussKeys(ctx)
	if err != nil {
		return nil, err
	}

	if ancode < 1000 {
		zpaExam, err := p.dbClient.GetZpaExamByAncode(ctx, ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", ancode).Msg("cannot get zpa exam")
			return nil, err
		}
		added, err := p.dbClient.GetAddedAncodesForAncode(ctx, ancode)
		if err != nil {
			return nil, err
		}
		exam := p.computeConnectedZPAExam(zpaExam, allPrograms, idx, claimed)
		exam.AddedPrograms = programsOf(added, false)
		exam.DisconnectedPrograms = programsOf(added, true)
		dropSuggestionsFor(exam, exam.DisconnectedPrograms)
		return p.withSharedPrimussWarnings(ctx, exam)
	}

	externalExam, err := p.dbClient.ExternalExam(ctx, ancode)
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot get non zpa exam")
		return nil, err
	}
	added, err := p.dbClient.GetAddedAncodesForAncode(ctx, ancode)
	if err != nil {
		return nil, err
	}
	exam := computeConnectedExternalExam(externalExam, added, idx)
	if isJointOrphan(externalExam) {
		if err := p.addJointOrphanCandidates(ctx, []*model.ConnectedExam{exam}, map[int]*model.ZPAExam{ancode: externalExam}); err != nil {
			return nil, err
		}
	}
	return p.withSharedPrimussWarnings(ctx, exam)
}

func (p *Plexams) withSharedPrimussWarnings(ctx context.Context, exam *model.ConnectedExam) (*model.ConnectedExam, error) {
	owners, err := p.primussOwners(ctx)
	if err != nil {
		return nil, err
	}
	addSharedPrimussWarnings(exam, owners)
	return exam, nil
}

// AddPrimussAncode adds a Primuss ancode mapping to a ZPA exam and returns the
// freshly computed connected exam.
func (p *Plexams) AddPrimussAncode(ctx context.Context, zpaAncode int, program string, primussAncode int) (*model.ConnectedExam, error) {
	if primussAncode <= 0 {
		return nil, fmt.Errorf("Primuss-Ancode %d ist ungültig; zum Trennen einer Zuordnung „trennen“ verwenden", primussAncode)
	}
	if err := p.dbClient.AddAncode(ctx, zpaAncode, program, primussAncode); err != nil {
		return nil, err
	}
	return p.GetConnectedExam(ctx, zpaAncode)
}

// DisconnectPrimussAncode switches off the Primuss mapping of a program for an exam,
// including one ZPA delivers (which cannot be deleted, as the next ZPA import would
// bring it back). It is stored as a manual mapping to ancode 0, which overrides the
// ZPA one per program and is skipped wherever Primuss data is looked up. Undone by
// RemovePrimussAncode. Used when ZPA links a Primuss exam to the wrong exam.
func (p *Plexams) DisconnectPrimussAncode(ctx context.Context, zpaAncode int, program string) (*model.ConnectedExam, error) {
	if err := p.dbClient.AddAncode(ctx, zpaAncode, program, 0); err != nil {
		return nil, err
	}
	return p.GetConnectedExam(ctx, zpaAncode)
}

// RemovePrimussAncode removes a (manually added) Primuss ancode mapping of a program
// from a ZPA exam and returns the freshly computed connected exam. For a mapping that
// overrode or switched off a ZPA one, the ZPA mapping applies again.
func (p *Plexams) RemovePrimussAncode(ctx context.Context, zpaAncode int, program string) (*model.ConnectedExam, error) {
	if _, err := p.dbClient.RemoveAddedAncode(ctx, zpaAncode, program); err != nil {
		return nil, err
	}
	return p.GetConnectedExam(ctx, zpaAncode)
}

// ConnectExam connects a Primuss exam (same ancode, given program) to a ZPA exam by
// adding the Primuss ancode mapping; the connected exam is computed live afterwards.
func (p *Plexams) ConnectExam(ancode int, program string) error {
	ctx := context.Background()
	connectedExam, err := p.GetConnectedExam(ctx, ancode)
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot get connected exam")
		return err
	}

	for _, primussExam := range connectedExam.PrimussExams {
		if primussExam.AnCode == ancode && primussExam.Program == program {
			log.Debug().Msg("primuss exam already connected")
			return fmt.Errorf("primuss exam already connected")
		}
	}

	if _, err := p.GetPrimussExam(ctx, program, ancode); err != nil {
		log.Error().Err(err).Str("program", program).Int("ancode", ancode).Msg("cannot get primuss exam")
		return err
	}

	return p.dbClient.AddAncode(ctx, ancode, program, ancode)
}

func (p *Plexams) ExamInfo(ancode int) (string, error) {
	ctx := context.Background()
	found := false
	exam, err := p.PlannedExam(ctx, ancode)
	module, mainExamer := "", ""
	var planEntry *model.PlanEntry
	if err != nil {
		exam, err := p.ExamByAncode(ctx, ancode)
		if err == nil && exam != nil {
			found = true
			module = exam.Module
			mainExamer = exam.MainExamer
			planEntry, err = p.dbClient.PlanEntry(ctx, ancode)
			if err != nil {
				log.Debug().Int("ancode", ancode).
					Msg("not planned yet")
			}
		}
	} else {
		found = true
		module = exam.ZpaExam.Module
		mainExamer = exam.ZpaExam.MainExamer
		planEntry = exam.PlanEntry
	}

	if !found {
		return fmt.Sprintf("no exam for ancode %d found", ancode), nil
	}

	var sb strings.Builder

	fmt.Fprintf(&sb, "%5d. %s (%s)", ancode, module, mainExamer)
	if planEntry != nil && planEntry.Starttime != nil {
		fmt.Fprintf(&sb, "\n    Termin: %s", planEntry.Starttime.Format("02.01.06, 15:04 Uhr"))
	} else {
		sb.WriteString("\n    Termin: fehlt")
	}

	return sb.String(), nil
}

func (p *Plexams) ExamsWithoutDuration() (string, error) {
	ctx := context.Background()
	exams, err := p.AssembledExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get zpa exams to plan")
		return "", err
	}
	var sb strings.Builder

	for _, exam := range exams {
		if exam.MaxDuration > 0 {
			continue
		}
		if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
			continue
		}
		fmt.Fprintf(&sb, "%5d. %s (%s) %v\n", exam.Ancode, exam.ZpaExam.Module, exam.ZpaExam.MainExamer, exam.ZpaExam.Groups)
	}

	return sb.String(), nil
}
