package plexams

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
)

// isJointOrphan: a generated (external) exam without the imported Primuss mapping
// that is its key for the joint import. The stored exam is needed, not the one
// with manual mappings applied.
func isJointOrphan(stored *model.ZPAExam) bool {
	return len(stored.PrimussAncodes) == 0
}

// jointOrphanCandidates lists the non-FK07 rows of the joint import an orphan can be
// given back, rows with the orphan's module first.
func (p *Plexams) jointOrphanCandidates(ctx context.Context, orphan *model.ZPAExam) ([]*model.JointExam, error) {
	all, err := p.JointExams(ctx)
	if err != nil {
		return nil, err
	}
	module := normalizeModule(orphan.Module)
	cands := make([]*model.JointExam, 0, len(all))
	for _, e := range all {
		if !strings.EqualFold(strings.TrimSpace(e.PlannedBy), jointPlannerFK07) {
			cands = append(cands, e)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		mi, mj := normalizeModule(cands[i].Module) == module, normalizeModule(cands[j].Module) == module
		if mi != mj {
			return mi
		}
		if cands[i].Program != cands[j].Program {
			return cands[i].Program < cands[j].Program
		}
		return cands[i].PrimussAncode < cands[j].PrimussAncode
	})
	return cands, nil
}

// addJointOrphanCandidates fills JointOrphanCandidates on the orphaned external
// exams among the connected exams.
func (p *Plexams) addJointOrphanCandidates(ctx context.Context, exams []*model.ConnectedExam, orphans map[int]*model.ZPAExam) error {
	if len(orphans) == 0 {
		return nil
	}
	for _, exam := range exams {
		orphan, ok := orphans[exam.ZpaExam.AnCode]
		if !ok {
			continue
		}
		cands, err := p.jointOrphanCandidates(ctx, orphan)
		if err != nil {
			return err
		}
		exam.JointOrphanCandidates = cands
	}
	return nil
}

// AdoptJointExam gives an orphaned generated exam its row of the joint import back.
// See the GraphQL documentation of adoptJointExam. Atomic.
func (p *Plexams) AdoptJointExam(ctx context.Context, ancode int, program string, primussAncode int) (*model.ConnectedExam, error) {
	err := p.dbClient.InTransaction(ctx, func(ctx context.Context) error {
		orphan, err := p.dbClient.ExternalExam(ctx, ancode)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.Newf(apierr.CodeNotFound, "Ancode %d ist keine Prüfung eines gemeinsamen Studiengangs. Seite neu laden.", ancode)
		}
		if err != nil {
			return err
		}
		if !isJointOrphan(orphan) {
			pa := orphan.PrimussAncodes[0]
			return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d gehört bereits zur Zeile %s/%d aus dem Import. Seite neu laden.", ancode, pa.Program, pa.Ancode)
		}

		row, err := p.dbClient.JointExam(ctx, program, primussAncode)
		if err != nil {
			return apierr.Newf(apierr.CodeNotFound, "Im Import des Studiengangs %s gibt es keine Zeile mit Nr %d. Seite neu laden; fehlt sie weiter, zuerst die Datei des Studiengangs importieren.", program, primussAncode)
		}
		jointExam := p.mkJointExam(row)
		if strings.EqualFold(strings.TrimSpace(jointExam.PlannedBy), jointPlannerFK07) {
			return apierr.Newf(apierr.CodeInvalidInput, "%s/%d plant FK07 selbst; dazu gehört eine ZPA-Prüfung, keine von plexams angelegte.", program, primussAncode)
		}

		existing, _, err := p.existingExternalByPrimuss(ctx)
		if err != nil {
			return err
		}
		if dup, ok := existing[primussKey{program, primussAncode}]; ok && dup != ancode {
			if err := p.removeJointDuplicate(ctx, dup, ancode); err != nil {
				return err
			}
		}

		if err := p.dbClient.RestoreExternalPrimussAncode(ctx, ancode, program, primussAncode); err != nil {
			return err
		}
		if _, err := p.dbClient.UpdateExternalExamData(ctx, &model.ZPAExam{
			AnCode: ancode, Module: jointExam.Module, MainExamer: jointExam.MainExamer,
			ExamType: jointExam.ExamType, Duration: jointExam.Duration, IsRepeaterExam: jointExam.IsRepeaterExam,
		}); err != nil {
			return err
		}
		if err := p.backfillExternalExamFaculties(ctx); err != nil {
			return err
		}
		return p.relinkJointExams(ctx)
	})
	if err != nil {
		return nil, err
	}
	log.Info().Int("ancode", ancode).Str("program", program).Int("primussAncode", primussAncode).
		Msg("adopted orphaned joint exam")
	return p.GetConnectedExam(ctx, ancode)
}

// removeJointDuplicate deletes the exam generated for an import row while the
// planned exam of that row was orphaned, moving its manual Primuss mappings to the
// orphan (unless the orphan has one for that program already). Refused when the
// duplicate carries planning work, as that would be lost silently.
func (p *Plexams) removeJointDuplicate(ctx context.Context, dup, orphan int) error {
	entry, err := p.dbClient.PlanEntry(ctx, dup)
	if err != nil {
		return err
	}
	if entry != nil && entry.Starttime != nil {
		return apierr.Newf(apierr.CodeInvalidInput, "Die doppelte Prüfung %d hat schon einen Termin. Bitte dort den Termin entfernen (oder ihn an %d eintragen) und es dann erneut versuchen.", dup, orphan)
	}
	constraints, err := p.dbClient.GetConstraintsForAncode(ctx, dup)
	if err != nil {
		return err
	}
	if constraints != nil {
		return apierr.Newf(apierr.CodeInvalidInput, "Die doppelte Prüfung %d hat Vorgaben. Bitte die Vorgaben dort entfernen (und bei Bedarf an %d eintragen) und es dann erneut versuchen.", dup, orphan)
	}

	dupAdded, err := p.dbClient.GetAddedAncodesForAncode(ctx, dup)
	if err != nil {
		return err
	}
	orphanAdded, err := p.dbClient.GetAddedAncodesForAncode(ctx, orphan)
	if err != nil {
		return err
	}
	has := make(map[string]bool, len(orphanAdded))
	for _, a := range orphanAdded {
		has[a.Program] = true
	}

	if err := p.dbClient.DeleteExternalExam(ctx, dup); err != nil {
		return err
	}
	if err := p.dbClient.RemovePlanEntry(ctx, dup); err != nil {
		return err
	}
	for _, a := range dupAdded {
		if has[a.Program] {
			continue
		}
		if err := p.dbClient.AddAncode(ctx, orphan, a.Program, a.Ancode); err != nil {
			return err
		}
	}
	log.Info().Int("duplicate", dup).Int("orphan", orphan).Msg("removed duplicate joint exam")
	return nil
}
