package db

import (
	"context"

	"github.com/obcode/plexams.go/db/sqlc"
	"github.com/rs/zerolog/log"
)

// ExamMeansDecision is what a planner did about a deviation between an exam's aids
// (Hilfsmittel) and its EXaHM/SEB marking: accepted it (AcceptedAt set) and/or asked
// the examer (InquirySentAt set).
type ExamMeansDecision = sqlc.ExamMeansCheck

// ExamMeansDecisions returns the stored decisions of the semester, keyed by ancode.
func (db *PG) ExamMeansDecisions(ctx context.Context) (map[int]*ExamMeansDecision, error) {
	rows, err := db.q(ctx).ListExamMeansChecks(ctx, db.semesterID)
	if err != nil {
		log.Error().Err(err).Msg("cannot get exam means decisions")
		return nil, err
	}
	out := make(map[int]*ExamMeansDecision, len(rows))
	for i := range rows {
		out[rows[i].Ancode] = &rows[i]
	}
	return out, nil
}

// AcceptExamMeansCheck stores that the deviation of an exam fits as it is, for the
// state described by fingerprint.
func (db *PG) AcceptExamMeansCheck(ctx context.Context, ancode int, note string, user *string, fingerprint string) error {
	err := db.q(ctx).AcceptExamMeansCheck(ctx, sqlc.AcceptExamMeansCheckParams{
		SemesterID:          db.semesterID,
		Ancode:              ancode,
		AcceptedNote:        &note,
		AcceptedBy:          user,
		AcceptedFingerprint: &fingerprint,
	})
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot accept exam means check")
	}
	return err
}

// ClearExamMeansCheckAcceptance removes an acceptance; it reports whether there was one.
func (db *PG) ClearExamMeansCheckAcceptance(ctx context.Context, ancode int) (bool, error) {
	n, err := db.q(ctx).ClearExamMeansCheckAcceptance(ctx, sqlc.ClearExamMeansCheckAcceptanceParams{
		SemesterID: db.semesterID,
		Ancode:     ancode,
	})
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot clear exam means check acceptance")
		return false, err
	}
	return n > 0, nil
}

// RecordExamMeansInquiry notes that the examer was asked about the exam's aids.
func (db *PG) RecordExamMeansInquiry(ctx context.Context, ancode int, user *string) error {
	err := db.q(ctx).RecordExamMeansInquiry(ctx, sqlc.RecordExamMeansInquiryParams{
		SemesterID:    db.semesterID,
		Ancode:        ancode,
		InquirySentBy: user,
	})
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot record exam means inquiry")
	}
	return err
}
