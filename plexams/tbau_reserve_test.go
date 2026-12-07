package plexams

import "testing"

// Half of the reserve, rounded down, and never more than the SEB seats beyond the usable.
func TestTbauBorrowableSeats(t *testing.T) {
	for _, tc := range []struct{ seats, sebSeats, pct, want int }{
		{31, 31, 10, 2}, // 27 usable, reserve 4
		{30, 30, 10, 1}, // 27 usable, reserve 3
		{15, 15, 10, 1}, // 13 usable, reserve 2
		{10, 10, 10, 0}, // 9 usable, a reserve of one seat is never touched
		{31, 31, 0, 0},  // nothing kept free
		{31, 20, 10, 2}, // 18 of 20 SEB seats usable: 2 left
		{31, 10, 10, 1}, // 9 of 10 SEB seats usable: only 1 left
	} {
		usable, sebUsable := tbauUsableSeats(tc.seats, tc.pct), tbauUsableSeats(tc.sebSeats, tc.pct)
		if got := tbauBorrowableSeats(tc.seats, usable, tc.sebSeats, sebUsable); got != tc.want {
			t.Fatalf("%d seats (%d SEB), %d %%: got %d, want %d", tc.seats, tc.sebSeats, tc.pct, got, tc.want)
		}
	}
}
