package plexams

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/joint"
	"github.com/rs/zerolog/log"
)

// externalAncodeBase is the lower bound for auto-assigned ancodes of external
// (e.g. MUC.DAI) exams. Assigned ancodes are >= this and above any existing one, so
// they never collide and stay >= 1000 (the non-ZPA marker).
const externalAncodeBase = 90000

// jointPlannerFK07 marks exams planned by FK07 themselves: those already exist as
// ZPA exams and are only linked, not generated.
const jointPlannerFK07 = "FK07"

// ImportJointExams parses a MUC.DAI CSV, replaces the joint_<program> collections
// and generates the non-ZPA exams for all exams not planned by FK07 (assigning a
// stable ancode to new ones). FK07 exams are left to the normal ZPA flow.
func (p *Plexams) ImportJointExams(ctx context.Context, csvText string) (*model.ImportJointResult, error) {
	byProgram, err := joint.ParseCSV(csvText)
	if err != nil {
		return nil, err
	}
	if len(byProgram) == 0 {
		return nil, apierr.New(apierr.CodeInvalidInput, "In der Datei steht keine Prüfung eines gemeinsamen Studiengangs. Stimmen die Spaltenüberschriften (u. a. „Nr“ und „Studiengruppe“)?")
	}

	result := &model.ImportJointResult{Programs: []string{}}

	programs := make([]string, 0, len(byProgram))
	for program := range byProgram {
		programs = append(programs, program)
	}
	sort.Strings(programs)

	// Every program must exist before anything is replaced: joint_exam.program
	// references study_program, and an unknown one used to surface as a raw
	// foreign-key violation after the programs before it had already been replaced.
	if err := p.checkJointImportPrograms(ctx, programs); err != nil {
		return nil, err
	}

	// One transaction for the whole import: a failure halfway through must not
	// leave some programs replaced and their external exams and links stale.
	err = p.dbClient.InTransaction(ctx, func(ctx context.Context) error {
		for _, program := range programs {
			exams := byProgram[program]
			if err := p.dbClient.ReplaceJointExamsForProgram(ctx, program, exams); err != nil {
				return err
			}
			result.Programs = append(result.Programs, program)
			result.ExamsImported += len(exams)
		}

		// generate the non-ZPA exams for non-FK07 exams
		existing, maxAncode, err := p.existingExternalByPrimuss(ctx)
		if err != nil {
			return err
		}
		nextAncode := externalAncodeBase
		if maxAncode >= nextAncode {
			nextAncode = maxAncode + 1
		}
		// exams that lost their imported key can be recognised by the stored link
		if err := p.restoreOrphanedJointKeys(ctx, existing); err != nil {
			return err
		}

		importedPrograms := make(map[string]bool, len(programs))
		for _, program := range programs {
			importedPrograms[program] = true
		}
		// real MUC.DAI study programs (e.g. DE/GS/ID); an external exam whose program is not
		// one of these is bogus (e.g. a faculty code that ended up in the program column) and
		// is always removed.
		jointPrograms := make(map[string]bool)
		for _, prog := range p.jointProgramNames(ctx) {
			jointPrograms[prog] = true
		}
		// keys that should have a assembled exam after this import (non-FK07)
		validKeys := make(map[primussKey]bool)

		for _, program := range programs {
			modelExams, err := p.JointExamsForProgram(ctx, program)
			if err != nil {
				return err
			}
			for _, exam := range modelExams {
				if strings.EqualFold(strings.TrimSpace(exam.PlannedBy), jointPlannerFK07) {
					result.ExamsSkippedFk07++
					continue
				}
				key := primussKey{exam.Program, exam.PrimussAncode}
				validKeys[key] = true
				if ancode, ok := existing[key]; ok {
					// keep ancode and plan entry, but take over corrections from the
					// CSV (e.g. a fixed examiner) -- before, a re-import left the
					// generated exam with the data of its first import
					changed, err := p.dbClient.UpdateExternalExamData(ctx, &model.ZPAExam{
						AnCode: ancode, Module: exam.Module, MainExamer: exam.MainExamer,
						ExamType: exam.ExamType, Duration: exam.Duration, IsRepeaterExam: exam.IsRepeaterExam,
					})
					if err != nil {
						return err
					}
					if changed {
						log.Info().Int("ancode", ancode).Str("program", exam.Program).
							Int("primussAncode", exam.PrimussAncode).Msg("updated joint exam from re-import")
					}
					result.ExamsExisting++
					continue
				}
				if _, err := p.AddJointExam(ctx, nextAncode, exam); err != nil {
					log.Error().Err(err).Str("program", exam.Program).Int("primussAncode", exam.PrimussAncode).
						Msg("cannot create joint exam")
					return err
				}
				existing[key] = nextAncode
				result.ExamsCreated++
				nextAncode++
			}
		}

		// remove stale external exams: those of an imported program no longer in the CSV
		// (or flipped to FK07), and any with a bogus program that is not a real MUC.DAI
		// study program (e.g. leftovers from a faulty earlier import). Other MUC.DAI
		// programs not part of this (incremental) import are kept.
		for key, ancode := range existing {
			bogusProgram := !jointPrograms[key.program]
			staleInImported := importedPrograms[key.program] && !validKeys[key]
			if !bogusProgram && !staleInImported {
				continue
			}
			if err := p.dbClient.DeleteExternalExam(ctx, ancode); err != nil {
				return err
			}
			if err := p.dbClient.RemovePlanEntry(ctx, ancode); err != nil {
				return err
			}
			result.ExamsRemoved++
		}

		// stamp the origin faculty (FK03/FK08/FK12 …) onto every external exam from the
		// StudyProgram master data, so existing exams are backfilled on a re-import too.
		// This never touches the ancode or the plan entry (the set time stays).
		if err := p.backfillExternalExamFaculties(ctx); err != nil {
			return err
		}

		// (re)build the explicit MUC.DAI ↔ external/ZPA links
		if err := p.relinkJointExams(ctx); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	p.markCondition(ctx, condJointImported)
	return result, nil
}

// checkJointImportPrograms returns an error naming every program of a joint import
// that is not in the study program master data.
func (p *Plexams) checkJointImportPrograms(ctx context.Context, programs []string) error {
	known, err := p.dbClient.StudyPrograms(ctx)
	if err != nil {
		return err
	}
	knownSet := make(map[string]bool, len(known))
	for _, prog := range known {
		knownSet[prog.Shortname] = true
	}
	unknown := make([]string, 0)
	for _, program := range programs {
		if !knownSet[program] {
			unknown = append(unknown, program)
		}
	}
	switch len(unknown) {
	case 0:
		return nil
	case 1:
		return apierr.Newf(apierr.CodeInvalidInput, "Unbekannter Studiengang in der Datei: %s. Bitte zuerst unter „Studiengänge“ anlegen; es wurde nichts importiert.",
			unknown[0])
	default:
		return apierr.Newf(apierr.CodeInvalidInput, "Unbekannte Studiengänge in der Datei: %s. Bitte zuerst unter „Studiengänge“ anlegen; es wurde nichts importiert.",
			strings.Join(unknown, ", "))
	}
}

// backfillExternalExamFaculties sets the per-exam faculty (Prüfungsplanung) on all
// external exams from the stored MUC.DAI exams (keyed by program + primussAncode).
// The faculty is a property of the individual exam, not of the program: within one
// program the exams split across faculties. Idempotent; only writes on a change.
func (p *Plexams) backfillExternalExamFaculties(ctx context.Context) error {
	// (program, primussAncode) -> faculty, from all stored MUC.DAI programs
	facultyByKey := make(map[primussKey]string)
	for _, program := range p.jointProgramNames(ctx) {
		exams, err := p.JointExamsForProgram(ctx, program)
		if err != nil {
			return err
		}
		for _, e := range exams {
			facultyByKey[primussKey{program, e.PrimussAncode}] = strings.TrimSpace(e.PlannedBy)
		}
	}

	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		return err
	}
	for _, exam := range external {
		if len(exam.PrimussAncodes) == 0 {
			continue
		}
		pa := exam.PrimussAncodes[0]
		fk, ok := facultyByKey[primussKey{pa.Program, pa.Ancode}]
		if !ok || fk == "" || fk == exam.Faculty {
			continue
		}
		if err := p.dbClient.SetExternalExamFaculty(ctx, exam.AnCode, fk); err != nil {
			return err
		}
	}
	return nil
}

// restoreOrphanedJointKeys gives an external exam its imported Primuss mapping
// back when it lost it, and adds it to existing. Before 2026-12-01, a manual
// mapping onto the exam's own number turned the imported row into a manual one,
// and the next manual mapping deleted it. The re-import then no longer found the
// exam, generated a second one (new ancode, no plan entry) and kept the old one
// as an orphan. The stored joint link still knows which ancode belonged to the key.
func (p *Plexams) restoreOrphanedJointKeys(ctx context.Context, existing map[primussKey]int) error {
	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		return err
	}
	orphans := make(map[int]bool)
	for _, exam := range external {
		if len(exam.PrimussAncodes) == 0 {
			orphans[exam.AnCode] = true
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	links, err := p.dbClient.JointLinks(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		key := primussKey{l.Program, l.PrimussAncode}
		if l.Kind != jointLinkExternal || l.Ancode == nil || !orphans[*l.Ancode] {
			continue
		}
		if _, taken := existing[key]; taken {
			continue // another exam carries the key by now; that needs a human
		}
		if err := p.dbClient.RestoreExternalPrimussAncode(ctx, *l.Ancode, l.Program, l.PrimussAncode); err != nil {
			return err
		}
		existing[key] = *l.Ancode
		delete(orphans, *l.Ancode)
		log.Warn().Int("ancode", *l.Ancode).Str("program", l.Program).Int("primussAncode", l.PrimussAncode).
			Msg("restored the lost imported primuss mapping of a joint exam")
	}
	return nil
}

type primussKey struct {
	program string
	ancode  int
}

// existingExternalByPrimuss maps (program, primussAncode) of all non-ZPA exams to their
// assigned ancode and returns the highest assigned ancode.
func (p *Plexams) existingExternalByPrimuss(ctx context.Context) (map[primussKey]int, int, error) {
	external, err := p.dbClient.ExternalExams(ctx)
	if err != nil {
		return nil, 0, err
	}
	m := make(map[primussKey]int, len(external))
	maxAncode := 0
	for _, exam := range external {
		if exam.AnCode > maxAncode {
			maxAncode = exam.AnCode
		}
		for _, pa := range exam.PrimussAncodes {
			m[primussKey{pa.Program, pa.Ancode}] = exam.AnCode
		}
	}
	return m, maxAncode, nil
}

// DeleteJointExams undoes a joint CSV import: for one program (or all joint
// programs when program is nil) it deletes the imported exams, their links (manual
// ones too) and the external exams generated from them together with their plan
// entries. FK07 exams are ZPA exams and stay; only their link goes. Atomic.
func (p *Plexams) DeleteJointExams(ctx context.Context, program *string) (*model.DeleteJointResult, error) {
	all := p.jointProgramNames(ctx)
	programs := all
	if program != nil {
		prog := strings.TrimSpace(*program)
		if !slices.Contains(all, prog) {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "„%s“ ist kein gemeinsamer Studiengang.", prog)
		}
		programs = []string{prog}
	}
	sort.Strings(programs)
	toDelete := make(map[string]bool, len(programs))
	for _, prog := range programs {
		toDelete[prog] = true
	}

	result := &model.DeleteJointResult{Programs: []string{}}
	err := p.dbClient.InTransaction(ctx, func(ctx context.Context) error {
		// an external exam may carry several programs: delete each ancode once
		existing, _, err := p.existingExternalByPrimuss(ctx)
		if err != nil {
			return err
		}
		ancodes := make(map[int]bool)
		for key, ancode := range existing {
			if toDelete[key.program] {
				ancodes[ancode] = true
			}
		}
		for ancode := range ancodes {
			if err := p.dbClient.DeleteExternalExam(ctx, ancode); err != nil {
				return err
			}
			if err := p.dbClient.RemovePlanEntry(ctx, ancode); err != nil {
				return err
			}
		}
		result.ExternalExamsDeleted = len(ancodes)

		for _, prog := range programs {
			exams, err := p.dbClient.JointExamsForProgram(ctx, prog)
			if err != nil {
				return err
			}
			if len(exams) > 0 {
				result.Programs = append(result.Programs, prog)
				result.ExamsDeleted += len(exams)
			}
			if err := p.dbClient.DeleteJointProgram(ctx, prog); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	remaining, err := p.JointExams(ctx)
	if err == nil && len(remaining) == 0 {
		p.unmarkCondition(ctx, condJointImported)
	}
	log.Info().Strs("programs", result.Programs).Int("exams", result.ExamsDeleted).
		Int("external", result.ExternalExamsDeleted).Msg("deleted joint exams")
	return result, nil
}
