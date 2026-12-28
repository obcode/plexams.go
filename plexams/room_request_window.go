package plexams

import (
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// roomRequestSlotLength is the fixed length of an exam slot for building-management
// room requests (2.5 h since 2026-12). A requested room is held until the end of its
// slot minus the next slot's Vorlauf, so there is time for the identity check and the
// teardown after the exam (decided with Oliver 2026-12-23).
const roomRequestSlotLength = 150 * time.Minute

// roomRequestWindowResult is the time range a building-management room is requested for.
type roomRequestWindowResult struct {
	From  time.Time
	Until time.Time
	// ExceedsSlot: Until reaches past the slot end (minus the next slot's Vorlauf), so
	// the window collides with the next slot in the same room. Only long exams with
	// long NTA extensions (or a large post-exam constraint) get here.
	ExceedsSlot bool
}

// ntaMinutes is the writing time of an NTA student in an exam of base minutes.
func ntaMinutes(base int, nta *model.NTA) int {
	return base * (100 + nta.DeltaDurationPercent) / 100
}

// ntaRoomMinutes returns the longest writing time (minutes) of the exam's NTA students
// that sit in the requested (big) room, i.e. without needsRoomAlone. NTAs with a room of
// their own are not counted: if their extension is very long they get a separate room.
// Returns the base duration if there is no such NTA.
func ntaRoomMinutes(exam *model.PlannedExam) int {
	base := 0
	if exam.ZpaExam != nil {
		base = exam.ZpaExam.Duration
	}
	longest := base
	for _, nta := range exam.Ntas {
		if nta == nil || nta.NeedsRoomAlone || nta.Deactivated {
			continue
		}
		if d := ntaMinutes(base, nta); d > longest {
			longest = d
		}
	}
	return longest
}

// roomRequestWindow computes the time range to request a building-management room for an
// exam that starts at start:
//
//   - from  = start - Vorlauf (15 min, or a larger preExamMinutes constraint),
//   - until = the latest of
//     start + base duration + Nachlauf,
//     start + longest NTA duration (NTAs in this room) + Nachlauf,
//     slot end - 15 min, where the slot ends after roomRequestSlotLength or at the next
//     start on the same day, whichever is earlier.
//
// nextStart is the next slot start on the same day (nil if start is the day's last slot).
func roomRequestWindow(exam *model.PlannedExam, start time.Time, nextStart *time.Time) roomRequestWindowResult {
	preBuffer, postBuffer := roomBuffers(exam.Constraints)

	slotEnd := start.Add(roomRequestSlotLength)
	if nextStart != nil && nextStart.After(start) && nextStart.Before(slotEnd) {
		slotEnd = *nextStart
	}
	slotLimit := slotEnd.Add(-roomRequestBuffer)

	until := start.Add(time.Duration(ntaRoomMinutes(exam))*time.Minute + postBuffer)
	exceeds := until.After(slotLimit)
	if !exceeds {
		until = slotLimit
	}
	return roomRequestWindowResult{
		From:        start.Add(-preBuffer),
		Until:       until,
		ExceedsSlot: exceeds,
	}
}

// nextSlotStartSameDay returns the first configured slot start after start on the same
// calendar day, or nil.
func (p *Plexams) nextSlotStartSameDay(start time.Time) *time.Time {
	var next *time.Time
	y, m, d := start.Date()
	for _, slot := range p.semesterConfig.Slots {
		s := slot.Starttime
		sy, sm, sd := s.Date()
		if sy != y || sm != m || sd != d || !s.After(start) {
			continue
		}
		if next == nil || s.Before(*next) {
			sCopy := s
			next = &sCopy
		}
	}
	return next
}
