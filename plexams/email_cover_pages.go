package plexams

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

type CoverMailData struct {
	Teacher       *model.Teacher
	PlanerName    string
	GeneratorName string
}

// coverPagePDF returns the cover-page PDF for an examer: an uploaded attachment
// (kind cover-page, key = examer id) wins as a manual override; otherwise the PDF
// is generated from the plan (cover_pages.go); the configured coverPages.dir is
// the last fallback. The returned source is a short label for logging/streaming.
func (p *Plexams) coverPagePDF(ctx context.Context, examerID int) (data []byte, source string, err error) {
	att, err := p.GetEmailAttachment(ctx, AttachmentKindCoverPage, strconv.Itoa(examerID))
	if err != nil {
		log.Error().Err(err).Int("examerID", examerID).Msg("cannot read cover page from store")
	}
	if att != nil && len(att.Data) > 0 {
		return att.Data, "upload", nil
	}

	data, err = p.CoverPagesPDFForExamer(ctx, examerID)
	if err == nil {
		return data, "generiert", nil
	}
	if ae, ok := apierr.As(err); !ok || ae.Code != apierr.CodeNotFound {
		log.Error().Err(err).Int("examerID", examerID).Msg("cannot generate cover pages")
	}

	dir := viper.GetString("coverPages.dir")
	prefix := viper.GetString("coverPages.prefix")
	filename := fmt.Sprintf("%s/%s%d.pdf", dir, prefix, examerID)
	data, err = os.ReadFile(filename)
	if err != nil {
		return nil, "", apierr.New(apierr.CodeNotFound, "Für diese Person ist kein Deckblatt hochgeladen. Die Deckblätter unter „E-Mail-Anhänge“ hochladen.")
	}
	return data, "coverPages.dir", nil
}

func (p *Plexams) SendCoverPagesMails(ctx context.Context, run bool, reporter Reporter) error {
	if err := p.emailSendAllowed(ctx, condCoverPagesSent, run); err != nil {
		return err
	}
	teachers, err := p.ExamersWithExamsPlannedByMe(ctx)
	if err != nil {
		return err
	}

	sent := 0
	for _, teacher := range teachers {
		if err := p.SendCoverPageMail(ctx, teacher.ID, run, reporter); err != nil {
			log.Error().Err(err).Int("examerID", teacher.ID).Msg("cannot send cover page mail")
		} else {
			sent++
		}
	}

	if run {
		p.markCondition(ctx, condCoverPagesSent)
	}
	reporter.Println(fmt.Sprintf("%d von %d E-Mails mit Deckblättern verschickt", sent, len(teachers)))
	return nil
}

func (p *Plexams) SendCoverPageMail(ctx context.Context, examerID int, run bool, reporter Reporter) error {
	teacher, err := p.GetTeacher(ctx, examerID)
	if err != nil {
		log.Debug().Err(err).Msg("cannot get teacher by ID")
		return err
	}

	reporter.Step(fmt.Sprintf("Deckblätter für %s", teacher.Fullname))

	pdfData, source, err := p.coverPagePDF(ctx, examerID)
	if err != nil {
		reporter.StopProgressFail(fmt.Sprintf("%s: %v", teacher.Fullname, err))
		return err
	}

	generator := "Prof. Dr. Edda Eich-Söllner" // uploaded or from coverPages.dir
	if source == "generiert" {
		generator = "Plexams"
	}
	coverMailData := &CoverMailData{
		PlanerName:    p.planer.Name,
		Teacher:       teacher,
		GeneratorName: generator,
	}

	text, html, err := p.mailRenderer().Render("coverPageEmail.md.tmpl", false, coverMailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Deckblätter für Ihre Prüfungen",
		p.semester)

	err = p.sendMail(run,
		[]string{teacher.Email},
		nil,
		subject,
		text,
		html,
		[]*mailAttachment{{
			Filename:    strings.ReplaceAll(fmt.Sprintf("%s_Deckblaetter_Pruefungen_%s.pdf", p.semester, teacher.Fullname), " ", "_"),
			ContentType: "application/pdf",
			Content:     pdfData,
		}},
		false,
	)
	if err != nil {
		reporter.StopProgressFail(fmt.Sprintf("E-Mail an %s nicht verschickt: %v", teacher.Fullname, err))
		return err
	}

	reporter.StopProgress(fmt.Sprintf("✓ an %s: %s [%s]", teacher.Fullname, p.recipientInfo(run, teacher.Email), source))
	return nil
}
