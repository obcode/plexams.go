package plexams

import (
	"context"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/principal"
	"github.com/rs/zerolog/log"
)

// The manual changes to exam times are recorded with the time before and after, so
// the Terminplan page can list the latest ones and undo one. Only setExamTime and
// fixExamTime are recorded: the generator rewrites the whole plan and has its own
// dry run, and a lock on its own does not move anything.

const (
	opSetExamTime = "setExamTime"
	opFixExamTime = "fixExamTime"
	opUndo        = "undo"

	defaultExamTimeChanges = 20
)

// actingUser is who makes a change: the signed-in user on the server, the local
// operator otherwise -- the same identity the mutation log records.
func (p *Plexams) actingUser(ctx context.Context) *string {
	if pr := principal.From(ctx); pr != nil && pr.Email != "" {
		email := pr.Email
		return &email
	}
	return p.OperatorID()
}

// recordExamTimeChange records a change of an exam's plan entry from before to after.
// Nothing is recorded when neither the time nor the lock changed. A failure is only
// logged: the change itself has happened, and the mutation log still has it.
func (p *Plexams) recordExamTimeChange(ctx context.Context, operation string, ancode int, before, after *model.PlanEntry, undoes *int64) *db.ExamTimeChange {
	oldStart, oldLocked := entryTime(before)
	newStart, newLocked := entryTime(after)
	if sameTime(oldStart, newStart) && oldLocked == newLocked && undoes == nil {
		return nil
	}
	change, err := p.dbClient.AddExamTimeChange(ctx, db.NewExamTimeChange{
		User:         p.actingUser(ctx),
		Operation:    operation,
		Ancode:       ancode,
		OldStarttime: oldStart,
		OldLocked:    oldLocked,
		NewStarttime: newStart,
		NewLocked:    newLocked,
		UndoesID:     undoes,
	})
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("exam time changed, but the change could not be recorded")
		return nil
	}
	return change
}

func entryTime(e *model.PlanEntry) (*time.Time, bool) {
	if e == nil || e.Starttime == nil {
		return nil, false
	}
	t := *e.Starttime
	return &t, e.Locked
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// ExamTimeChanges returns the latest recorded changes, newest first, with module,
// examiner and whether each can be undone right now. limit nil means 20, <= 0 all.
func (p *Plexams) ExamTimeChanges(ctx context.Context, limit *int) ([]*model.ExamTimeChange, error) {
	n := defaultExamTimeChanges
	if limit != nil {
		n = *limit
	}
	rows, err := p.dbClient.ExamTimeChanges(ctx, n)
	if err != nil {
		return nil, err
	}
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return nil, err
	}
	current := make(map[int]*model.PlanEntry, len(entries))
	for _, e := range entries {
		current[e.Ancode] = e
	}
	names := p.newExamNamer(ctx, nil)
	out := make([]*model.ExamTimeChange, 0, len(rows))
	for i := range rows {
		out = append(out, examTimeChangeModel(&rows[i], current[rows[i].Ancode], names))
	}
	return out, nil
}

func examTimeChangeModel(c *db.ExamTimeChange, current *model.PlanEntry, names examNamer) *model.ExamTimeChange {
	m := &model.ExamTimeChange{
		ID:           int(c.ID),
		Time:         c.ChangedAt,
		User:         c.UserEmail,
		Operation:    c.Operation,
		Ancode:       c.Ancode,
		OldStarttime: c.OldStarttime,
		OldLocked:    c.OldLocked,
		NewStarttime: c.NewStarttime,
		NewLocked:    c.NewLocked,
		UndoneAt:     c.UndoneAt,
		UndoneBy:     c.UndoneBy,
		Undoable:     c.UndoneAt == nil && stillThere(c, current),
	}
	if c.UndoesID != nil {
		id := int(*c.UndoesID)
		m.UndoesID = &id
	}
	names.name(c.Ancode) // fills names.info from the lookup for exams not assembled
	if info, ok := names.info[c.Ancode]; ok && info.module != "" {
		module, examer := info.module, info.examer
		m.Module = &module
		if examer != "" {
			m.MainExamer = &examer
		}
	}
	return m
}

// stillThere reports whether the exam still sits where the change put it, with the
// lock it set.
func stillThere(c *db.ExamTimeChange, current *model.PlanEntry) bool {
	start, locked := entryTime(current)
	return sameTime(start, c.NewStarttime) && (start == nil || locked == c.NewLocked)
}

// UndoExamTimeChange puts the exam of a recorded change back where it was before:
// the old time with the old lock, or out of the plan when it had no time. Refused
// when the change is already undone or the exam has been moved since -- undoing it
// then would silently throw away the later move.
func (p *Plexams) UndoExamTimeChange(ctx context.Context, id int) (*model.ExamTimeChange, error) {
	change, err := p.dbClient.ExamTimeChange(ctx, int64(id))
	if err != nil {
		return nil, err
	}
	if change == nil {
		return nil, apierr.Newf(apierr.CodeNotFound, "Die Änderung %d gibt es nicht (mehr). Bitte die Seite neu laden.", id)
	}
	names := p.newExamNamer(ctx, nil)
	if change.UndoneAt != nil {
		return nil, apierr.Newf(apierr.CodeInvalidInput, "Diese Änderung an %s ist schon rückgängig gemacht. Bitte die Seite neu laden.", names.name(change.Ancode))
	}
	current, err := p.dbClient.PlanEntry(ctx, change.Ancode)
	if err != nil {
		return nil, err
	}
	if !stillThere(change, current) {
		where := "hat inzwischen keinen Termin mehr"
		if start, _ := entryTime(current); start != nil {
			where = "liegt inzwischen am " + slotLabelDE(*start)
		}
		return nil, apierr.Newf(apierr.CodeInvalidInput, "%s %s. Diese Änderung lässt sich deshalb nicht mehr rückgängig machen; bitte zuerst die neuere Änderung rückgängig machen oder die Prüfung von Hand verschieben.", names.name(change.Ancode), where)
	}
	if err := p.refuseFollower(ctx, change.Ancode); err != nil {
		return nil, err
	}

	user := p.actingUser(ctx)
	claimed, err := p.dbClient.MarkExamTimeChangeUndone(ctx, change.ID, user)
	if err != nil {
		return nil, err
	}
	if claimed == nil {
		return nil, apierr.Newf(apierr.CodeInvalidInput, "Diese Änderung an %s ist gerade schon rückgängig gemacht worden. Bitte die Seite neu laden.", names.name(change.Ancode))
	}
	after, err := p.restoreExamTime(ctx, change.Ancode, current, change.OldStarttime, change.OldLocked)
	if err != nil {
		if clearErr := p.dbClient.ClearExamTimeChangeUndone(ctx, change.ID); clearErr != nil {
			log.Error().Err(clearErr).Int64("id", change.ID).Msg("undo failed and its mark could not be released")
		}
		return nil, wrapGerman(err, "Die Änderung an %s ließ sich nicht rückgängig machen", names.name(change.Ancode))
	}
	undo := p.recordExamTimeChange(ctx, opUndo, change.Ancode, current, after, &change.ID)
	if undo == nil {
		// Recording failed (logged); still report what happened.
		return examTimeChangeModel(claimed, after, names), nil
	}
	return examTimeChangeModel(undo, after, names), nil
}

// restoreExamTime writes the plan entry of an exam back to an old state: the old time
// with exactly the old lock, or no time at all. It returns the entry now in place.
func (p *Plexams) restoreExamTime(ctx context.Context, ancode int, current *model.PlanEntry, start *time.Time, locked bool) (*model.PlanEntry, error) {
	if start == nil {
		if current != nil {
			if err := p.dbClient.RemovePlanEntry(ctx, ancode); err != nil {
				return nil, err
			}
		}
		p.syncFollowers(ctx)
		if current != nil && current.Locked {
			if err := p.syncLinkedPreplanExam(ctx, ancode, nil, false); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	t := *start
	entry := &model.PlanEntry{Ancode: ancode, Starttime: &t, Locked: locked}
	if current != nil && current.Starttime != nil {
		if current.Starttime.Equal(t) {
			entry.PhaseFixed = current.PhaseFixed
		} else if _, err := p.dbClient.DeleteGeneratedPrePlannedRoomsForExam(ctx, ancode); err != nil {
			log.Error().Err(err).Int("ancode", ancode).Msg("cannot remove the room proposal of a moved exam")
		}
	}
	if _, err := p.dbClient.AddExamToSlot(ctx, entry); err != nil {
		return nil, err
	}
	p.syncFollowers(ctx)
	if locked || (current != nil && current.Locked) {
		if err := p.syncLinkedPreplanExam(ctx, ancode, &t, locked); err != nil {
			return nil, err
		}
	}
	return entry, nil
}
