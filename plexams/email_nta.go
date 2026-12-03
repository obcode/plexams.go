package plexams

import (
	"context"
	"fmt"
	"sort"

	set "github.com/deckarep/golang-set/v2"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/email"
	"github.com/rs/zerolog/log"
)

type NTAEmail struct {
	NTA        *model.Student
	Exams      []*model.PlannedExam
	PlanerName string
}

func (p *Plexams) SendHandicapsMailsNTARoomAlone(ctx context.Context, mtknr string, run bool, reporter Reporter) error {
	// "all" is the bulk send and may go out only once; a single student (specific
	// mtknr) can always be (re-)sent.
	if mtknr == "all" {
		if err := p.emailSendAllowed(ctx, condNTARoomAloneSent, run); err != nil {
			return err
		}
	}
	reporter.Step("verschicke die E-Mails an Studierende mit Anspruch auf einen eigenen Raum")
	ntas, err := p.NtasWithRegs(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get ntas")
		return err
	}
	sent := 0
	for _, nta := range ntas {
		if mtknr != "all" && mtknr != nta.Mtknr {
			log.Debug().Str("mtknr", mtknr).Msg("student with mtknr not found")
			continue
		}
		if !nta.Nta.NeedsRoomAlone {
			continue
		}

		exams := make([]*model.PlannedExam, 0, len(nta.ZpaAncodes))
		for _, ancode := range nta.ZpaAncodes {
			exam, err := p.PlannedExam(ctx, ancode)
			if err != nil {
				log.Error().Err(err).Int("ancode", ancode).Msg("cannot get exam")
				return err
			}
			if exam.Constraints == nil || !exam.Constraints.NotPlannedByMe {
				exams = append(exams, exam)
			}
		}

		// Only registered for exams other faculties plan: we book no extra room,
		// so the mail would promise nothing and list nothing.
		if len(exams) == 0 {
			if mtknr != "all" {
				return apierr.New(apierr.CodeInvalidInput, fmt.Sprintf("%s ist nur zu Prüfungen angemeldet, die nicht von uns geplant werden – keine E-Mail nötig.", nta.Name))
			}
			log.Info().Str("mtknr", nta.Mtknr).Msg("no exams planned by me, skipping room-alone mail")
			reporter.Printf("  – %s übersprungen: keine von uns geplante Prüfung", nta.Name)
			continue
		}

		// sort the listed exams chronologically by their exam date/time
		// (unplaced exams sort last)
		sort.SliceStable(exams, func(i, j int) bool {
			si, oki := planEntryStart(exams[i].PlanEntry)
			sj, okj := planEntryStart(exams[j].PlanEntry)
			if !oki || !okj {
				return oki && !okj
			}
			return si.Before(sj)
		})

		to := []string{}
		cc := []string{}
		if nta.Nta.Email != nil {
			to = []string{*nta.Nta.Email}
			for _, exam := range exams {
				teacher, err := p.GetTeacher(ctx, exam.ZpaExam.MainExamerID)
				if err != nil {
					log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot get teacher")
					return err
				}
				cc = append(cc, teacher.Email)
			}
		}

		err = p.SendHandicapsMailToStudentRoomAlone(ctx, run, to, cc, &NTAEmail{
			NTA:        nta,
			Exams:      exams,
			PlanerName: p.planer.Name,
		})
		if err != nil {
			return err
		}
		reporter.Printf("  ✓ %s %s", nta.Name, p.recipientInfo(run, to...))
		sent++
	}
	if run && mtknr == "all" {
		p.markCondition(ctx, condNTARoomAloneSent)
	}
	reporter.StopProgress(fmt.Sprintf("%d E-Mails zum eigenen Raum verschickt", sent))
	return nil
}

func (p *Plexams) SendHandicapsMailToStudentRoomAlone(ctx context.Context, run bool, to []string, cc []string, handicapsEmail *NTAEmail) error {
	log.Debug().Interface("to", to).Msg("sending email")

	text, html, err := p.mailRenderer().Render("handicapEmailRoomAlone.md.tmpl", false, handicapsEmail)
	if err != nil {
		return err
	}

	return p.sendMail(run,
		to,
		cc,
		fmt.Sprintf("[Prüfungsplanung %s] Eigener Raum für Ihre Prüfung(en)", p.semester),
		text,
		html,
		nil,
		false,
	)
}

type NTAEmailExamAndRoom struct {
	Exam        *model.PlannedExam
	Room        *model.PlannedRoom
	Invigilator *model.Teacher
	Date        string // e.g. "Mo, 13.07.2026"
	Time        string // e.g. "08:30"
	// Waiver is set when the student deliberately gave up their room-alone right
	// for this exam (the stored reason); empty otherwise.
	Waiver string
}

type NTAEmailWithRooms struct {
	NTA           *model.Student
	ExamsWithRoom []NTAEmailExamAndRoom
	PlanerName    string
}

func (p *Plexams) SendHandicapsMailsNTAPlanned(ctx context.Context, run bool, reporter Reporter) error {
	if err := p.emailSendAllowed(ctx, condNTAPlannedSent, run); err != nil {
		return err
	}
	reporter.Step("verschicke die Rauminfos an die Studierenden mit Nachteilsausgleich")
	ntas, err := p.NtasWithRegs(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get ntas")
		return err
	}

	waiverReasons, err := p.ntaRoomAloneWaiverReasons(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get nta room-alone waivers")
		return err
	}

	atLeastOneEmailMissing := false
	for _, nta := range ntas {
		if nta.Nta.Email == nil || *nta.Nta.Email == "" {
			log.Error().Str("mtknr", nta.Mtknr).Str("name", nta.Name).Msg("no email set")
			atLeastOneEmailMissing = true
		}
	}
	if atLeastOneEmailMissing {
		return apierr.New(apierr.CodeInvalidInput, "Mindestens einer Person mit Nachteilsausgleich fehlt die E-Mail-Adresse, deshalb wurde nichts verschickt. Unter „NTA-Stammdaten“ die Adressen ergänzen.")
	}

	for _, nta := range ntas {
		exams := make([]*model.PlannedExam, 0, len(nta.ZpaAncodes))
		for _, ancode := range nta.ZpaAncodes {
			exam, err := p.PlannedExam(ctx, ancode)
			if err != nil {
				log.Error().Err(err).Int("ancode", ancode).Msg("cannot get exam")
				return err
			}
			if exam.Constraints == nil || !exam.Constraints.NotPlannedByMe {
				exams = append(exams, exam)
			}
		}

		if len(exams) == 0 {
			log.Info().Str("mtknr", nta.Mtknr).Str("name", nta.Name).Msg("no exams planned by me")
			continue
		}

		var to, cc []string

		examsWithRoom := make([]NTAEmailExamAndRoom, 0, len(exams))
		to = []string{*nta.Nta.Email}
		ccSet := set.NewSet[string]()
		for _, exam := range exams {
			teacher, err := p.GetTeacher(ctx, exam.ZpaExam.MainExamerID)
			if err != nil {
				log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot get teacher")
				return err
			}
			ccSet.Add(teacher.Email)
			// invigilators cc
			room, err := p.PlannedRoomForStudent(ctx, exam.Ancode, nta.Mtknr)
			if room == nil || err != nil {
				log.Error().Int("ancode", exam.Ancode).Str("mtknr", nta.Mtknr).Msg("no room")
				continue
			}
			start, ok := planEntryStart(exam.PlanEntry)
			if !ok {
				log.Error().Int("ancode", exam.Ancode).Str("mtknr", nta.Mtknr).Msg("exam not planned")
				continue
			}
			invigilator, err := p.invigilatorForRoomAtTime(ctx, room.RoomName, start)
			if err != nil || invigilator == nil {
				log.Error().Err(err).Int("ancode", exam.Ancode).Str("room", room.RoomName).
					Time("starttime", start).
					Msg("cannot get invigilator")
				continue
			}
			log.Debug().Str("mtknr", nta.Mtknr).Str("name", nta.Name).Str("room", room.RoomName).Str("invigilator", invigilator.Fullname).
				Msg("found info")
			ccSet.Add(invigilator.Email)
			examsWithRoom = append(examsWithRoom, NTAEmailExamAndRoom{
				Exam:        exam,
				Room:        room,
				Invigilator: invigilator,
				Date:        email.DateDE(start),
				Time:        email.TimeDE(start),
				Waiver:      waiverReasons[ntaExamKey{nta.Mtknr, exam.Ancode}],
			})
		}
		cc = ccSet.ToSlice()

		// sort the listed exams chronologically by their exam date/time
		sort.SliceStable(examsWithRoom, func(i, j int) bool {
			si, oki := planEntryStart(examsWithRoom[i].Exam.PlanEntry)
			sj, okj := planEntryStart(examsWithRoom[j].Exam.PlanEntry)
			if !oki || !okj {
				return oki && !okj
			}
			return si.Before(sj)
		})

		err = p.SendHandicapsMailToStudentPlanned(ctx, run, to, cc, &NTAEmailWithRooms{
			NTA:           nta,
			ExamsWithRoom: examsWithRoom,
			PlanerName:    p.planer.Name,
		})
		if err != nil {
			return err
		}
		reporter.Printf("  ✓ %s %s", nta.Name, p.recipientInfo(run, to...))
	}
	if run {
		p.markCondition(ctx, condNTAPlannedSent)
	}
	reporter.StopProgress("Rauminfos an die Studierenden mit Nachteilsausgleich verschickt")
	return nil
}

func (p *Plexams) SendHandicapsMailToStudentPlanned(ctx context.Context, run bool, to []string, cc []string, handicapsEmail *NTAEmailWithRooms) error {
	log.Debug().Interface("to", to).Msg("sending email")

	text, html, err := p.mailRenderer().Render("handicapEmailPlanned.md.tmpl", false, handicapsEmail)
	if err != nil {
		return err
	}

	return p.sendMail(run,
		to,
		cc,
		fmt.Sprintf("[Prüfungsplanung %s] Räume für Ihre Prüfung(en)", p.semester),
		text,
		html,
		nil,
		false,
	)
}

type NewNTA struct {
	Student    *model.Student
	Exams      []*model.PlannedExam
	PlanerName string
}

func (p *Plexams) SendMailNewNTA(ctx context.Context, mtknr string, run bool, reporter Reporter) error {
	student, err := p.StudentByMtknr(ctx, mtknr)
	if err != nil {
		log.Error().Err(err).Str("mtknr", mtknr).Msg("cannot get nta")
		return err
	}
	if student == nil {
		return apierr.New(apierr.CodeNotFound, "Zu dieser Matrikelnummer gibt es keine Anmeldungen.")
	}
	reporter.Step(fmt.Sprintf("informiere die Prüfenden über den Nachteilsausgleich von %s", student.Name))
	if student.Nta == nil {
		log.Error().Str("mtknr", mtknr).Msg("student is not an nta")
		return apierr.New(apierr.CodeInvalidInput, "Diese Person hat keinen Nachteilsausgleich eingetragen.")
	}
	examerIDsSet := set.NewSet[int]()
	exams := make([]*model.PlannedExam, 0, len(student.ZpaAncodes))
	for _, ancode := range student.ZpaAncodes {
		exam, err := p.PlannedExam(ctx, ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", ancode).Msg("cannot get exam")
			return err
		}
		if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
			continue
		}
		examerIDsSet.Add(exam.ZpaExam.MainExamerID)
		exams = append(exams, exam)
	}
	if len(exams) == 0 {
		return apierr.New(apierr.CodeInvalidInput, fmt.Sprintf("%s ist nur zu Prüfungen angemeldet, die nicht von uns geplant werden – es gibt keine Prüfenden zu informieren.", student.Name))
	}
	to := make([]string, 0, examerIDsSet.Cardinality())
	for _, examerID := range examerIDsSet.ToSlice() {
		examer, err := p.GetTeacher(ctx, examerID)
		if err != nil {
			log.Error().Err(err).Int("teacherID", examerID).Msg("cannot get examer")
			return err
		}
		to = append(to, examer.Email)
	}
	log.Debug().Interface("to", to).Msg("sending email to examers about new nta")

	newNTA := &NewNTA{
		Student:    student,
		Exams:      exams,
		PlanerName: p.planer.Name,
	}

	text, html, err := p.mailRenderer().Render("newNTAEmail.md.tmpl", false, newNTA)
	if err != nil {
		return err
	}

	if err := p.sendMail(run,
		to,
		nil,
		fmt.Sprintf("[Prüfungsplanung %s] Neuer NTA", p.semester),
		text,
		html,
		nil,
		false,
	); err != nil {
		return err
	}
	reporter.StopProgress(fmt.Sprintf("E-Mail verschickt an %s", p.recipientInfo(run, to...)))
	return nil
}
