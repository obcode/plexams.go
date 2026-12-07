package plexams

import (
	"context"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/anny"
	"github.com/obcode/plexams.go/plexams/preplancalc"
)

// slotBooking is the EXaHM/SEB capacity WE have already booked in Anny (T-building)
// for one slot.
type slotBooking struct {
	exahmSeats int
	sebSeats   int
	seats      int             // total physical seats of the booked rooms (each room once)
	rooms      map[string]bool // normalized names of rooms already booked for the slot
	roomList   []*model.Room   // the same rooms as records, ordered by room name
}

// slotBlockDuration is the length of a slot block (spacing between consecutive start
// times, e.g. 2h), used to check a booking covers a whole slot. Defaults to 120 min.
func slotBlockDuration(starttimes []*model.Starttime) time.Duration {
	block := 120 * time.Minute
	if len(starttimes) >= 2 {
		t0, e0 := time.Parse("15:04", starttimes[0].Start)
		t1, e1 := time.Parse("15:04", starttimes[1].Start)
		if e0 == nil && e1 == nil && t1.After(t0) {
			block = t1.Sub(t0)
		}
	}
	return block
}

// annyBookedByTime returns, for each given start time, the EXaHM/SEB seats we have already
// booked in Anny in the T-building rooms. A room counts when our confirmed bookings of it
// cover the whole block of that start time -- one booking or several that touch. Only our
// own bookings count (matched by the configured personalization names).
func (p *Plexams) annyBookedByTime(ctx context.Context, starts []time.Time) (map[time.Time]*slotBooking, error) {
	result := make(map[time.Time]*slotBooking, len(starts))
	if len(starts) == 0 {
		return result, nil
	}

	bookings, err := p.dbClient.AllAnnyBookings(ctx)
	if err != nil {
		return nil, err
	}
	names := p.anny.PersonalizationNames(ctx)

	// a booking must cover the whole slot block (e.g. a 12:30 exam in a 2h slot runs until
	// 14:30), not just the slot start — otherwise a room booked only until 13:30 would be
	// wrongly counted as available for the 12:30 slot.
	block := slotBlockDuration(p.semesterConfig.Starttimes)

	rooms, err := p.dbClient.Rooms(ctx)
	if err != nil {
		return nil, err
	}
	// only T-building (Anny) rooms count toward the booked capacity
	annyRoom := make(map[string]*model.Room, len(rooms))
	for _, r := range rooms {
		if !r.Deactivated && r.RequestWith == model.RoomRequestTypeAnny {
			annyRoom[preplancalc.NormRoomName(r.Name)] = r
		}
	}

	// Our confirmed bookings of the Anny rooms, with adjacent or overlapping bookings of the
	// same room merged into one window: a room booked 08:00-10:30 and again 10:30-15:00 is
	// ours from 08:00 to 15:00 without a gap, so a start time whose block straddles the seam
	// (10:00-12:30) is booked. The booking-window gate (bookedExahmIntervals) merges the
	// same way; counting each booking on its own here made the two disagree, and the start
	// time looked unbooked to the solver although the gate would have accepted it.
	entries := make([]anny.RoomBooking, 0, len(bookings))
	for _, b := range bookings {
		if b.Room == "" {
			continue
		}
		if !anny.MatchesAnyPersonalization(b.PersonalizationName, names) {
			continue // only our bookings
		}
		if !anny.IsApprovedStatus(b.Status) {
			continue // only confirmed bookings — a canceled/pending one is not capacity
		}
		if annyRoom[preplancalc.NormRoomName(b.Room)] == nil {
			continue
		}
		entries = append(entries, anny.RoomBooking{From: b.StartDate, Until: b.EndDate, Rooms: []string{b.Room}, Approved: true})
	}
	windows := anny.MergeRoomBookings(entries)

	for _, start := range starts {
		sb := &slotBooking{rooms: map[string]bool{}}
		result[start] = sb
		for _, w := range windows {
			// the (merged) booking must fully cover the slot block [start, start+block]
			if !anny.Covers(w.From, w.Until, start, start.Add(block)) {
				continue
			}
			n := preplancalc.NormRoomName(w.Rooms[0])
			if sb.rooms[n] {
				continue
			}
			room := annyRoom[n]
			if room == nil {
				continue
			}
			if room.Exahm {
				sb.exahmSeats += room.Seats
			}
			if room.Seb {
				seats := room.Seats
				if room.SebSeats != nil {
					seats = *room.SebSeats
				}
				sb.sebSeats += seats
			}
			sb.seats += room.Seats // physical seats, each booked room once
			sb.rooms[n] = true
			sb.roomList = append(sb.roomList, room)
		}
	}
	return result, nil
}
