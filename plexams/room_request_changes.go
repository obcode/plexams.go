package plexams

import (
	"context"

	"github.com/obcode/plexams.go/graph/model"
)

// roomRequestChanges sorts the requests into what a follow-up mail has to tell the
// building management, compared with what the earlier mails said (sent*):
//
//   - added: active, and never mailed or cancelled in an earlier mail,
//   - changed: active and mailed, but with a different time range,
//   - cancelled: inactive, but mailed as wanted.
//
// Inactive requests that were never mailed do not concern the building management.
func roomRequestChanges(requests []*model.RoomRequest) *model.RoomRequestChanges {
	changes := &model.RoomRequestChanges{
		Added:     []*model.RoomRequest{},
		Changed:   []*model.RoomRequest{},
		Cancelled: []*model.RoomRequest{},
	}
	for _, req := range requests {
		sentActive := req.SentActive != nil && *req.SentActive
		switch {
		case req.Active && !sentActive:
			changes.Added = append(changes.Added, req)
		case req.Active && (req.SentFrom == nil || req.SentUntil == nil ||
			!req.SentFrom.Equal(req.From) || !req.SentUntil.Equal(req.Until)):
			changes.Changed = append(changes.Changed, req)
		case !req.Active && sentActive:
			changes.Cancelled = append(changes.Cancelled, req)
		}
	}
	return changes
}

// RoomRequestChanges returns, read-only, the differences between the room requests and
// what the earlier mails told the building management.
func (p *Plexams) RoomRequestChanges(ctx context.Context) (*model.RoomRequestChanges, error) {
	requests, err := p.dbClient.RoomRequests(ctx)
	if err != nil {
		return nil, err
	}
	return roomRequestChanges(requests), nil
}

// markRoomRequestsSent records, after a real send, what the mail told the building
// management about each of the given requests: their current time range and whether
// they are wanted.
func (p *Plexams) markRoomRequestsSent(ctx context.Context, requests ...[]*model.RoomRequest) error {
	return p.dbClient.InTransaction(ctx, func(ctx context.Context) error {
		for _, list := range requests {
			for _, req := range list {
				if req.Starttime == nil {
					continue
				}
				if err := p.dbClient.SetRoomRequestSent(ctx, req.Room, *req.Starttime, req.From, req.Until, req.Active); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
