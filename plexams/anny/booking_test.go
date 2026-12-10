package anny

import (
	"testing"
	"time"
)

func at(h, m int) time.Time { return time.Date(2026, 1, 20, h, m, 0, 0, time.Local) }

func TestMergeRoomBookings(t *testing.T) {
	t.Run("fewer than two entries returned unchanged", func(t *testing.T) {
		in := []RoomBooking{{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true}}
		got := MergeRoomBookings(in)
		if len(got) != 1 {
			t.Fatalf("got %d entries, want 1", len(got))
		}
	})

	t.Run("adjacent same-room same-approval bookings merge", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true},
			{From: at(10, 0), Until: at(12, 0), Rooms: []string{"R1.006"}, Approved: true},
		}
		got := MergeRoomBookings(in)
		if len(got) != 1 {
			t.Fatalf("got %d entries, want 1 merged", len(got))
		}
		if !got[0].From.Equal(at(8, 0)) || !got[0].Until.Equal(at(12, 0)) {
			t.Errorf("merged span = [%v,%v], want [08:00,12:00]", got[0].From, got[0].Until)
		}
	})

	t.Run("overlapping same-room bookings merge to the later end", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(8, 0), Until: at(11, 0), Rooms: []string{"R1.006"}, Approved: true},
			{From: at(10, 0), Until: at(12, 0), Rooms: []string{"R1.006"}, Approved: true},
		}
		got := MergeRoomBookings(in)
		if len(got) != 1 || !got[0].Until.Equal(at(12, 0)) {
			t.Fatalf("got %+v, want single entry until 12:00", got)
		}
	})

	t.Run("different approval status does not merge", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true},
			{From: at(10, 0), Until: at(12, 0), Rooms: []string{"R1.006"}, Approved: false},
		}
		got := MergeRoomBookings(in)
		if len(got) != 2 {
			t.Errorf("got %d entries, want 2 (different approval)", len(got))
		}
	})

	t.Run("different rooms do not merge", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true},
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.049"}, Approved: true},
		}
		got := MergeRoomBookings(in)
		if len(got) != 2 {
			t.Errorf("got %d entries, want 2 (different rooms)", len(got))
		}
	})

	t.Run("non-adjacent same-room bookings stay separate", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true},
			{From: at(13, 0), Until: at(15, 0), Rooms: []string{"R1.006"}, Approved: true},
		}
		got := MergeRoomBookings(in)
		if len(got) != 2 {
			t.Errorf("got %d entries, want 2 (gap between them)", len(got))
		}
	})

	t.Run("same room with different casing/whitespace normalizes and merges (unsorted input)", func(t *testing.T) {
		in := []RoomBooking{
			{From: at(10, 0), Until: at(12, 0), Rooms: []string{" r1.006 "}, Approved: true},
			{From: at(8, 0), Until: at(10, 0), Rooms: []string{"R1.006"}, Approved: true},
		}
		got := MergeRoomBookings(in)
		if len(got) != 1 {
			t.Errorf("got %d entries, want 1 (normalized same room, unsorted input)", len(got))
		}
	})
}

func TestCovers(t *testing.T) {
	winStart, winEnd := at(8, 0), at(9, 45) // required window [08:00, 09:45]
	cases := []struct {
		name        string
		from, until time.Time
		want        bool
	}{
		{"covers strictly", at(7, 59), at(9, 46), true},
		{"covers exactly", at(8, 0), at(9, 45), true},
		{"starts too late", at(8, 1), at(9, 46), false},
		{"ends too early", at(7, 59), at(9, 44), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Covers(c.from, c.until, winStart, winEnd); got != c.want {
				t.Errorf("Covers = %v, want %v", got, c.want)
			}
		})
	}
}
