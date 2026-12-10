package db

import (
	"context"

	"github.com/obcode/plexams.go/db/sqlc"
	"github.com/rs/zerolog/log"
)

// PinnedPrograms returns the joint study programs held for the exam-schedule
// generation, sorted.
func (db *PG) PinnedPrograms(ctx context.Context) ([]string, error) {
	programs, err := db.q(ctx).ListPinnedPrograms(ctx, db.semesterID)
	if err != nil {
		log.Error().Err(err).Msg("cannot get pinned programs")
		return nil, err
	}
	if programs == nil {
		programs = []string{}
	}
	return programs, nil
}

// SetProgramPinned holds or releases a study program. Idempotent.
func (db *PG) SetProgramPinned(ctx context.Context, program string, pinned bool) error {
	var err error
	if pinned {
		err = db.q(ctx).PinProgram(ctx, sqlc.PinProgramParams{SemesterID: db.semesterID, Program: program})
	} else {
		err = db.q(ctx).UnpinProgram(ctx, sqlc.UnpinProgramParams{SemesterID: db.semesterID, Program: program})
	}
	if err != nil {
		log.Error().Err(err).Str("program", program).Bool("pinned", pinned).Msg("cannot set program pin")
	}
	return err
}
