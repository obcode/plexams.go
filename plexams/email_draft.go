package plexams

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

// SendEmailDraft announces the draft plan to the examers (ZPA) and sends it to the
// Fachschaft. deadline is the feedback deadline both mails name; nil means the default.
func (p *Plexams) SendEmailDraft(deadline *time.Time, run bool, reporter Reporter) error {
	ctx := context.Background()
	feedback, err := feedbackDate(deadline, time.Now())
	if err != nil {
		return err
	}
	if err := p.emailSendAllowed(ctx, condDraftSent, run); err != nil {
		return err
	}
	err = p.sendEmailDraftZPA(feedback, run, reporter)
	if err != nil {
		log.Error().Err(err).Msg("cannot send email draft for ZPA")
		return err
	}
	err = p.sendEmailDraftFS(feedback, run, reporter)
	if err != nil {
		log.Error().Err(err).Msg("cannot send email draft for FS")
		return err
	}
	if run {
		p.markCondition(ctx, condDraftSent)
	}
	return nil
}

func (p *Plexams) sendEmailDraftZPA(feedbackDate string, run bool, reporter Reporter) error {
	reporter.Step("verschicke die Ankündigung des Entwurfs im ZPA")

	contraintsEmailData := &ConstraintsEmail{
		FromDate:     p.semesterConfig.From.Format("02.01.06"),
		UntilDate:    p.semesterConfig.Until.Format("02.01.06"),
		PlanerName:   p.planer.Name,
		FeedbackDate: feedbackDate,
	}

	text, html, err := p.mailRenderer().Render("draftEmailZPA.md.tmpl", true, contraintsEmailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Vorläufiger Prüfungsplan  - Rückmeldung bis spätestens %s",
		p.semester, feedbackDate)

	realTo := []string{p.semesterConfig.Emails.Profs, p.semesterConfig.Emails.Lbas, p.semesterConfig.Emails.LbasLastSemester}
	realTo = append(realTo, p.semesterConfig.Emails.AdditionalExamer...)

	if err := p.sendMail(run, realTo, nil, subject, text, html, nil, true); err != nil {
		return err
	}
	reporter.StopProgress(fmt.Sprintf("Entwurf (ZPA) verschickt an %s", p.recipientInfo(run, realTo...)))
	return nil
}

func (p *Plexams) sendEmailDraftFS(feedbackDate string, run bool, reporter Reporter) error {
	reporter.Step("verschicke den Entwurf an die Fachschaft")

	contraintsEmailData := &ConstraintsEmail{
		FromDate:     p.semesterConfig.From.Format("02.01.06"),
		UntilDate:    p.semesterConfig.Until.Format("02.01.06"),
		PlanerName:   p.planer.Name,
		FeedbackDate: feedbackDate,
	}

	text, html, err := p.mailRenderer().Render("draftEmailFS.md.tmpl", false, contraintsEmailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Vorläufiger Prüfungsplan - Rückmeldung bis spätestens %s",
		p.semester, feedbackDate)

	// Generate the PDF draft
	bufMD, err := p.DraftFSBytes(context.Background())
	if err != nil {
		log.Error().Err(err).Msg("cannot generate PDF draft")
		return err
	}

	attachments := []*mailAttachment{
		{
			Filename: fmt.Sprintf("%s_Vorlaeufiger_Pruefungsplan_FK07_%s.pdf",
				time.Now().Format("2006-01-02"),
				string(bytes.ReplaceAll([]byte(p.semester), []byte(" "), []byte("_")))),
			ContentType: "application/pdf",
			Content:     bufMD,
		},
	}

	if err := p.sendMail(run, []string{p.semesterConfig.Emails.Fs}, nil, subject, text, html, attachments, false); err != nil {
		return err
	}
	reporter.StopProgress(fmt.Sprintf("Entwurf (Fachschaft) verschickt an %s", p.recipientInfo(run, p.semesterConfig.Emails.Fs)))
	return nil
}
