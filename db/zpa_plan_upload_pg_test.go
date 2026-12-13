package db_test

import (
	"slices"
	"testing"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/internal/pgtest"
)

func TestZPAPlanUploadRoundTrip(t *testing.T) {
	pg := pgtest.NewDB(t)
	ctx := t.Context()
	exec(t, pg, `insert into semester (id, schema_version) values ('2026-WS', 2)`)

	start := time.Date(2027, 1, 18, 15, 0, 0, 0, time.Local)
	user := "planer@example.org"
	first, err := pg.AddZPAPlanUpload(ctx, &user, "exams", []db.ZPAPlanUploadExam{
		{Ancode: 134, Starttime: start},
		{Ancode: 252, Starttime: start.Add(2 * time.Hour)},
	})
	if err != nil {
		t.Fatalf("AddZPAPlanUpload: %v", err)
	}
	second, err := pg.AddZPAPlanUpload(ctx, nil, "exams-rooms", []db.ZPAPlanUploadExam{
		{Ancode: 134, Starttime: start, Rooms: []string{"R0.007", "R1.046"}},
	})
	if err != nil {
		t.Fatalf("AddZPAPlanUpload (rooms): %v", err)
	}

	uploads, err := pg.ZPAPlanUploads(ctx)
	if err != nil {
		t.Fatalf("ZPAPlanUploads: %v", err)
	}
	if len(uploads) != 2 || uploads[0].ID != second.ID || uploads[1].ID != first.ID {
		t.Fatalf("uploads not newest first: %+v", uploads)
	}
	if uploads[1].Exams != 2 || uploads[1].User == nil || *uploads[1].User != user || uploads[1].Scope != "exams" {
		t.Errorf("first upload = %+v", uploads[1])
	}

	exams, err := pg.ZPAPlanUploadExams(ctx, first.ID)
	if err != nil {
		t.Fatalf("ZPAPlanUploadExams: %v", err)
	}
	if len(exams) != 2 || exams[0].Ancode != 134 || !exams[0].Starttime.Equal(start) || len(exams[0].Rooms) != 0 {
		t.Errorf("exams of first upload = %+v", exams)
	}
	exams, err = pg.ZPAPlanUploadExams(ctx, second.ID)
	if err != nil {
		t.Fatalf("ZPAPlanUploadExams: %v", err)
	}
	if len(exams) != 1 || !slices.Equal(exams[0].Rooms, []string{"R0.007", "R1.046"}) {
		t.Errorf("exams of second upload = %+v", exams)
	}
}
