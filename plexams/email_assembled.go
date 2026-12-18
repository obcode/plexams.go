package plexams

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/logrusorgru/aurora"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/email"
	"github.com/rs/zerolog/log"
)

func (p *Plexams) SendAssembledExamMail(ctx context.Context, ancode int, updated, run bool, reporter Reporter) error {
	if err := p.requireFreshAssembledExams(ctx); err != nil {
		return err
	}

	assembledExam, err := p.AssembledExam(ctx, ancode)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierr.Newf(apierr.CodeNotFound, "Ancode %d ist keine aufbereitete Prüfung, dazu gibt es keine Anmeldedaten zu verschicken. Unter „Prüfungen auswählen & Vorgaben“ prüfen, ob sie geplant werden soll; wenn ja, unter „Aufbereitete Prüfungen“ neu generieren.", ancode)
	}
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot get assembled exam")
		return err
	}

	if assembledExam.Constraints != nil && assembledExam.Constraints.NotPlannedByMe {
		return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d plant eine andere Fakultät; dazu verschickt Plexams keine Anmeldedaten.", ancode)
	}

	teacher, err := p.GetTeacher(ctx, assembledExam.ZpaExam.MainExamerID)
	if err != nil {
		log.Error().Err(err).Int("ancode", assembledExam.Ancode).Msg("cannot get teacher")
		return err
	}

	teachersMap := make(map[int]*model.Teacher)
	teachersMap[teacher.ID] = teacher

	err = p.sendAssembledExamMail(assembledExam, teachersMap, updated, run, reporter)
	if err != nil {
		log.Error().Err(err).Int("ancode", assembledExam.Ancode).Msg("cannot send email")
	}
	return err
}

// requireFreshAssembledExams refuses while the cached assembled exams are stale: the
// Primuss-data mails carry their registrations, and right after a Primuss import the
// cache would still hold the old ones.
func (p *Plexams) requireFreshAssembledExams(ctx context.Context) error {
	state, err := p.AssembledExamsState(ctx)
	if err != nil {
		return err
	}
	if state != nil && state.Dirty {
		return apierr.New(apierr.CodeInvalidInput, "Die aufbereiteten Prüfungen sind nicht mehr aktuell (z. B. nach einem Primuss-Import); die E-Mail würde die alten Anmeldedaten enthalten. Erst unter „Aufbereitete Prüfungen“ neu generieren, dann senden.")
	}
	return nil
}

func (p *Plexams) SendAssembledExamMails(ctx context.Context, emailAddresses, run bool, reporter Reporter) error {
	if err := p.emailSendAllowed(ctx, condPrimussDataAllSent, run); err != nil {
		return err
	}
	if err := p.requireFreshAssembledExams(ctx); err != nil {
		return err
	}
	assembledExams, err := p.AssembledExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get assembled exams")
		return err
	}

	notFromZPA := false
	teachers, err := p.GetTeachers(ctx, &notFromZPA)
	if err != nil {
		log.Error().Err(err).Msg("cannot get assembled exams")
		return err
	}

	teachersMap := make(map[int]*model.Teacher)
	for _, teacher := range teachers {
		teachersMap[teacher.ID] = teacher
	}

	sent, skipped, failed := 0, 0, 0
	for _, exam := range assembledExams {
		if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
			skipped++
		}
		err = p.sendAssembledExamMail(exam, teachersMap, false, run, reporter)
		switch {
		case err != nil:
			failed++
			log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot send email")
		case exam.Constraints == nil || !exam.Constraints.NotPlannedByMe:
			sent++
		}
	}
	if run {
		p.markCondition(ctx, condPrimussDataAllSent)
	}
	summary := fmt.Sprintf("%s mit Anmeldedaten verschickt", pluralN(sent, "E-Mail", "E-Mails"))
	if !run {
		summary = fmt.Sprintf("%s mit Anmeldedaten für den Probeversand erzeugt", pluralN(sent, "E-Mail", "E-Mails"))
	}
	if skipped > 0 {
		summary += fmt.Sprintf(", %d übersprungen (andere Fakultät)", skipped)
	}
	if failed > 0 {
		summary += fmt.Sprintf(", %d fehlgeschlagen", failed)
	}
	reporter.StopProgress(summary)
	return nil
}

func (p *Plexams) sendAssembledExamMail(exam *model.AssembledExam, teachersMap map[int]*model.Teacher, updated, run bool, reporter Reporter) error {
	reporter.Step(aurora.Sprintf(aurora.Cyan("verschicke E-Mail zu %d. %s (%s)"),
		aurora.Yellow(exam.ZpaExam.AnCode),
		aurora.Magenta(exam.ZpaExam.Module),
		aurora.Magenta(exam.ZpaExam.MainExamer),
	))

	if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
		reporter.Warnf("Ancode %d plant eine andere Fakultät, übersprungen", exam.ZpaExam.AnCode)
		return nil
	}
	teacher, ok := teachersMap[exam.ZpaExam.MainExamerID]
	if !ok {
		log.Debug().Int("ancode", exam.Ancode).Str("module", exam.ZpaExam.Module).Str("teacher", exam.ZpaExam.MainExamer).
			Msg("no info about teacher in zpa")
		return apierr.Newf(apierr.CodeNotFound, "Die Prüferin bzw. der Prüfer von %s (Ancode %d) fehlt in der Liste der Lehrenden aus dem ZPA. Unter „ZPA-Import & Veröffentlichung“ die Lehrenden neu laden.", exam.ZpaExam.Module, exam.Ancode)
	}

	to := teacher.Email

	hasStudentRegs := false

	for _, primussExam := range exam.PrimussExams {
		hasStudentRegs = hasStudentRegs || len(primussExam.StudentRegs) > 0
	}

	log.Debug().Int("ancode", exam.Ancode).Bool("hasStudentRegs", hasStudentRegs).Msg("found student regs for exam")

	if err := p.sendAssembledExamMailToTeacher(run, to, &AssembledExamMailData{
		FromDate:       p.semesterConfig.From.Format("02.01.2006"),
		ToDate:         p.semesterConfig.Days[len(p.semesterConfig.Days)-1].Date.Format("02.01.2006"),
		Exam:           examForMail(exam),
		Teacher:        teacher,
		PlanerName:     p.planer.Name,
		HasStudentRegs: hasStudentRegs,
	}, updated); err != nil {
		log.Error().Err(err).Msg("cannot send email")
		return err
	}
	reporter.Printf("  ✓ %d. %s -> %s", exam.ZpaExam.AnCode, exam.ZpaExam.Module, p.recipientInfo(run, to))
	return nil
}

type AssembledExamMailData struct {
	FromDate       string
	ToDate         string
	Exam           *model.AssembledExam
	Teacher        *model.Teacher
	PlanerName     string
	HasStudentRegs bool
}

func (p *Plexams) sendAssembledExamMailToTeacher(run bool, to string, assembledExamMailData *AssembledExamMailData, updated bool) error {
	log.Debug().Interface("to", to).Msg("sending email")

	text, html, err := p.mailRenderer().Render("assembledExamEmail.md.tmpl", true, assembledExamMailData)
	if err != nil {
		return err
	}

	attribute := "Vorliegende"
	if updated {
		attribute = "Aktualisierte"
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] %s Anmeldedaten für Ihre Prüfung %s",
		p.semester, attribute, assembledExamMailData.Exam.ZpaExam.Module)
	if !assembledExamMailData.HasStudentRegs {
		subject = fmt.Sprintf("[Prüfungsplanung %s] Keine Anmeldungen für Ihre Prüfung %s",
			p.semester, assembledExamMailData.Exam.ZpaExam.Module)
	}

	var attachments []*mailAttachment

	if assembledExamMailData.HasStudentRegs {
		csv := email.StudentRegsCSV(email.StudentRegsOfPrimussExams(assembledExamMailData.Exam.PrimussExams))

		md, err := email.RenderAssembledMarkdown(assembledExamMailData)
		if err != nil {
			return err
		}

		attachments = []*mailAttachment{
			{
				Filename:    fmt.Sprintf("Anmeldungen-%d.csv", assembledExamMailData.Exam.Ancode),
				ContentType: "text/csv; charset=\"utf-8\"",
				Content:     csv,
			},
			{
				Filename:    fmt.Sprintf("Anmeldungen-%d.md", assembledExamMailData.Exam.Ancode),
				ContentType: "text/plain; charset=\"utf-8\"",
				Content:     md,
			},
		}
	}

	return p.sendMail(run,
		[]string{to},
		nil,
		subject,
		text,
		html,
		attachments,
		true,
	)
}

type UnpplannedExamMailData struct {
	Exam       *model.PrimussExam
	PlanerName string
}

func (p *Plexams) SendUnplannedExamMail(ctx context.Context, program string, ancode int, emailAddress string, run bool, reporter Reporter) error {
	reporter.Step(fmt.Sprintf("verschicke die Anmeldedaten der nicht von uns geplanten Prüfung %s/%d", program, ancode))
	exam, err := p.dbClient.GetPrimussExam(ctx, program, ancode)
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Str("program", program).Msg("cannot get primuss exam")
		return err
	}
	studentRegs, err := p.GetEnhancedStudentRegs(ctx, program, ancode)
	if err != nil {
		log.Debug().Err(err).Int("ancode", ancode).Str("program", program).Msg("cannot get primuss student registrations")
	}
	subject := fmt.Sprintf("[Prüfungsplanung %s] Anmeldedaten für Ihre Prüfung %s im Studiengang %s",
		p.semester, exam.Module, program)

	if len(studentRegs) > 0 {
		attachments := []*mailAttachment{{
			Filename:    fmt.Sprintf("Anmeldungen-%s-%d.csv", program, ancode),
			ContentType: "text/csv; charset=\"utf-8\"",
			Content:     email.StudentRegsCSV(studentRegs),
		}}

		unplannedExamData := &UnpplannedExamMailData{
			Exam:       exam,
			PlanerName: p.planer.Name,
		}

		text, html, err := p.mailRenderer().Render("unplannedExamEmail.md.tmpl", false, unplannedExamData)
		if err != nil {
			return err
		}

		if err := p.sendMail(run,
			[]string{emailAddress},
			nil,
			subject,
			text,
			html,
			attachments,
			false,
		); err != nil {
			return err
		}
		reporter.StopProgress(fmt.Sprintf("E-Mail verschickt an %s", p.recipientInfo(run, emailAddress)))
		return nil
	}
	reporter.StopProgressFail(fmt.Sprintf("Für %s/%d gibt es keine Anmeldungen, nichts verschickt", program, ancode))
	return nil
}
