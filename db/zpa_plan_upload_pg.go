package db

import (
	"context"
	"time"

	"github.com/obcode/plexams.go/db/sqlc"
	"github.com/rs/zerolog/log"
)

// ZPAPlanUpload is one recorded plan upload to the ZPA (or a base read back from it).
type ZPAPlanUpload struct {
	ID         int64
	UploadedAt time.Time
	User       *string
	Scope      string
	Exams      int
}

// ZPAPlanUploadExam is one exam of a recorded upload: the ZPA ancode, its start time and
// the uploaded room names (empty without rooms).
type ZPAPlanUploadExam struct {
	Ancode    int
	Starttime time.Time
	Rooms     []string
}

// AddZPAPlanUpload records an upload with its exams in one transaction and returns it.
func (db *PG) AddZPAPlanUpload(ctx context.Context, user *string, scope string, exams []ZPAPlanUploadExam) (*ZPAPlanUpload, error) {
	var upload *ZPAPlanUpload
	err := db.InTransaction(ctx, func(ctx context.Context) error {
		row, err := db.q(ctx).InsertZPAPlanUpload(ctx, sqlc.InsertZPAPlanUploadParams{
			SemesterID: db.semesterID, UserEmail: user, Scope: scope,
		})
		if err != nil {
			return err
		}
		for _, e := range exams {
			rooms := e.Rooms
			if rooms == nil {
				rooms = []string{}
			}
			if err := db.q(ctx).InsertZPAPlanUploadExam(ctx, sqlc.InsertZPAPlanUploadExamParams{
				SemesterID: db.semesterID, UploadID: row.ID, Ancode: e.Ancode, Starttime: e.Starttime, Rooms: rooms,
			}); err != nil {
				return err
			}
		}
		upload = &ZPAPlanUpload{ID: row.ID, UploadedAt: row.UploadedAt, User: row.UserEmail, Scope: row.Scope, Exams: len(exams)}
		return nil
	})
	if err != nil {
		log.Error().Err(err).Str("scope", scope).Msg("cannot record zpa plan upload")
		return nil, err
	}
	return upload, nil
}

// ZPAPlanUploads returns the recorded uploads of the semester, newest first.
func (db *PG) ZPAPlanUploads(ctx context.Context) ([]*ZPAPlanUpload, error) {
	rows, err := db.q(ctx).ListZPAPlanUploads(ctx, db.semesterID)
	if err != nil {
		log.Error().Err(err).Msg("cannot list zpa plan uploads")
		return nil, err
	}
	uploads := make([]*ZPAPlanUpload, 0, len(rows))
	for _, r := range rows {
		uploads = append(uploads, &ZPAPlanUpload{ID: r.ID, UploadedAt: r.UploadedAt, User: r.UserEmail, Scope: r.Scope, Exams: r.Exams})
	}
	return uploads, nil
}

// ZPAPlanUploadExams returns the exams of one recorded upload.
func (db *PG) ZPAPlanUploadExams(ctx context.Context, uploadID int64) ([]ZPAPlanUploadExam, error) {
	rows, err := db.q(ctx).ListZPAPlanUploadExams(ctx, sqlc.ListZPAPlanUploadExamsParams{SemesterID: db.semesterID, UploadID: uploadID})
	if err != nil {
		log.Error().Err(err).Int64("upload", uploadID).Msg("cannot list exams of zpa plan upload")
		return nil, err
	}
	exams := make([]ZPAPlanUploadExam, 0, len(rows))
	for _, r := range rows {
		exams = append(exams, ZPAPlanUploadExam{Ancode: r.Ancode, Starttime: r.Starttime, Rooms: r.Rooms})
	}
	return exams, nil
}
