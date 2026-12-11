package plexams

import (
	"context"
	"fmt"
	"time"
)

// SendEmailInvigilations asks the examers to enter their invigilation requirements in
// ZPA by deadline (nil means the default).
func (p *Plexams) SendEmailInvigilations(ctx context.Context, deadline *time.Time, run bool, reporter Reporter) error {
	feedback, err := feedbackDate(deadline, time.Now())
	if err != nil {
		return err
	}
	if err := p.emailSendAllowed(ctx, condInvigilationsRequested, run); err != nil {
		return err
	}
	reporter.Step("verschicke die Aufforderung, die Aufsichts-Anforderungen einzutragen")

	contraintsEmailData := &ConstraintsEmail{
		FromDate:     p.semesterConfig.From.Format("02.01.06"),
		UntilDate:    p.semesterConfig.Until.Format("02.01.06"),
		PlanerName:   p.planer.Name,
		FeedbackDate: feedback,
	}

	text, html, err := p.mailRenderer().Render("invigilationEmail.md.tmpl", true, contraintsEmailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Anforderungen an die Planung der Prüfungsaufsichten - Rückmeldung bis spätestens %s",
		p.semester, feedback)

	if err := p.sendMail(run, []string{p.semesterConfig.Emails.Profs}, nil, subject, text, html, nil, true); err != nil {
		return err
	}
	if run {
		p.markCondition(ctx, condInvigilationsRequested)
	}
	reporter.StopProgress(fmt.Sprintf("E-Mail verschickt an %s", p.recipientInfo(run, p.semesterConfig.Emails.Profs)))
	return nil
}
