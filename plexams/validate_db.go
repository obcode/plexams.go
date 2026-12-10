package plexams

import (
	"context"
	"slices"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

// knownAncodes returns the set of ancodes that legitimately exist as exams we know
// about this semester: the ZPA exams selected to be planned plus the external
// (non-ZPA / MUC.DAI) exams. Plan entries, planned rooms, constraints and the various
// per-exam overrides should only ever reference an ancode from this set — anything else
// is a dangling reference (a leftover after an exam was removed or a re-import).
func (p *Plexams) knownAncodes(ctx context.Context) (map[int]bool, error) {
	known := make(map[int]bool)

	toPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get zpa exams to plan")
		return nil, err
	}
	for _, exam := range toPlan {
		known[exam.AnCode] = true
	}

	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get external exams")
		return nil, err
	}
	for _, exam := range external {
		known[exam.AnCode] = true
	}

	return known, nil
}

// knownAncodeForPrimuss maps a Primuss exam (program, Primuss ancode) to the internal
// ancode of the known exam it belongs to. The Primuss ancode is program-scoped and
// is NOT an internal ancode: for a joint-program exam they always differ, and an
// unrelated FK07 exam may carry the same number. A Primuss exam no known exam (or
// more than one) claims is left out.
func (p *Plexams) knownAncodeForPrimuss(ctx context.Context) (map[primussKey]int, error) {
	toPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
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

	owners := make(map[primussKey]map[int]bool)
	claim := func(ancode int, primuss []model.ZPAPrimussAncodes) {
		for _, pa := range primuss {
			if pa.Ancode <= 0 {
				continue // -1: group without an ancode, 0: mapping switched off
			}
			key := primussKey{pa.Program, pa.Ancode}
			if owners[key] == nil {
				owners[key] = make(map[int]bool)
			}
			owners[key][ancode] = true
		}
	}
	for _, exam := range toPlan {
		claim(exam.AnCode, exam.PrimussAncodes) // includes the added mappings
	}
	for _, exam := range external {
		// a manual mapping replaces the imported one of its program
		perProgram := make(map[string]model.ZPAPrimussAncodes)
		for _, pa := range append(append([]model.ZPAPrimussAncodes{}, exam.PrimussAncodes...), added[exam.AnCode]...) {
			perProgram[pa.Program] = pa
		}
		for _, pa := range perProgram {
			claim(exam.AnCode, []model.ZPAPrimussAncodes{pa})
		}
	}

	result := make(map[primussKey]int, len(owners))
	for key, ancodes := range owners {
		if len(ancodes) != 1 {
			continue
		}
		for ancode := range ancodes {
			result[key] = ancode
		}
	}
	return result, nil
}

// startKey is the canonical map key for an absolute start time, robust against
// time.Time's monotonic-clock / location comparison pitfalls. Two placements share a
// start iff their startKeys are equal.
func startKey(t time.Time) string {
	return t.Format("2006-01-02T15:04")
}

// fmtStart renders an absolute start time for user-facing messages, or a placeholder
// when the entity is not (yet) placed.
func fmtStart(t *time.Time) string {
	if t == nil {
		return "nicht geplant"
	}
	return t.Format("02.01.2006 15:04")
}

// validStarttimes returns the set (by startKey) of allowed exam start times a plan
// entry or planned room may use: the regular exam slots plus every joint program's
// reserved slots (used by external exams). A start time outside this set is only
// legitimate for an external exam whose time lies outside our exam period.
func (p *Plexams) validStarttimes() map[string]bool {
	starts := make(map[string]bool)
	for _, s := range p.semesterConfig.Slots {
		starts[startKey(s.Starttime)] = true
	}
	for _, jps := range p.semesterConfig.JointProgramSlots {
		if jps == nil {
			continue
		}
		for _, s := range jps.Slots {
			starts[startKey(s.Starttime)] = true
		}
	}
	return starts
}

// sameDate reports whether a and b fall on the same calendar day.
func sameDate(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// ValidateDBPlanEntries checks the structural integrity of the plan collection: no
// ancode planned twice, every planned ancode is a real exam, every entry sits in a
// valid slot (or is a legitimate external-time-only entry), and the slot/external-time
// fields are mutually consistent.
func (p *Plexams) ValidateDBPlanEntries(reporter Reporter) (*model.ValidationReport, error) {
	ctx := context.Background()
	v := newValidation(reporter, "db-plan-entries", "prüfe die gespeicherten Termine")

	planEntries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planEntries")
		return nil, err
	}

	v.step("collecting known exams")
	known, err := p.knownAncodes(ctx)
	if err != nil {
		return nil, err
	}
	validStarts := p.validStarttimes()

	// ExamsAt reads a slot through the assembled-exam cache and skips an entry the
	// cache does not know. External exams are never assembled, so only a ZPA exam
	// missing from the cache is an inconsistency worth reporting.
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return nil, err
	}
	assembledAncodes := make(map[int]bool, len(assembled))
	for _, exam := range assembled {
		assembledAncodes[exam.Ancode] = true
	}
	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		return nil, err
	}
	externalAncodes := make(map[int]bool, len(external))
	for _, exam := range external {
		externalAncodes[exam.AnCode] = true
	}

	v.step("prüfe die gespeicherten Termine")
	planEntryMap := make(map[int]*model.PlanEntry)
	for _, planEntry := range planEntries {
		if other, ok := planEntryMap[planEntry.Ancode]; ok {
			v.errorf(ref{Ancode: ptr(planEntry.Ancode), Starttime: planEntry.Starttime}.hint("Im Prüfungsplan die Prüfung auf den richtigen Termin setzen; bleibt der Fehler, der Plexams-Betreuung melden."),
				"Die Prüfung mit Ancode %d hat zwei Termine gleichzeitig: %s und %s.",
				planEntry.Ancode, fmtStart(other.Starttime), fmtStart(planEntry.Starttime))
			continue
		}
		planEntryMap[planEntry.Ancode] = planEntry

		if !known[planEntry.Ancode] {
			v.errorf(ref{Ancode: ptr(planEntry.Ancode), Starttime: planEntry.Starttime}.hint("Vermutlich wurde die Prüfung nach dem Planen abgewählt oder im ZPA entfernt. Unter „Prüfungen auswählen & Vorgaben“ prüfen, ob sie geplant werden soll."),
				"Für Ancode %d ist ein Termin gespeichert, aber es gibt dazu keine Prüfung mehr (weder zu planen noch von einer anderen Fakultät).", planEntry.Ancode)
		} else if !externalAncodes[planEntry.Ancode] && !assembledAncodes[planEntry.Ancode] {
			v.warnf(ref{Ancode: ptr(planEntry.Ancode), Starttime: planEntry.Starttime, Code: FindingPlanEntryNotAssembled}.hint("Unter „Aufbereitete Prüfungen“ neu generieren."),
				"Die Prüfung mit Ancode %d hat einen Termin, ist aber noch nicht aufbereitet. Solange erscheint sie nicht im Prüfungsplan und wird bei Räumen und Aufsichten nicht berücksichtigt.",
				planEntry.Ancode)
		}

		switch {
		case planEntry.Starttime == nil:
			// present in the plan but carries no start time → not actually placed.
			v.errorf(ref{Ancode: ptr(planEntry.Ancode), Starttime: planEntry.Starttime}.hint("Im Prüfungsplan einen Termin setzen."),
				"Die Prüfung mit Ancode %d ist im Plan eingetragen, hat aber keinen Termin.", planEntry.Ancode)
		case !validStarts[startKey(*planEntry.Starttime)] && !planEntry.External:
			// a start time that matches no allowed slot start is only legitimate for an
			// external exam whose time lies outside our exam period.
			v.errorf(ref{Ancode: ptr(planEntry.Ancode), Starttime: planEntry.Starttime}.hint("Die Prüfung im Prüfungsplan auf eine erlaubte Startzeit verschieben, oder die Startzeiten in der Semester-Konfiguration ergänzen."),
				"Die Prüfung mit Ancode %d liegt am %s. Diese Startzeit sieht die Semester-Konfiguration nicht vor.",
				planEntry.Ancode, planEntry.Starttime.Format("02.01.2006 15:04"))
		}
	}

	return v.finish(), nil
}

// ValidateDBConstraints checks the constraints collection for dangling references and
// for the one plan-vs-constraint invariant not covered by ValidateConstraints: a
// FixedDay constraint must match the day the exam is actually planned on (the FIXME in
// ValidateConstraints). SameSlot / FixedTime / ExcludeDays / PossibleDays are validated
// by ValidateConstraints and deliberately not repeated here.
func (p *Plexams) ValidateDBConstraints(reporter Reporter) (*model.ValidationReport, error) {
	ctx := context.Background()
	v := newValidation(reporter, "db-constraints", "prüfe die gespeicherten Vorgaben")

	constraints, err := p.dbClient.GetConstraints(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get constraints")
		return nil, err
	}

	v.step("collecting known exams and plan entries")
	known, err := p.knownAncodes(ctx)
	if err != nil {
		return nil, err
	}
	planEntries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planEntries")
		return nil, err
	}
	planEntryMap := make(map[int]*model.PlanEntry, len(planEntries))
	for _, pe := range planEntries {
		planEntryMap[pe.Ancode] = pe
	}

	v.step("validating constraints")
	for _, c := range constraints {
		if !known[c.Ancode] {
			v.warnf(ref{Ancode: ptr(c.Ancode)}.hint("Meist harmlos: die Prüfung wurde abgewählt oder im ZPA entfernt. Die Vorgaben wirken nicht."),
				"Für Ancode %d sind Vorgaben gespeichert, aber es gibt dazu keine Prüfung mehr.", c.Ancode)
		}

		if c.FixedDay != nil {
			pe, ok := planEntryMap[c.Ancode]
			switch {
			case !ok || pe.Starttime == nil:
				v.warnf(ref{Ancode: ptr(c.Ancode)}.hint("Die Prüfung im Prüfungsplan an diesem Tag einplanen oder den Terminplan generieren."),
					"Die Prüfung mit Ancode %d ist per Vorgabe auf den %s festgelegt, hat aber noch keinen Termin.", c.Ancode, c.FixedDay.Format("02.01.2006"))
			case !sameDate(*pe.Starttime, *c.FixedDay):
				v.errorf(ref{Ancode: ptr(c.Ancode), Starttime: pe.Starttime}.hint("Die Prüfung auf den festgelegten Tag verschieben, oder die Vorgabe ändern, wenn der neue Tag gewollt ist."),
					"Die Prüfung mit Ancode %d ist per Vorgabe auf den %s festgelegt, liegt aber am %s.",
					c.Ancode, c.FixedDay.Format("02.01.2006"), pe.Starttime.Format("02.01.2006"))
			}
		}
	}

	return v.finish(), nil
}

// ValidateDBRooms checks the integrity of the planned_rooms collection — the main open
// TODO ("all planned_rooms okay? especially after moving an exam? room -> slot ->
// ancode sameslot?"). It verifies every planned room belongs to a planned exam and
// sits in that exam's slot, references a real active room, seats only registered
// students, seats no student twice for the same exam, and carries a valid NTA
// reference.
func (p *Plexams) ValidateDBRooms(reporter Reporter) (*model.ValidationReport, error) {
	ctx := context.Background()
	v := newValidation(reporter, "db-rooms", "prüfe die gespeicherten Räume")

	plannedRooms, err := p.dbClient.PlannedRooms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planned rooms")
		return nil, err
	}

	v.step("collecting plan entries, rooms, regs and ntas")
	planEntries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planEntries")
		return nil, err
	}
	planEntryMap := make(map[int]*model.PlanEntry, len(planEntries))
	for _, pe := range planEntries {
		planEntryMap[pe.Ancode] = pe
	}

	globalRooms, err := p.dbClient.Rooms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get rooms")
		return nil, err
	}
	roomMap := make(map[string]*model.Room, len(globalRooms))
	for _, r := range globalRooms {
		roomMap[r.Name] = r
	}

	regs, err := p.regsPerAncode(ctx)
	if err != nil {
		return nil, err
	}

	ntas, err := p.dbClient.Ntas(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get ntas")
		return nil, err
	}
	ntaMap := make(map[string]*model.NTA, len(ntas))
	for _, n := range ntas {
		ntaMap[n.Mtknr] = n
	}

	// seatedForAncode tracks, per ancode, the mtknrs already seated, to catch a student
	// seated twice for the same exam.
	seatedForAncode := make(map[int]map[string]string) // ancode -> mtknr -> roomName

	v.step("prüfe die gespeicherten Räume")
	for _, pr := range plannedRooms {
		roomRef := ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), Starttime: pr.Starttime}

		// room must reference a planned exam, at the same start time.
		pe, ok := planEntryMap[pr.Ancode]
		switch {
		case !ok:
			v.errorf(roomRef.hint("Unter „Räume generieren“ die Räume neu generieren."), "Raum %s ist am %s für die Prüfung mit Ancode %d eingetragen, aber diese Prüfung hat keinen Termin mehr.",
				pr.RoomName, fmtStart(pr.Starttime), pr.Ancode)
		case pe.Starttime == nil:
			v.errorf(roomRef.hint("Der Prüfung einen Termin geben und danach die Räume neu generieren."), "Raum %s ist für die Prüfung mit Ancode %d eingetragen, aber die Prüfung hat keinen Termin.",
				pr.RoomName, pr.Ancode)
		case pr.Starttime == nil || !pr.Starttime.Equal(*pe.Starttime):
			v.errorf(roomRef.hint("Unter „Räume generieren“ die Räume neu generieren."), "Raum %s ist für die Prüfung mit Ancode %d am %s eingetragen, die Prüfung liegt aber am %s. Die Prüfung wurde wohl nach der Raumplanung verschoben.",
				pr.RoomName, pr.Ancode, fmtStart(pr.Starttime), fmtStart(pe.Starttime))
		}

		// room must exist in the global room master data and be active.
		if room, ok := roomMap[pr.RoomName]; !ok {
			v.warnf(roomRef.hint("Den Raum unter Stammdaten → Räume anlegen oder der Prüfung einen anderen Raum geben."), "Der eingeplante Raum %s (Ancode %d) steht nicht in den Stammdaten der Räume.", pr.RoomName, pr.Ancode)
		} else if room.Deactivated {
			v.warnf(roomRef.hint("Den Raum wieder aktivieren oder die Räume neu generieren."), "Der eingeplante Raum %s (Ancode %d) ist in den Stammdaten deaktiviert.", pr.RoomName, pr.Ancode)
		}

		// a reserve room must not seat students.
		if pr.Reserve && len(pr.StudentsInRoom) > 0 {
			v.warnf(roomRef.hint("Die Räume neu generieren oder den Raum nicht mehr als Reserve führen."), "Im Reserveraum %s (Ancode %d) sitzen %d Studierende. Ein Reserveraum soll frei bleiben.",
				pr.RoomName, pr.Ancode, len(pr.StudentsInRoom))
		}

		// NtaMtknr must reference a known, non-deactivated NTA and be seated in the room.
		if pr.NtaMtknr != nil {
			if nta, ok := ntaMap[*pr.NtaMtknr]; !ok {
				v.warnf(ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), StudentMtknr: pr.NtaMtknr, Starttime: pr.Starttime}.hint("Den Nachteilsausgleich unter NTA-Stammdaten prüfen und danach die Räume neu generieren."),
					"Raum %s (Ancode %d) ist für einen Nachteilsausgleich mit Matrikelnummer %s eingeplant, den es in den Stammdaten nicht gibt.", pr.RoomName, pr.Ancode, *pr.NtaMtknr)
			} else if nta.Deactivated {
				v.warnf(ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), StudentMtknr: pr.NtaMtknr, Starttime: pr.Starttime}.hint("Die aufbereiteten Prüfungen und danach die Räume neu generieren."),
					"Raum %s (Ancode %d) ist für den Nachteilsausgleich mit Matrikelnummer %s eingeplant, der inzwischen deaktiviert ist.", pr.RoomName, pr.Ancode, *pr.NtaMtknr)
			}
			if !slices.Contains(pr.StudentsInRoom, *pr.NtaMtknr) {
				v.warnf(ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), StudentMtknr: pr.NtaMtknr, Starttime: pr.Starttime}.hint("Die Räume neu generieren."),
					"Raum %s (Ancode %d) ist für den Nachteilsausgleich mit Matrikelnummer %s eingeplant, die Person sitzt aber nicht in diesem Raum.", pr.RoomName, pr.Ancode, *pr.NtaMtknr)
			}
		}

		// every seated student must be registered for the exam, and seated only once.
		// Without any prepared registrations there is nothing to compare with. With
		// them, an exam that has none left is no reason to skip the check: every
		// student seated for it is then a student who is not registered.
		ancodeRegs := regs[pr.Ancode]
		seated := seatedForAncode[pr.Ancode]
		if seated == nil {
			seated = make(map[string]string)
			seatedForAncode[pr.Ancode] = seated
		}
		for _, mtknr := range pr.StudentsInRoom {
			if len(regs) > 0 && !ancodeRegs[mtknr] {
				v.warnf(ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), StudentMtknr: ptr(mtknr), Starttime: pr.Starttime}.hint("Die Räume neu generieren."),
					"Matrikelnummer %s hat einen Platz in Raum %s für die Prüfung mit Ancode %d, ist aber nicht (mehr) dazu angemeldet.", mtknr, pr.RoomName, pr.Ancode)
			}
			if otherRoom, dup := seated[mtknr]; dup {
				v.errorf(ref{Ancode: ptr(pr.Ancode), Room: ptr(pr.RoomName), StudentMtknr: ptr(mtknr), Starttime: pr.Starttime}.hint("Die Räume neu generieren."),
					"Matrikelnummer %s hat für die Prüfung mit Ancode %d zwei Plätze: in %s und in %s.", mtknr, pr.Ancode, otherRoom, pr.RoomName)
			} else {
				seated[mtknr] = pr.RoomName
			}
		}
	}

	return v.finish(), nil
}

// regsPerAncode builds ancode -> set of registered mtknrs from the planned per-student
// registrations.
func (p *Plexams) regsPerAncode(ctx context.Context) (map[int]map[string]bool, error) {
	students, err := p.dbClient.StudentRegsPerStudentPlanned(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get student regs per student")
		return nil, err
	}
	regs := make(map[int]map[string]bool)
	for _, s := range students {
		for _, ancode := range s.ZpaAncodes {
			m := regs[ancode]
			if m == nil {
				m = make(map[string]bool)
				regs[ancode] = m
			}
			m[s.Mtknr] = true
		}
	}
	return regs, nil
}

// ValidateDBNtas checks the sanity of the NTA collection: every NTA has a Matrikelnummer
// (the TODO in validate.go), a plausible duration delta, no duplicate Matrikelnummer, and
// that no NTA is silently dropped because its program disagrees with the registration.
func (p *Plexams) ValidateDBNtas(reporter Reporter) (*model.ValidationReport, error) {
	ctx := context.Background()
	v := newValidation(reporter, "db-ntas", "prüfe die Nachteilsausgleiche")

	ntas, err := p.dbClient.Ntas(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get ntas")
		return nil, err
	}

	v.step("prüfe die Nachteilsausgleiche")
	seen := make(map[string]string) // mtknr -> name
	for _, n := range ntas {
		if n.Mtknr == "" {
			v.errorf(ref{}.hint("Unter NTA-Stammdaten die Matrikelnummer eintragen."), "Der Nachteilsausgleich für %q hat keine Matrikelnummer und kann deshalb niemandem zugeordnet werden.", n.Name)
			continue
		}
		if n.DeltaDurationPercent < 0 || n.DeltaDurationPercent > 100 {
			v.warnf(ref{StudentMtknr: ptr(n.Mtknr)}.hint("Unter NTA-Stammdaten die Zeitverlängerung prüfen; üblich sind Werte zwischen 0 und 100 Prozent."),
				"Der Nachteilsausgleich %s (%s) hat eine Zeitverlängerung von %d%%. Das ist unplausibel.", n.Mtknr, n.Name, n.DeltaDurationPercent)
		}
		if firstName, dup := seen[n.Mtknr]; dup {
			v.warnf(ref{StudentMtknr: ptr(n.Mtknr)}.hint("Unter NTA-Stammdaten einen der beiden Einträge deaktivieren."),
				"Für Matrikelnummer %s gibt es zwei Nachteilsausgleiche: %q und %q.", n.Mtknr, firstName, n.Name)
		} else {
			seen[n.Mtknr] = n.Name
		}
	}

	if err := p.validateNtasApplied(ctx, v, ntas); err != nil {
		return nil, err
	}

	return v.finish(), nil
}

// validateNtasApplied reports NTAs that exist but do not reach the student.
//
// prepare.go only applies an NTA when its program equals the program of the
// student's registration; otherwise it logs a warning and drops it. A warning in
// the server log is invisible to the planner, so an NTA with a stale or mistyped
// program silently costs a student their Nachteilsausgleich -- and the planner
// only finds out if someone complains.
//
// It checks the RESULT rather than repeating the rule: the prepared student view
// carries the NTA that was actually applied, so a student whose NTA is missing is
// exactly a student who lost it. That cannot drift away from prepare.go the way a
// second copy of the comparison would.
//
// Deliberately not solved with a foreign key on nta.program: it holds the same
// values as the student's program, which legitimately includes programs of other
// faculties (a student of LR sat an FK07 exam with an NTA in 2024 SS). A foreign
// key would reject those outright, and it would still not catch this case -- the
// program can exist and still be the wrong one for this person.
func (p *Plexams) validateNtasApplied(ctx context.Context, v *validation, ntas []*model.NTA) error {
	if ok, err := p.hasStudentRegs(ctx); err != nil {
		return err
	} else if !ok {
		// No registrations yet -- nothing to compare against. The checks above still ran.
		return nil
	}

	students, err := p.dbClient.StudentRegsPerStudentPlanned(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get prepared student regs")
		return err
	}
	v.step("validating that ntas reach their student")
	for _, f := range ntasNotApplied(ntas, students) {
		program := f.Nta.Program
		if program == "" {
			program = "(leer)"
		}
		v.warnf(ref{StudentMtknr: ptr(f.Nta.Mtknr)}.hint("Unter NTA-Stammdaten den Studiengang korrigieren und danach die aufbereiteten Prüfungen neu generieren."),
			"Der Nachteilsausgleich für Matrikelnummer %s (%s) wird nicht angewandt: im Nachteilsausgleich steht Studiengang %s, "+
				"in der Anmeldung %s. Die Person bekommt dadurch weder Zeitverlängerung noch eigenen Raum.",
			f.Nta.Mtknr, f.Nta.Name, program, f.StudentProgram)
	}
	return nil
}

// ntaNotApplied is one NTA that exists but did not reach its student.
type ntaNotApplied struct {
	Nta            *model.NTA
	StudentProgram string
}

// ntasNotApplied is the decision behind validateNtasApplied, kept free of IO so it
// can be tested without a database.
func ntasNotApplied(ntas []*model.NTA, students []*model.Student) []ntaNotApplied {
	byMtknr := make(map[string]*model.Student, len(students))
	for _, s := range students {
		byMtknr[s.Mtknr] = s
	}

	out := make([]ntaNotApplied, 0)
	for _, n := range ntas {
		// A deactivated NTA is meant not to apply, so its absence is not a finding.
		if n.Deactivated || n.Mtknr == "" {
			continue
		}
		student, registered := byMtknr[n.Mtknr]
		// Not registered this semester: a stale entry, not this semester's problem.
		// Reporting those would put the old, incomplete entries in every report of
		// every semester, which is how a report stops being read.
		if !registered || student.Nta != nil {
			continue
		}
		out = append(out, ntaNotApplied{Nta: n, StudentProgram: student.Program})
	}
	return out
}

// ValidateDBReferences checks that the per-exam auxiliary collections only reference
// exams that exist: duration overrides, canShareSlot pairs and MUC.DAI links.
func (p *Plexams) ValidateDBReferences(reporter Reporter) (*model.ValidationReport, error) {
	ctx := context.Background()
	v := newValidation(reporter, "db-references", "prüfe die Verweise zwischen den Daten")

	known, err := p.knownAncodes(ctx)
	if err != nil {
		return nil, err
	}

	v.step("validating duration overrides")
	overrides, err := p.dbClient.ExamDurationOverrides(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get duration overrides")
		return nil, err
	}
	for _, o := range overrides {
		if !known[o.Ancode] {
			v.warnf(ref{Ancode: ptr(o.Ancode)}.hint("Meist harmlos: die Prüfung wurde abgewählt oder im ZPA entfernt."),
				"Eine abweichende Dauer (%d Minuten) ist für Ancode %d gespeichert, aber es gibt dazu keine Prüfung mehr.", o.Duration, o.Ancode)
		}
	}

	v.step("validating canShareSlot pairs")
	pairs, err := p.dbClient.CanShareSlotPairs(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get canShareSlot pairs")
		return nil, err
	}
	for _, pair := range pairs {
		for _, ancode := range pair {
			if !known[ancode] {
				v.warnf(ref{Ancode: ptr(ancode), RelatedAncodes: []int{pair[0], pair[1]}}.hint("Meist harmlos: die Freigabe wirkt nicht mehr."),
					"Das Paar (%d, %d) ist als „darf zeitgleich“ eingetragen, aber zu Ancode %d gibt es keine Prüfung mehr.", pair[0], pair[1], ancode)
			}
		}
	}

	v.step("validating student registrations")
	programs, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get programs")
		return nil, err
	}
	// The findings below name a Primuss exam (program, Primuss ancode); the ancode a
	// finding links to must be the internal one.
	internalAncode, err := p.knownAncodeForPrimuss(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot map primuss ancodes to exams")
		return nil, err
	}
	examRef := func(program string, primussAncode int) ref {
		if ancode, ok := internalAncode[primussKey{program, primussAncode}]; ok {
			return ref{Ancode: ptr(ancode)}
		}
		return ref{}
	}
	for _, program := range programs {
		// The database does not constrain this: the Primuss source data contains a real
		// duplicate, so a unique index would reject the import. Reporting it here is
		// what makes the missing constraint acceptable.
		duplicates, err := p.dbClient.DuplicateStudentRegs(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("cannot check for duplicate registrations")
			return nil, err
		}
		for _, d := range duplicates {
			v.warnf(examRef(d.Program, d.Ancode).hint("Im Prüfungsamt nachfragen, wenn die Teilnehmerzahl dadurch nicht stimmt; für die Planung zählt die Person einmal."),
				"Studiengang %s, Prüfung %d: Matrikelnummer %s ist %d-mal zur selben Prüfung angemeldet. So steht es in den Primuss-Daten.",
				d.Program, d.Ancode, d.Mtknr, d.Count)
		}

		mismatches, err := p.dbClient.StudentRegsCountMismatches(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("cannot compare student registration counts")
			return nil, err
		}
		for _, m := range mismatches {
			// Report text is rendered in the GUI, so it is German like the rest of the
			// planner-facing output.
			if m.Recorded == db.NoCountDocument {
				v.warnf(examRef(m.Program, m.Ancode).hint("Unter „Prüfungslisten aus Primuss“ prüfen, ob die Sammelliste vollständig importiert wurde."),
					"Studiengang %s, Prüfung %d: %d Anmeldungen sind gespeichert, aber Primuss hat für diese Prüfung keine Anmeldezahl geliefert.",
					m.Program, m.Ancode, m.Stored)
				continue
			}
			v.warnf(examRef(m.Program, m.Ancode).hint("Wenn die Abweichung so gewollt ist, nichts tun; sonst die Sammelliste neu importieren."),
				"Studiengang %s, Prüfung %d: %d Anmeldungen sind gespeichert, Primuss nennt %d. Das passiert, wenn einzelne Anmeldungen von Hand ergänzt oder entfernt wurden.",
				m.Program, m.Ancode, m.Stored, m.Recorded)
		}
	}

	v.step("validating MUC.DAI links")
	links, err := p.dbClient.JointLinks(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get muc.dai links")
		return nil, err
	}
	for _, l := range links {
		switch {
		case l.Status == "linked" && l.Ancode == nil:
			v.errorf(ref{}.hint("Unter „Prüfungen gemeinsamer Studiengänge“ die Verknüpfung entfernen und neu setzen."), "Die Verknüpfung %s/%d (gemeinsamer Studiengang) gilt als verknüpft, zeigt aber auf keine Prüfung.", l.Program, l.PrimussAncode)
		case l.Ancode != nil && !known[*l.Ancode]:
			v.warnf(ref{Ancode: l.Ancode}.hint("Unter „Prüfungen gemeinsamer Studiengänge“ neu verknüpfen."),
				"Die Verknüpfung %s/%d (gemeinsamer Studiengang) zeigt auf Ancode %d, aber diese Prüfung gibt es nicht mehr.", l.Program, l.PrimussAncode, *l.Ancode)
		case l.Status == "unresolved":
			v.infof(ref{}.hint("Unter „Prüfungen gemeinsamer Studiengänge“ verknüpfen."), "Die Prüfung %s/%d eines gemeinsamen Studiengangs ist noch mit keiner Prüfung verknüpft.", l.Program, l.PrimussAncode)
		}
	}

	return v.finish(), nil
}
