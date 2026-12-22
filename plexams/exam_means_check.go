package plexams

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/meanscheck"
	"github.com/rs/zerolog/log"
)

// The aids (Hilfsmittel) the examers enter in the ZPA in the first weeks of the semester
// are compared with our EXaHM/SEB marking; the rules live in plexams/meanscheck. A
// deviation is "open" until the marking is changed, the aids change, or a planner
// accepts it. Asking the examer by mail is recorded but does not close it -- the answer
// does, through one of the three.

// examMeansCheckInput is everything the comparison reads, loaded once.
type examMeansCheckInput struct {
	exams       []*model.ZPAExam
	planned     map[int]bool
	constraints map[int]*model.Constraints
	preplanKind map[int]string
	decisions   map[int]*db.ExamMeansDecision
}

func (p *Plexams) loadExamMeansCheckInput(ctx context.Context) (*examMeansCheckInput, error) {
	exams, err := p.dbClient.GetZPAExams(ctx)
	if err != nil {
		return nil, err
	}
	toPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
	if err != nil {
		return nil, err
	}
	constraints, err := p.dbClient.GetConstraints(ctx)
	if err != nil {
		return nil, err
	}
	preplan, err := p.dbClient.PreplanExams(ctx)
	if err != nil {
		return nil, err
	}
	decisions, err := p.dbClient.ExamMeansDecisions(ctx)
	if err != nil {
		return nil, err
	}

	in := &examMeansCheckInput{
		exams:       exams,
		planned:     make(map[int]bool, len(toPlan)),
		constraints: make(map[int]*model.Constraints, len(constraints)),
		preplanKind: make(map[int]string),
		decisions:   decisions,
	}
	for _, c := range constraints {
		in.constraints[c.Ancode] = c
	}
	for _, e := range toPlan {
		if c := in.constraints[e.AnCode]; c != nil && c.NotPlannedByMe {
			continue
		}
		in.planned[e.AnCode] = true
	}
	for _, pe := range preplan {
		if pe.Ancode != nil {
			in.preplanKind[*pe.Ancode] = pe.ExamKind
		}
	}
	return in, nil
}

// examMeansMarking is our marking of an exam.
func (in *examMeansCheckInput) marking(ancode int) meanscheck.Marking {
	m := meanscheck.Marking{}
	if c := in.constraints[ancode]; c != nil && c.RoomConstraints != nil {
		m.Exahm = c.RoomConstraints.Exahm
		m.Seb = c.RoomConstraints.Seb
	}
	return m
}

func examMeans(exam *model.ZPAExam) []meanscheck.Mean {
	means := make([]meanscheck.Mean, 0, len(exam.ExamMeans))
	for _, m := range exam.ExamMeans {
		means = append(means, meanscheck.Mean{ShortName: m.ShortName, Name: m.Name})
	}
	return means
}

// check compares one exam.
func (in *examMeansCheckInput) check(exam *model.ZPAExam) *model.ExamMeansCheck {
	means := examMeans(exam)
	detection := meanscheck.Detect(means, exam.ExtraExamMeans)
	marking := in.marking(exam.AnCode)
	status := meanscheck.Compare(detection, marking)

	item := &model.ExamMeansCheck{
		Ancode:    exam.AnCode,
		ZpaExam:   exam,
		Planned:   in.planned[exam.AnCode],
		Detected:  model.ExamMeansKind(detection.Kind.String()),
		Hits:      detection.Hits,
		Exahm:     marking.Exahm,
		Seb:       marking.Seb,
		Marked:    model.ExamMeansKind(marking.Kind().String()),
		Status:    model.ExamMeansStatus(status),
		Message:   meanscheck.Message(status, detection, marking),
		Deviation: status.Deviation(),
	}
	if item.Hits == nil {
		item.Hits = []string{}
	}
	if kind, ok := in.preplanKind[exam.AnCode]; ok {
		item.PreplanKind = &kind
		item.PreplanDiffers = meanscheck.PreplanKind(kind) != marking.Kind()
	}
	accepted := false
	if d := in.decisions[exam.AnCode]; d != nil {
		if d.AcceptedAt != nil {
			stale := d.AcceptedFingerprint == nil ||
				*d.AcceptedFingerprint != meanscheck.Fingerprint(means, exam.ExtraExamMeans, marking)
			note := ""
			if d.AcceptedNote != nil {
				note = *d.AcceptedNote
			}
			item.Acceptance = &model.ExamMeansAcceptance{Note: note, By: d.AcceptedBy, At: *d.AcceptedAt, Stale: stale}
			accepted = !stale
		}
		item.InquirySentAt = d.InquirySentAt
		item.InquirySentBy = d.InquirySentBy
	}
	item.Open = item.Planned && item.Deviation && !accepted
	return item
}

// overview compares all exams; items holds every exam that is digital by its aids or
// by our marking, open ones first.
func (in *examMeansCheckInput) overview() *model.ExamMeansCheckOverview {
	out := &model.ExamMeansCheckOverview{ExamsTotal: len(in.exams), Items: []*model.ExamMeansCheck{}}
	for _, exam := range in.exams {
		if len(exam.ExamMeans) > 0 || strings.TrimSpace(exam.ExtraExamMeans) != "" {
			out.ExamsWithMeans++
		}
		item := in.check(exam)
		if item.Detected == model.ExamMeansKindNone && item.Marked == model.ExamMeansKindNone {
			continue
		}
		if item.Open {
			out.Open++
		}
		out.Items = append(out.Items, item)
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.Open != b.Open {
			return a.Open
		}
		if a.Deviation != b.Deviation {
			return a.Deviation
		}
		return a.Ancode < b.Ancode
	})
	return out
}

// ExamMeansCheck compares the aids of all ZPA exams with our EXaHM/SEB marking.
func (p *Plexams) ExamMeansCheck(ctx context.Context) (*model.ExamMeansCheckOverview, error) {
	in, err := p.loadExamMeansCheckInput(ctx)
	if err != nil {
		return nil, err
	}
	return in.overview(), nil
}

// examMeansCheckFor compares one exam; NOT_FOUND when the ancode is no ZPA exam.
func (p *Plexams) examMeansCheckFor(ctx context.Context, ancode int) (*model.ExamMeansCheck, *examMeansCheckInput, error) {
	in, err := p.loadExamMeansCheckInput(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, exam := range in.exams {
		if exam.AnCode == ancode {
			return in.check(exam), in, nil
		}
	}
	return nil, nil, apierr.New(apierr.CodeNotFound, fmt.Sprintf("Es gibt keine ZPA-Prüfung mit Ancode %d.", ancode))
}

// AcceptExamMeansCheck accepts the deviation of an exam as fitting. The acceptance holds
// as long as the aids and our marking stay as they are now.
func (p *Plexams) AcceptExamMeansCheck(ctx context.Context, ancode int, note string) (*model.ExamMeansCheck, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return nil, apierr.New(apierr.CodeInvalidInput, "Bitte kurz begründen, warum es so passt.")
	}
	item, in, err := p.examMeansCheckFor(ctx, ancode)
	if err != nil {
		return nil, err
	}
	fingerprint := meanscheck.Fingerprint(examMeans(item.ZpaExam), item.ZpaExam.ExtraExamMeans, in.marking(ancode))
	if err := p.dbClient.AcceptExamMeansCheck(ctx, ancode, note, p.actingUser(ctx), fingerprint); err != nil {
		return nil, err
	}
	item, _, err = p.examMeansCheckFor(ctx, ancode)
	return item, err
}

// SetExamMeansMarking sets the EXaHM/SEB flags of an exam's constraints from the
// overview: EXAHM, SEB or NONE; the other flag is cleared.
func (p *Plexams) SetExamMeansMarking(ctx context.Context, ancode int, kind model.ExamMeansKind) (*model.ExamMeansCheck, error) {
	var exahm, seb bool
	switch kind {
	case model.ExamMeansKindExahm:
		exahm = true
	case model.ExamMeansKindSeb:
		seb = true
	case model.ExamMeansKindNone:
	default:
		return nil, apierr.New(apierr.CodeInvalidInput, "Als Kennzeichnung gehen nur EXaHM, SEB oder keine.")
	}
	if _, _, err := p.examMeansCheckFor(ctx, ancode); err != nil {
		return nil, err
	}
	if _, err := p.dbClient.SetExahmSeb(ctx, ancode, exahm, seb); err != nil {
		return nil, err
	}
	item, _, err := p.examMeansCheckFor(ctx, ancode)
	return item, err
}

// RemoveExamMeansCheckAcceptance withdraws an acceptance.
func (p *Plexams) RemoveExamMeansCheckAcceptance(ctx context.Context, ancode int) (*model.ExamMeansCheck, error) {
	if _, err := p.dbClient.ClearExamMeansCheckAcceptance(ctx, ancode); err != nil {
		return nil, err
	}
	item, _, err := p.examMeansCheckFor(ctx, ancode)
	return item, err
}

// openExamMeansHints returns, per ancode, the message of every open deviation. Used by
// the exam-planning info mail; a failure only loses the hints.
func (p *Plexams) openExamMeansHints(ctx context.Context) map[int]string {
	in, err := p.loadExamMeansCheckInput(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot compare exam means for the planning info mail")
		return nil
	}
	hints := make(map[int]string)
	for _, exam := range in.exams {
		if item := in.check(exam); item.Open {
			hints[exam.AnCode] = item.Message
		}
	}
	return hints
}

// examMeansChecked backs the auto-computed planning condition condExamMeansChecked: the
// examers have entered aids (at least one exam has some) and no deviation is open.
func (p *Plexams) examMeansChecked(ctx context.Context) (bool, error) {
	overview, err := p.ExamMeansCheck(ctx)
	if err != nil {
		return false, err
	}
	return overview.ExamsWithMeans > 0 && overview.Open == 0, nil
}
