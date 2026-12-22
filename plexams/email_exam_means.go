package plexams

import (
	"context"
	"fmt"
	"strings"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
)

// examMeansInquiryMailData is the template data of the inquiry about an exam's aids.
type examMeansInquiryMailData struct {
	Teacher    *model.Teacher
	Ancode     int
	Module     string
	Means      []string
	ExtraMeans string
	Status     string
	Message    string
	PlanerName string
}

// SendExamMeansInquiryMail asks the main examer of one exam about a deviation between
// the aids entered in the ZPA and our EXaHM/SEB marking. Repeatable (no send-once gate);
// a real send is recorded so the overview shows that the examer was asked.
func (p *Plexams) SendExamMeansInquiryMail(ctx context.Context, ancode int, run bool, reporter Reporter) error {
	item, _, err := p.examMeansCheckFor(ctx, ancode)
	if err != nil {
		return err
	}
	exam := item.ZpaExam
	teacher, err := p.GetTeacher(ctx, exam.MainExamerID)
	if err != nil {
		return err
	}
	if teacher == nil || strings.TrimSpace(teacher.Email) == "" {
		return apierr.New(apierr.CodeNotFound,
			fmt.Sprintf("Für %s (Prüfer:in von %s, Ancode %d) ist keine E-Mail-Adresse bekannt.", exam.MainExamer, exam.Module, ancode))
	}

	reporter.Step(fmt.Sprintf("Nachfrage zu %s (%s, Ancode %d)", exam.Module, teacher.Fullname, ancode))

	means := make([]string, 0, len(exam.ExamMeans))
	for _, m := range exam.ExamMeans {
		means = append(means, m.Name)
	}
	data := &examMeansInquiryMailData{
		Teacher:    teacher,
		Ancode:     ancode,
		Module:     exam.Module,
		Means:      means,
		ExtraMeans: markdownToPlain(exam.ExtraExamMeans),
		Status:     string(item.Status),
		Message:    item.Message,
		PlanerName: p.planer.Name,
	}
	if len(means) == 0 && data.ExtraMeans != "" {
		// Only free text: show it as the single entry.
		data.Means, data.ExtraMeans = []string{data.ExtraMeans}, ""
	}
	text, html, err := p.mailRenderer().Render("examMeansInquiryEmail.md.tmpl", false, data)
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("[Prüfungsplanung %s] Rückfrage zu den Hilfsmitteln: %s (Ancode %d)", p.semester, exam.Module, ancode)
	if err := p.sendMail(run, []string{teacher.Email}, nil, subject, text, html, nil, false); err != nil {
		reporter.StopProgressFail(fmt.Sprintf("E-Mail an %s nicht verschickt: %v", teacher.Fullname, err))
		return err
	}
	if run {
		if err := p.dbClient.RecordExamMeansInquiry(ctx, ancode, p.actingUser(ctx)); err != nil {
			log.Error().Err(err).Int("ancode", ancode).Msg("inquiry sent but not recorded")
			reporter.Warnf("E-Mail verschickt, aber nicht vermerkt: %v", err)
		}
	}
	reporter.StopProgress(fmt.Sprintf("✓ an %s: %s", teacher.Fullname, p.recipientInfo(run, teacher.Email)))
	return nil
}
