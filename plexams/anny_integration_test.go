package plexams

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/anny"
)

// Characterization tests for the DB-backed Anny booking logic that feeds the Terminplan
// generator (annyBookedBySlot) and the room-request views (ExahmRoomsFromAnnyBookings).
// They run against a throwaway PostgreSQL database (internal/pgtest) and are skipped
// when none is configured. Pinned before decomposing the plexams package.

func intPtr(i int) *int { return &i }

// annyTestPlexams builds a *Plexams wired to a throwaway DB with one two-hour slot
// (day 1 / slot 1) starting 2026-01-20 08:30, so a booking window can cover it.
func annyTestPlexams(t *testing.T) (*Plexams, context.Context, time.Time) {
	t.Helper()
	dbClient := pgtest.NewDBWithSemester(t)
	ctx := context.Background()

	slotStart := time.Date(2026, 1, 20, 8, 30, 0, 0, time.Local)
	p := &Plexams{
		dbClient: dbClient,
		semesterConfig: &model.SemesterConfig{
			Starttimes: []*model.Starttime{{Start: "08:30"}, {Start: "10:30"}},
		},
		allSlots: []*model.Slot{{Starttime: slotStart}},
	}
	p.anny = anny.New(dbClient, anny.Config{})
	return p, ctx, slotStart
}

func TestAnnyBookedBySlot(t *testing.T) {
	p, ctx, slotStart := annyTestPlexams(t)

	// Rooms master data: one Anny EXaHM room, one Anny SEB room (reduced SEB seats),
	// one non-Anny room (must be ignored), one deactivated Anny room (must be ignored).
	for _, r := range []*model.Room{
		{Name: "T3.014", Seats: 30, RequestWith: model.RoomRequestTypeAnny, Exahm: true},
		{Name: "T3.015", Seats: 40, RequestWith: model.RoomRequestTypeAnny, Seb: true, SebSeats: intPtr(20)},
		{Name: "R1.006", Seats: 50, RequestWith: model.RoomRequestTypeNone, Exahm: true},
		{Name: "T3.099", Seats: 60, RequestWith: model.RoomRequestTypeAnny, Exahm: true, Deactivated: true},
	} {
		if _, err := p.dbClient.AddRoom(ctx, r); err != nil {
			t.Fatalf("AddRoom(%s): %v", r.Name, err)
		}
	}

	if err := p.dbClient.SetAnnyConfig(ctx, &model.AnnyConfig{PersonalizationNames: []string{"Braun"}}); err != nil {
		t.Fatalf("SetAnnyConfig: %v", err)
	}

	// Number is the booking's identity in Anny and the primary key here, so every
	// fixture needs its own. Under Mongo these were six appended documents; sharing
	// a number now means six upserts into one row, and only the last survives.
	n := 0
	covers := func(room, who string) *model.AnnyBooking {
		n++
		return &model.AnnyBooking{
			Number:              fmt.Sprintf("B%03d", n),
			Room:                room,
			PersonalizationName: who,
			StartDate:           slotStart.Add(-30 * time.Minute), // 08:00
			EndDate:             slotStart.Add(150 * time.Minute), // 11:00, covers 08:30..10:30
			Status:              "accepted",
		}
	}
	bookings := []*model.AnnyBooking{
		covers("T3.014", "Braun"), // ours, EXaHM room -> counts
		covers("T3.015", "Braun"), // ours, SEB room -> counts SEB seats
		covers("R1.006", "Braun"), // ours but not an Anny room -> ignored
		covers("T3.099", "Braun"), // ours, Anny, but deactivated -> ignored
		covers("T3.014", "Meier"), // someone else's -> ignored
		{ // ours but window ends before the slot block finishes -> ignored
			Number: "B006",
			Room:   "T3.014", PersonalizationName: "Braun",
			StartDate: slotStart.Add(-30 * time.Minute), EndDate: slotStart.Add(60 * time.Minute), // ends 09:30
			Status: "accepted",
		},
	}
	if err := p.dbClient.SaveAnnyBookings(ctx, bookings); err != nil {
		t.Fatalf("SaveAnnyBookings: %v", err)
	}

	got, err := p.annyBookedByTime(ctx, []time.Time{slotStart})
	if err != nil {
		t.Fatalf("annyBookedByTime: %v", err)
	}
	sb := got[slotStart]
	if sb == nil {
		t.Fatal("no slotBooking for the 08:30 slot")
		return // unreachable, but pins sb as non-nil for degraded-typecheck static analysis
	}
	if sb.exahmSeats != 30 {
		t.Errorf("exahmSeats = %d, want 30 (only T3.014)", sb.exahmSeats)
	}
	if sb.sebSeats != 20 {
		t.Errorf("sebSeats = %d, want 20 (T3.015 reduced SEB seats)", sb.sebSeats)
	}
	if sb.seats != 70 {
		t.Errorf("seats = %d, want 70 (T3.014 30 + T3.015 40)", sb.seats)
	}
	if !sb.rooms["T3.014"] || !sb.rooms["T3.015"] {
		t.Errorf("rooms = %v, want T3.014 and T3.015 booked", sb.rooms)
	}
	if sb.rooms["R1.006"] || sb.rooms["T3.099"] {
		t.Errorf("rooms = %v, must not include non-Anny/deactivated rooms", sb.rooms)
	}
}

// Two bookings of one room that touch are one window: a start time whose block straddles
// the seam is booked. A gap between them, a canceled half or someone else's half is not.
func TestAnnyBookedByTimeMergesAdjacentBookings(t *testing.T) {
	p, ctx, slotStart := annyTestPlexams(t) // block 08:30..10:30

	for _, name := range []string{"T3.014", "T3.015", "T3.016", "T3.017"} {
		if _, err := p.dbClient.AddRoom(ctx, &model.Room{Name: name, Seats: 30, RequestWith: model.RoomRequestTypeAnny, Exahm: true}); err != nil {
			t.Fatalf("AddRoom(%s): %v", name, err)
		}
	}
	if err := p.dbClient.SetAnnyConfig(ctx, &model.AnnyConfig{PersonalizationNames: []string{"Braun"}}); err != nil {
		t.Fatalf("SetAnnyConfig: %v", err)
	}

	n := 0
	booking := func(room, who, status string, fromMin, untilMin int) *model.AnnyBooking {
		n++
		return &model.AnnyBooking{
			Number: fmt.Sprintf("M%03d", n), Room: room, PersonalizationName: who, Status: status,
			StartDate: slotStart.Add(time.Duration(fromMin) * time.Minute),
			EndDate:   slotStart.Add(time.Duration(untilMin) * time.Minute),
		}
	}
	if err := p.dbClient.SaveAnnyBookings(ctx, []*model.AnnyBooking{
		// T3.014: 08:00-09:30 and 09:30-11:00, written with a stray space like Anny does
		booking("T3.014", "Braun", "accepted", -30, 60),
		booking(" T3.014", "Braun", "accepted", 60, 150),
		// T3.015: 08:00-09:30 and 09:45-11:00 -- a gap of 15 minutes
		booking("T3.015", "Braun", "accepted", -30, 60),
		booking("T3.015", "Braun", "accepted", 75, 150),
		// T3.016: the second half is canceled
		booking("T3.016", "Braun", "accepted", -30, 60),
		booking("T3.016", "Braun", "canceled", 60, 150),
		// T3.017: the second half belongs to someone else
		booking("T3.017", "Braun", "accepted", -30, 60),
		booking("T3.017", "Meier", "accepted", 60, 150),
	}); err != nil {
		t.Fatalf("SaveAnnyBookings: %v", err)
	}

	got, err := p.annyBookedByTime(ctx, []time.Time{slotStart})
	if err != nil {
		t.Fatalf("annyBookedByTime: %v", err)
	}
	sb := got[slotStart]
	if sb == nil {
		t.Fatal("no slotBooking for the 08:30 slot")
		return
	}
	if !sb.rooms["T3.014"] {
		t.Error("T3.014 is booked without a gap from 08:00 to 11:00 and must count for 08:30")
	}
	for _, room := range []string{"T3.015", "T3.016", "T3.017"} {
		if sb.rooms[room] {
			t.Errorf("%s is not ours for the whole block and must not count", room)
		}
	}
	if sb.exahmSeats != 30 || sb.seats != 30 || len(sb.roomList) != 1 {
		t.Errorf("exahmSeats = %d, seats = %d, rooms = %d, want 30, 30 and 1 (T3.014 once)", sb.exahmSeats, sb.seats, len(sb.roomList))
	}
}

func TestAnnyBookedBySlotEmptyKeys(t *testing.T) {
	p, ctx, _ := annyTestPlexams(t)
	got, err := p.annyBookedByTime(ctx, nil)
	if err != nil {
		t.Fatalf("annyBookedByTime(nil): %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d entries for no keys, want 0", len(got))
	}
}

func TestExahmRoomsFromAnnyBookings(t *testing.T) {
	p, ctx, slotStart := annyTestPlexams(t)

	if _, err := p.dbClient.AddRoom(ctx, &model.Room{Name: "T3.014", Seats: 30, RequestWith: model.RoomRequestTypeAnny, Exahm: true}); err != nil {
		t.Fatalf("AddRoom: %v", err)
	}
	if err := p.dbClient.SetAnnyConfig(ctx, &model.AnnyConfig{PersonalizationNames: []string{"Braun"}}); err != nil {
		t.Fatalf("SetAnnyConfig: %v", err)
	}
	if err := p.dbClient.SaveAnnyBookings(ctx, []*model.AnnyBooking{
		{Number: "B001", Room: "T3.014", PersonalizationName: "Braun", StartDate: slotStart, EndDate: slotStart.Add(2 * time.Hour), Status: "accepted"},
		{Number: "B002", Room: "T3.014", PersonalizationName: "Meier", StartDate: slotStart, EndDate: slotStart.Add(2 * time.Hour), Status: "accepted"}, // not ours
		{Number: "B003", Room: "R9.999", PersonalizationName: "Braun", StartDate: slotStart, EndDate: slotStart.Add(2 * time.Hour), Status: "accepted"}, // unknown room
	}); err != nil {
		t.Fatalf("SaveAnnyBookings: %v", err)
	}

	entries, err := p.ExahmRoomsFromAnnyBookings(ctx)
	if err != nil {
		t.Fatalf("ExahmRoomsFromAnnyBookings: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1 (only our T3.014 booking)", len(entries))
	}
	if len(entries[0].Rooms) != 1 || entries[0].Rooms[0] != "T3.014" {
		t.Errorf("entry rooms = %v, want [T3.014]", entries[0].Rooms)
	}
	if !entries[0].Approved {
		t.Errorf("entry should be approved (status accepted)")
	}
}

func TestAnnyConfigRoundTrip(t *testing.T) {
	p, ctx, _ := annyTestPlexams(t)

	// Nothing stored yet: AnnyConfig returns the (empty) config-file seed, never nil names.
	cfg, err := p.AnnyConfig(ctx)
	if err != nil {
		t.Fatalf("AnnyConfig: %v", err)
	}
	if cfg == nil || cfg.PersonalizationNames == nil {
		t.Fatalf("AnnyConfig with nothing stored = %+v, want non-nil names", cfg)
	}

	// Setting trims blanks and drops empties.
	set, err := p.SetAnnyPersonalizationNames(ctx, []string{" Braun ", "", "Meier"})
	if err != nil {
		t.Fatalf("SetAnnyPersonalizationNames: %v", err)
	}
	if len(set.PersonalizationNames) != 2 || set.PersonalizationNames[0] != "Braun" || set.PersonalizationNames[1] != "Meier" {
		t.Fatalf("stored names = %v, want [Braun Meier]", set.PersonalizationNames)
	}

	names := p.anny.PersonalizationNames(ctx)
	if len(names) != 2 {
		t.Errorf("PersonalizationNames = %v, want 2 names", names)
	}
}

func TestMarkMineAnnyBookings(t *testing.T) {
	p, ctx, slotStart := annyTestPlexams(t)
	if err := p.dbClient.SetAnnyConfig(ctx, &model.AnnyConfig{PersonalizationNames: []string{"Braun"}}); err != nil {
		t.Fatalf("SetAnnyConfig: %v", err)
	}
	if err := p.dbClient.SaveAnnyBookings(ctx, []*model.AnnyBooking{
		{Number: "B001", Room: "T3.014", PersonalizationName: "Braun", StartDate: slotStart, EndDate: slotStart.Add(time.Hour), Status: "accepted"},
		{Number: "B002", Room: "T3.014", PersonalizationName: "Meier", StartDate: slotStart, EndDate: slotStart.Add(time.Hour), Status: "accepted"},
	}); err != nil {
		t.Fatalf("SaveAnnyBookings: %v", err)
	}

	bookings, err := p.AllAnnyBookings(ctx)
	if err != nil {
		t.Fatalf("AllAnnyBookings: %v", err)
	}
	mine := 0
	for _, b := range bookings {
		if b.Mine {
			mine++
		}
	}
	if mine != 1 {
		t.Errorf("got %d mine=true bookings, want 1 (Braun)", mine)
	}
}
