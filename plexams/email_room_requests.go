package plexams

import (
	"context"
	"fmt"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/email"
)

// SendEmailRoomRequests sends the request for building-management rooms to the
// Gebäudemanagement. It lists all active room requests grouped by room and then
// by day, with their (buffered) time ranges. run == false is a dry run that only
// mails the dry-run recipient.
func (p *Plexams) SendEmailRoomRequests(ctx context.Context, run bool, reporter Reporter) error {
	if err := p.emailSendAllowed(ctx, condRoomRequestsSent, run); err != nil {
		return err
	}
	reporter.Step("sammle die aktiven Raum-Anfragen")

	requests, err := p.RoomRequests(ctx)
	if err != nil {
		return err
	}

	rooms := email.BuildRoomRequestRooms(requests)
	if len(rooms) == 0 {
		reporter.StopProgress("keine aktiven Raum-Anfragen, nichts zu verschicken")
		return nil
	}

	emailData := &email.RoomRequestEmail{
		SemesterName: p.semester,
		PlanerName:   p.planer.Name,
		Rooms:        rooms,
	}

	text, html, err := p.mailRenderer().Render("roomRequestEmail.md.tmpl", false, emailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Raumanfrage für die Prüfungsplanung", p.semester)

	if err := p.sendMail(run, []string{p.semesterConfig.Emails.RoomManagement}, nil, subject, text, html, nil, false); err != nil {
		return err
	}
	if run {
		p.markCondition(ctx, condRoomRequestsSent)
		active := make([]*model.RoomRequest, 0, len(requests))
		for _, req := range requests {
			if req.Active {
				active = append(active, req)
			}
		}
		if err := p.markRoomRequestsSent(ctx, active); err != nil {
			return err
		}
	}
	reporter.StopProgress(fmt.Sprintf("E-Mail verschickt an %s", p.recipientInfo(run, p.semesterConfig.Emails.RoomManagement)))
	return nil
}

// SendEmailRoomRequestChanges sends a follow-up mail to the Gebäudemanagement that lists
// only the changes since the earlier mails (RoomRequestChanges): additional rooms/times,
// changed time ranges and cancelled requests. After a real send the mailed state is
// recorded, so the next follow-up starts from there. It needs the first room-request mail
// to have gone out; it can be sent any number of times. run == false is a dry run that
// only mails the dry-run recipient and records nothing.
func (p *Plexams) SendEmailRoomRequestChanges(ctx context.Context, run bool, reporter Reporter) error {
	if !p.conditionDone(ctx, condRoomRequestsSent) {
		return apierr.Newf(apierr.CodeInvalidInput, "Die erste Raum-Anfrage ans Gebäudemanagement wurde noch nicht verschickt. Zuerst die vollständige Anfrage senden.")
	}
	reporter.Step("vergleiche die Raum-Anfragen mit den bisher verschickten")

	changes, err := p.RoomRequestChanges(ctx)
	if err != nil {
		return err
	}
	if len(changes.Added)+len(changes.Changed)+len(changes.Cancelled) == 0 {
		reporter.StopProgress("keine Änderungen seit der letzten E-Mail, nichts zu verschicken")
		return nil
	}

	emailData := &email.RoomRequestChangesEmail{
		SemesterName: p.semester,
		PlanerName:   p.planer.Name,
		Added:        email.BuildRoomRequestChangeRooms(changes.Added, false),
		Changed:      email.BuildRoomRequestChangeRooms(changes.Changed, true),
		Cancelled:    email.BuildRoomRequestCancelledRooms(changes.Cancelled),
	}

	text, html, err := p.mailRenderer().Render("roomRequestChangesEmail.md.tmpl", false, emailData)
	if err != nil {
		return err
	}

	subject := fmt.Sprintf("[Prüfungsplanung %s] Änderungen zur Raumanfrage für die Prüfungsplanung", p.semester)

	if err := p.sendMail(run, []string{p.semesterConfig.Emails.RoomManagement}, nil, subject, text, html, nil, false); err != nil {
		return err
	}
	if run {
		if err := p.markRoomRequestsSent(ctx, changes.Added, changes.Changed, changes.Cancelled); err != nil {
			return err
		}
	}
	reporter.StopProgress(fmt.Sprintf("E-Mail mit %d neuen, %d geänderten und %d stornierten Anfragen verschickt an %s",
		len(changes.Added), len(changes.Changed), len(changes.Cancelled),
		p.recipientInfo(run, p.semesterConfig.Emails.RoomManagement)))
	return nil
}
