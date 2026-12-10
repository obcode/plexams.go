package db

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/obcode/plexams.go/db/sqlc"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

// examRoomsPhaseRunFormatVersion is the shape of model.ExamScheduleReport as it
// is stored for the last EXaHM/SEB phase run. Raise it when a field of the
// report (or of the types below it) is renamed, removed or changes its meaning.
// An added field needs no bump: an older snapshot reads it as its zero value.
const examRoomsPhaseRunFormatVersion = 1

// SaveExamRoomsPhaseRun stores the report of the last EXaHM/SEB phase run,
// replacing the one before it: one row per semester.
//
// The conflict lists are left out here rather than by the caller, so that no
// caller can put them in: they name the affected students, and a snapshot is
// the one place where a name would outlive the registration it came from.
func (db *PG) SaveExamRoomsPhaseRun(ctx context.Context, run *model.ExamRoomsPhaseRun) error {
	report := *run.Report
	report.Conflicts = make([]*model.ExamScheduleConflict, 0)
	report.ResolvedConflicts = make([]*model.ExamScheduleConflict, 0)

	blob, err := json.Marshal(&report)
	if err != nil {
		log.Error().Err(err).Msg("cannot encode exam rooms phase report")
		return err
	}

	err = db.q(ctx).UpsertExamRoomsPhaseRun(ctx, sqlc.UpsertExamRoomsPhaseRunParams{
		SemesterID:    db.semesterID,
		FinishedAt:    run.FinishedAt,
		StartedBy:     run.StartedBy,
		Report:        blob,
		FormatVersion: examRoomsPhaseRunFormatVersion,
	})
	if err != nil {
		log.Error().Err(err).Msg("cannot save exam rooms phase run")
		return err
	}
	return nil
}

// ExamRoomsPhaseRun returns the last EXaHM/SEB phase run, or (nil, nil) when
// there is none.
//
// Unlike the other jsonb documents, a snapshot written in another format
// version is not an error but "none": nothing is computed from it, it is only
// shown, and the next run writes a readable one. Failing here would take the
// whole page down for the sake of an outdated report.
func (db *PG) ExamRoomsPhaseRun(ctx context.Context) (*model.ExamRoomsPhaseRun, error) {
	row, err := db.q(ctx).GetExamRoomsPhaseRun(ctx, db.semesterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		log.Error().Err(err).Msg("cannot find exam rooms phase run")
		return nil, err
	}

	if row.FormatVersion != examRoomsPhaseRunFormatVersion {
		log.Warn().Int("stored", row.FormatVersion).Int("want", examRoomsPhaseRunFormatVersion).
			Msg("ignoring exam rooms phase run of another format version")
		return nil, nil
	}

	var report model.ExamScheduleReport
	if err := json.Unmarshal(row.Report, &report); err != nil {
		log.Error().Err(err).Msg("cannot decode exam rooms phase report")
		return nil, err
	}
	if report.Moves == nil { // kept before the report had moves
		report.Moves = make([]*model.ExamScheduleMove, 0)
	}
	return &model.ExamRoomsPhaseRun{
		FinishedAt: row.FinishedAt,
		StartedBy:  row.StartedBy,
		Report:     &report,
	}, nil
}
