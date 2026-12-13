package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/obcode/plexams.go/db/sqlc"
	"github.com/rs/zerolog/log"
)

// ExamTimeChange is one recorded manual change to an exam time.
type ExamTimeChange = sqlc.ExamTimeChange

// NewExamTimeChange is what a caller records; id, semester and time are set here.
type NewExamTimeChange struct {
	User         *string
	Operation    string
	Ancode       int
	OldStarttime *time.Time
	OldLocked    bool
	NewStarttime *time.Time
	NewLocked    bool
	UndoesID     *int64
}

// AddExamTimeChange records a manual change to an exam time and returns the row.
func (db *PG) AddExamTimeChange(ctx context.Context, c NewExamTimeChange) (*ExamTimeChange, error) {
	row, err := db.q(ctx).InsertExamTimeChange(ctx, sqlc.InsertExamTimeChangeParams{
		SemesterID:   db.semesterID,
		UserEmail:    c.User,
		Operation:    c.Operation,
		Ancode:       c.Ancode,
		OldStarttime: c.OldStarttime,
		OldLocked:    c.OldLocked,
		NewStarttime: c.NewStarttime,
		NewLocked:    c.NewLocked,
		UndoesID:     c.UndoesID,
	})
	if err != nil {
		log.Error().Err(err).Int("ancode", c.Ancode).Str("operation", c.Operation).Msg("cannot record exam time change")
		return nil, err
	}
	return &row, nil
}

// ExamTimeChanges returns the recorded changes, newest first; limit <= 0 means all.
func (db *PG) ExamTimeChanges(ctx context.Context, limit int) ([]ExamTimeChange, error) {
	rows, err := db.q(ctx).ListExamTimeChanges(ctx, sqlc.ListExamTimeChangesParams{
		SemesterID: db.semesterID,
		MaxRows:    max(limit, 0),
	})
	if err != nil {
		log.Error().Err(err).Msg("cannot list exam time changes")
		return nil, err
	}
	return rows, nil
}

// ExamTimeChange returns one recorded change, or nil if there is none with this id.
func (db *PG) ExamTimeChange(ctx context.Context, id int64) (*ExamTimeChange, error) {
	row, err := db.q(ctx).GetExamTimeChange(ctx, sqlc.GetExamTimeChangeParams{SemesterID: db.semesterID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		log.Error().Err(err).Int64("id", id).Msg("cannot get exam time change")
		return nil, err
	}
	return &row, nil
}

// MarkExamTimeChangeUndone claims a change for an undo. It returns nil when the
// change does not exist or is already undone -- only one of two concurrent undos wins.
func (db *PG) MarkExamTimeChangeUndone(ctx context.Context, id int64, by *string) (*ExamTimeChange, error) {
	row, err := db.q(ctx).MarkExamTimeChangeUndone(ctx, sqlc.MarkExamTimeChangeUndoneParams{
		SemesterID: db.semesterID, ID: id, UndoneBy: by,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		log.Error().Err(err).Int64("id", id).Msg("cannot mark exam time change undone")
		return nil, err
	}
	return &row, nil
}

// ClearExamTimeChangeUndone releases the claim of an undo that failed.
func (db *PG) ClearExamTimeChangeUndone(ctx context.Context, id int64) error {
	err := db.q(ctx).ClearExamTimeChangeUndone(ctx, sqlc.ClearExamTimeChangeUndoneParams{SemesterID: db.semesterID, ID: id})
	if err != nil {
		log.Error().Err(err).Int64("id", id).Msg("cannot clear undo mark of exam time change")
	}
	return err
}
