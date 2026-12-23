package plexams

import (
	"context"
	"sort"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// roomRequestKey identifies a room request: room + absolute start time.
type roomRequestKey struct {
	room  string
	start int64
}

func keyOf(room string, start time.Time) roomRequestKey {
	return roomRequestKey{room: room, start: start.Unix()}
}

// RoomRequestTimeChanges computes, read-only, which existing room requests the current
// time rule (roomRequestWindow) would enlarge. The requests are not regenerated: room,
// start time, active and approved stay as they are, only the window grows.
//
// The window of a request is the one the generator computes for the same room and start
// time. A request the generator would not produce (added by hand, or the room choice
// changed since) gets the largest window of the slot's exams that need a request room.
// Windows are only ever enlarged (min of the froms, max of the untils), so a hand-made
// extension survives.
func (p *Plexams) RoomRequestTimeChanges(ctx context.Context) ([]*model.RoomRequestTimeChange, error) {
	requests, err := p.dbClient.RoomRequests(ctx)
	if err != nil {
		return nil, err
	}
	if len(requests) == 0 {
		return []*model.RoomRequestTimeChange{}, nil
	}

	preview, err := p.GenerateRoomRequestsPreview(ctx)
	if err != nil {
		return nil, err
	}
	generated := make(map[roomRequestKey]*model.RoomRequestPreview, len(preview))
	for _, item := range preview {
		if item.Starttime != nil {
			generated[keyOf(item.Room, *item.Starttime)] = item
		}
	}

	slotWindows := make(map[int64]*roomRequestWindowResult)
	slotWindow := func(start time.Time) (*roomRequestWindowResult, error) {
		if w, ok := slotWindows[start.Unix()]; ok {
			return w, nil
		}
		exams, err := p.ExamsAt(ctx, start)
		if err != nil {
			return nil, err
		}
		var widest *roomRequestWindowResult
		next := p.nextSlotStartSameDay(start)
		for _, exam := range exams {
			if !needsRequestRoom(exam) {
				continue
			}
			w := roomRequestWindow(exam, start, next)
			if widest == nil {
				widest = &w
				continue
			}
			if w.From.Before(widest.From) {
				widest.From = w.From
			}
			if w.Until.After(widest.Until) {
				widest.Until = w.Until
			}
			widest.ExceedsSlot = widest.ExceedsSlot || w.ExceedsSlot
		}
		slotWindows[start.Unix()] = widest
		return widest, nil
	}

	changes := make([]*model.RoomRequestTimeChange, 0)
	for _, req := range requests {
		if req.Starttime == nil {
			continue
		}
		start := *req.Starttime

		var window roomRequestWindowResult
		var ancode *int
		if item, ok := generated[keyOf(req.Room, start)]; ok {
			window = roomRequestWindowResult{From: item.From, Until: item.Until, ExceedsSlot: item.ExceedsSlot}
			if item.Exam != nil {
				a := item.Exam.Ancode
				ancode = &a
			}
		} else {
			w, err := slotWindow(start)
			if err != nil {
				return nil, err
			}
			if w == nil {
				continue // no exam in the slot that needs a request room: nothing to compute from
			}
			window = *w
		}

		newFrom, newUntil := req.From, req.Until
		if window.From.Before(newFrom) {
			newFrom = window.From
		}
		if window.Until.After(newUntil) {
			newUntil = window.Until
		}
		if newFrom.Equal(req.From) && newUntil.Equal(req.Until) {
			continue
		}
		changes = append(changes, &model.RoomRequestTimeChange{
			Room:        req.Room,
			Starttime:   start,
			From:        req.From,
			Until:       req.Until,
			NewFrom:     newFrom,
			NewUntil:    newUntil,
			Approved:    req.Approved,
			ExceedsSlot: window.ExceedsSlot,
			Ancode:      ancode,
		})
	}

	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].Room != changes[j].Room {
			return changes[i].Room < changes[j].Room
		}
		return changes[i].Starttime.Before(changes[j].Starttime)
	})
	return changes, nil
}

// ApplyRoomRequestTimeChanges writes RoomRequestTimeChanges in one transaction. Every
// change enlarges the window, so an approved request loses its approval (the database
// resets it, see SetRoomRequestWindow). Returns the number of requests changed.
func (p *Plexams) ApplyRoomRequestTimeChanges(ctx context.Context) (int, error) {
	changes, err := p.RoomRequestTimeChanges(ctx)
	if err != nil {
		return 0, err
	}
	err = p.dbClient.InTransaction(ctx, func(ctx context.Context) error {
		for _, change := range changes {
			request, err := p.dbClient.UpdateRoomRequestTime(ctx, change.Room, change.Starttime, change.NewFrom, change.NewUntil)
			if err != nil {
				return err
			}
			if request == nil {
				return errNoRoomRequest(change.Room, change.Starttime)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(changes), nil
}
