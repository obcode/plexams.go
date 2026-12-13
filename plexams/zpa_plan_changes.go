package plexams

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jszwec/csvutil"
	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
)

// zpaPlanScopeFromZPA marks a comparison base read back from the ZPA instead of recorded
// at an upload.
const zpaPlanScopeFromZPA = "zpa"

func zpaPlanScopeWithRooms(scope string) bool {
	return strings.HasPrefix(scope, "exams-rooms")
}

// recordZPAPlanUpload keeps what was just uploaded as a comparison base. A failure is
// reported but does not fail the upload, which already went through.
func (p *Plexams) recordZPAPlanUpload(ctx context.Context, scope string, withRooms bool, exams []*model.ZPAExamPlan, reporter Reporter) {
	entries := make([]db.ZPAPlanUploadExam, 0, len(exams))
	for _, e := range exams {
		start, err := parseZPAPlanTime(e.Date, e.Time)
		if err != nil {
			log.Error().Err(err).Int("ancode", e.AnCode).Msg("cannot parse uploaded exam time")
			continue
		}
		var rooms []string
		if withRooms {
			rooms = zpaPlanRoomNames(e.Rooms)
		}
		entries = append(entries, db.ZPAPlanUploadExam{Ancode: e.AnCode, Starttime: start, Rooms: rooms})
	}
	if _, err := p.dbClient.AddZPAPlanUpload(ctx, p.actingUser(ctx), scope, entries); err != nil {
		reporter.Warnf("Der hochgeladene Stand konnte nicht als Vergleichsbasis gespeichert werden; „Änderungen seit ZPA-Upload“ kennt diesen Upload deshalb nicht.")
	}
}

// parseZPAPlanTime reads the date and time of an uploaded exam ("02.01.2006", "15:04";
// additional exams may also carry ISO dates).
func parseZPAPlanTime(date, clock string) (time.Time, error) {
	for _, layout := range []string{"02.01.2006 15:04", "2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, date+" "+clock, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown date/time %q %q", date, clock)
}

func zpaPlanRoomNames(rooms []*model.ZPAExamPlanRoom) []string {
	names := make([]string, 0, len(rooms))
	for _, r := range rooms {
		if r != nil && !slices.Contains(names, r.RoomName) {
			names = append(names, r.RoomName)
		}
	}
	sort.Strings(names)
	return names
}

// RecordZPAPlanFromZPA records the plan as it stands in the ZPA now as a comparison base,
// for an upload made before uploads were recorded. Only exams known locally count.
func (p *Plexams) RecordZPAPlanFromZPA(ctx context.Context) (*model.ZPAPlanUpload, error) {
	if err := p.ResetZPA(); err != nil { // fresh client: the cached one holds the exams of its start
		log.Error().Err(err).Msg("cannot connect to zpa")
		return nil, wrapGerman(err, "Das ZPA ist gerade nicht erreichbar")
	}
	var entries []db.ZPAPlanUploadExam
	for _, e := range p.zpa.client.GetExams() {
		if e.Date == "" || e.Date == "-" {
			continue
		}
		start, err := parseZPAPlanTime(e.Date, e.Starttime)
		if err != nil {
			log.Warn().Err(err).Int("ancode", e.AnCode).Msg("zpa exam with unreadable time; skipped")
			continue
		}
		local, err := p.GetZpaExamByAncode(ctx, e.AnCode)
		if err != nil {
			return nil, err
		}
		if local == nil {
			continue // not one of ours
		}
		entries = append(entries, db.ZPAPlanUploadExam{Ancode: e.AnCode, Starttime: start})
	}
	if len(entries) == 0 {
		return nil, apierr.New(apierr.CodeInvalidInput, "Im ZPA steht noch für keine unserer Prüfungen ein Termin, es gibt also nichts, wogegen verglichen werden könnte.")
	}
	upload, err := p.dbClient.AddZPAPlanUpload(ctx, p.actingUser(ctx), zpaPlanScopeFromZPA, entries)
	if err != nil {
		return nil, err
	}
	return toModelZPAPlanUpload(upload), nil
}

// ZPAPlanUploads returns the recorded comparison bases, newest first.
func (p *Plexams) ZPAPlanUploads(ctx context.Context) ([]*model.ZPAPlanUpload, error) {
	uploads, err := p.dbClient.ZPAPlanUploads(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*model.ZPAPlanUpload, 0, len(uploads))
	for _, u := range uploads {
		out = append(out, toModelZPAPlanUpload(u))
	}
	return out, nil
}

func toModelZPAPlanUpload(u *db.ZPAPlanUpload) *model.ZPAPlanUpload {
	return &model.ZPAPlanUpload{
		ID: int(u.ID), UploadedAt: u.UploadedAt, User: u.User, Scope: u.Scope, Exams: u.Exams,
		WithRooms: zpaPlanScopeWithRooms(u.Scope),
	}
}

// ZPAPlanChanges compares the plan as an upload would send it now with a recorded upload
// (default: the first one). Nil when no upload is recorded.
func (p *Plexams) ZPAPlanChanges(ctx context.Context, uploadID *int) (*model.ZPAPlanChanges, error) {
	uploads, err := p.dbClient.ZPAPlanUploads(ctx)
	if err != nil {
		return nil, err
	}
	if len(uploads) == 0 {
		return nil, nil
	}
	base := uploads[len(uploads)-1] // newest first: the last one is the first upload
	if uploadID != nil {
		idx := slices.IndexFunc(uploads, func(u *db.ZPAPlanUpload) bool { return u.ID == int64(*uploadID) })
		if idx < 0 {
			return nil, apierr.Newf(apierr.CodeNotFound, "Einen ZPA-Upload mit der Nummer %d gibt es in diesem Semester nicht.", *uploadID)
		}
		base = uploads[idx]
	}
	withRooms := zpaPlanScopeWithRooms(base.Scope)

	before, err := p.dbClient.ZPAPlanUploadExams(ctx, base.ID)
	if err != nil {
		return nil, err
	}
	plannedExams, err := p.PlannedExams(ctx)
	if err != nil {
		return nil, err
	}
	now, err := p.currentZPAPlan(ctx, plannedExams, withRooms)
	if err != nil {
		return nil, err
	}

	byZpaAncode := make(map[int]*model.ZPAExam, len(plannedExams))
	for _, e := range plannedExams {
		if e.ZpaExam != nil {
			byZpaAncode[e.ZpaExam.AnCode] = e.ZpaExam
		}
	}
	changes := diffZPAPlan(before, now, withRooms)
	for _, c := range changes {
		zpaExam := byZpaAncode[c.Ancode]
		if zpaExam == nil {
			if zpaExam, err = p.GetZpaExamByAncode(ctx, c.Ancode); err != nil {
				return nil, err
			}
		}
		c.Programs = []string{}
		if zpaExam != nil {
			c.Module, c.MainExamer = zpaExam.Module, zpaExam.MainExamer
			c.Programs = append(c.Programs, zpaExam.Groups...)
		}
	}
	return &model.ZPAPlanChanges{Base: toModelZPAPlanUpload(base), Changes: changes}, nil
}

// currentZPAPlan is the plan as an upload would send it now, keyed by ZPA ancode: the
// same exams as UploadPlan (zpaUploadStart) plus the additional exams. Rooms only with
// withRooms, as their names (ONLINE* as ONLINE, like the upload).
func (p *Plexams) currentZPAPlan(ctx context.Context, plannedExams []*model.PlannedExam, withRooms bool) (map[int]db.ZPAPlanUploadExam, error) {
	now := make(map[int]db.ZPAPlanUploadExam)
	for _, exam := range plannedExams {
		start, ok, _ := zpaUploadStart(exam)
		if !ok || exam.ZpaExam == nil {
			continue
		}
		var rooms []string
		if withRooms {
			planned, err := p.dbClient.PlannedRoomsForAncode(ctx, exam.Ancode)
			if err != nil {
				return nil, err
			}
			for _, r := range planned {
				name := r.RoomName
				if strings.HasPrefix(name, "ONLINE") {
					name = "ONLINE"
				}
				if !slices.Contains(rooms, name) {
					rooms = append(rooms, name)
				}
			}
			sort.Strings(rooms)
		}
		now[exam.ZpaExam.AnCode] = db.ZPAPlanUploadExam{Ancode: exam.ZpaExam.AnCode, Starttime: start, Rooms: rooms}
	}
	additional, err := p.additionalExamPlans(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range additional {
		start, err := parseZPAPlanTime(e.Date, e.Time)
		if err != nil {
			log.Warn().Err(err).Int("ancode", e.AnCode).Msg("additional exam with unreadable time; not compared")
			continue
		}
		var rooms []string
		if withRooms {
			rooms = zpaPlanRoomNames(e.Rooms)
		}
		now[e.AnCode] = db.ZPAPlanUploadExam{Ancode: e.AnCode, Starttime: start, Rooms: rooms}
	}
	return now, nil
}

// diffZPAPlan lists the exams that differ between an upload (before) and now, sorted by
// the earlier of the two times, then ancode. Rooms count only with compareRooms.
func diffZPAPlan(before []db.ZPAPlanUploadExam, now map[int]db.ZPAPlanUploadExam, compareRooms bool) []*model.ZPAPlanChange {
	changes := make([]*model.ZPAPlanChange, 0)
	seen := make(map[int]bool, len(before))
	for _, b := range before {
		seen[b.Ancode] = true
		bStart := b.Starttime
		c := &model.ZPAPlanChange{Ancode: b.Ancode, Before: &bStart, RoomsBefore: nonNil(b.Rooms), RoomsAfter: []string{}}
		n, ok := now[b.Ancode]
		switch {
		case !ok:
			c.Kind = model.ZPAPlanChangeKindRemoved
		case !n.Starttime.Equal(b.Starttime):
			c.Kind = model.ZPAPlanChangeKindMoved
		case compareRooms && !slices.Equal(nonNil(n.Rooms), nonNil(b.Rooms)):
			c.Kind = model.ZPAPlanChangeKindRooms
		default:
			continue
		}
		if ok {
			nStart := n.Starttime
			c.After, c.RoomsAfter = &nStart, nonNil(n.Rooms)
		}
		changes = append(changes, c)
	}
	for ancode, n := range now {
		if seen[ancode] {
			continue
		}
		nStart := n.Starttime
		changes = append(changes, &model.ZPAPlanChange{
			Kind: model.ZPAPlanChangeKindAdded, Ancode: ancode, After: &nStart,
			RoomsBefore: []string{}, RoomsAfter: nonNil(n.Rooms),
		})
	}
	first := func(c *model.ZPAPlanChange) time.Time {
		switch {
		case c.Before == nil:
			return *c.After
		case c.After == nil || c.Before.Before(*c.After):
			return *c.Before
		default:
			return *c.After
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		ti, tj := first(changes[i]), first(changes[j])
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return changes[i].Ancode < changes[j].Ancode
	})
	return changes
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CsvZPAPlanChange is one row of the CSV of the changes since a ZPA upload.
type CsvZPAPlanChange struct {
	Change      string `csv:"Änderung"`
	Ancode      int    `csv:"Ancode"`
	Module      string `csv:"Modul"`
	MainExamer  string `csv:"Erstprüfende:r"`
	Programs    string `csv:"Studiengänge"`
	Before      string `csv:"Termin im ZPA-Upload"`
	After       string `csv:"Termin jetzt"`
	RoomsBefore string `csv:"Räume im ZPA-Upload"`
	RoomsAfter  string `csv:"Räume jetzt"`
}

var zpaPlanChangeLabels = map[model.ZPAPlanChangeKind]string{
	model.ZPAPlanChangeKindMoved:   "verschoben",
	model.ZPAPlanChangeKindAdded:   "neu im Plan",
	model.ZPAPlanChangeKindRemoved: "nicht mehr im Plan",
	model.ZPAPlanChangeKindRooms:   "andere Räume",
}

// CsvForZPAPlanChangesBytes renders zpaPlanChanges as CSV, for passing on to the planners
// of the other faculties.
func (p *Plexams) CsvForZPAPlanChangesBytes(ctx context.Context, uploadID *int) ([]byte, error) {
	changes, err := p.ZPAPlanChanges(ctx, uploadID)
	if err != nil {
		return nil, err
	}
	if changes == nil {
		return nil, apierr.New(apierr.CodeInvalidInput, "Es ist noch kein ZPA-Upload gespeichert, gegen den verglichen werden könnte.")
	}
	when := func(t *time.Time) string {
		if t == nil {
			return "–"
		}
		return slotLabelDE(*t)
	}
	rows := make([]CsvZPAPlanChange, 0, len(changes.Changes))
	for _, c := range changes.Changes {
		rows = append(rows, CsvZPAPlanChange{
			Change: zpaPlanChangeLabels[c.Kind], Ancode: c.Ancode, Module: c.Module, MainExamer: c.MainExamer,
			Programs: strings.Join(c.Programs, ", "), Before: when(c.Before), After: when(c.After),
			RoomsBefore: strings.Join(c.RoomsBefore, ", "), RoomsAfter: strings.Join(c.RoomsAfter, ", "),
		})
	}
	return csvutil.Marshal(rows)
}
