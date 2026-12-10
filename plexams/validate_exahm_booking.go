package plexams

import (
	"time"

	"github.com/obcode/plexams.go/plexams/anny"
)

// ntaNachlaufSlack is the time that must stay free in the Nachlauf after the longest NTA
// time extension of an EXaHM/SEB exam: the NTA students write into the Nachlauf, and the
// room still needs a few minutes before the booking ends.
const ntaNachlaufSlack = 5 * time.Minute

// exahmBookingCheck is the result of checking an EXaHM/SEB exam against the Anny
// bookings: whether one booking covers Vorlauf + exam + Nachlauf, and whether the
// longest NTA extension still fits into the Nachlauf with ntaNachlaufSlack to spare.
type exahmBookingCheck struct {
	windowFrom, windowUntil time.Time
	covered                 bool
	ntaExtra                time.Duration // longest NTA extension (0 without NTA)
	ntaFits                 bool
}

// checkExahmBooking checks the booking window of an EXaHM/SEB exam starting at start with
// the base duration base, the longest NTA-extended duration longest (== base without NTA)
// and the room buffers pre/post (exahmRoomBuffers).
func checkExahmBooking(bookings []anny.RoomBooking, start time.Time, base, longest, pre, post time.Duration) exahmBookingCheck {
	c := exahmBookingCheck{windowFrom: start.Add(-pre), windowUntil: start.Add(base + post)}
	for _, b := range bookings {
		if anny.Covers(b.From, b.Until, c.windowFrom, c.windowUntil) {
			c.covered = true
			break
		}
	}
	if longest > base {
		c.ntaExtra = longest - base
	}
	c.ntaFits = c.ntaExtra == 0 || c.ntaExtra+ntaNachlaufSlack <= post
	return c
}
