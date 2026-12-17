package plexams

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
)

// A follower is an exam with the constraint sameTimeAndRoomAs = host. It is never
// scheduled or seated by itself: its plan entry mirrors the host's and its planned
// rooms are copies of the host's rooms without students. The case it exists for: a
// second ZPA exam of the same module (reversed examiner order) that was forgotten, has
// no Primuss registrations and is written together with the first one.

// followedHost returns the host ancode of a follower, or false.
func followedHost(c *model.Constraints) (int, bool) {
	if c == nil || c.NotPlannedByMe || c.SameTimeAndRoomAs == nil {
		return 0, false
	}
	return *c.SameTimeAndRoomAs, true
}

// regMtknrs returns the Mtknrs registered in the given Primuss sections.
func regMtknrs(primussExams []*model.EnhancedPrimussExam) map[string]bool {
	m := make(map[string]bool)
	for _, pe := range primussExams {
		if pe == nil {
			continue
		}
		for _, r := range pe.StudentRegs {
			m[r.Mtknr] = true
		}
	}
	return m
}

// splitFollowerRegs splits a follower's registrations into students who are registered at
// its host as well -- they write with the host, in the same rooms at the same time, and
// have their seat there -- and students registered only at the follower, who get no seat
// (a follower is never seated by itself). Both sorted.
func splitFollowerRegs(follower, host []*model.EnhancedPrimussExam) (atHost, own []string) {
	hostRegs := regMtknrs(host)
	for m := range regMtknrs(follower) {
		if hostRegs[m] {
			atHost = append(atHost, m)
		} else {
			own = append(own, m)
		}
	}
	sort.Strings(atHost)
	sort.Strings(own)
	return atHost, own
}

// followersByHost maps each host ancode to its followers, sorted.
func followersByHost(constraints map[int]*model.Constraints) map[int][]int {
	byHost := make(map[int][]int)
	for ancode, c := range constraints {
		if host, ok := followedHost(c); ok {
			byHost[host] = append(byHost[host], ancode)
		}
	}
	for _, fs := range byHost {
		sort.Ints(fs)
	}
	return byHost
}

// checkFollowerConstraint validates sameTimeAndRoomAs = host on exam ancode against the
// constraints of all other exams. The rules keep the relation one level deep: no
// chains, no exam that is followed and follows at the same time.
func (p *Plexams) checkFollowerConstraint(ctx context.Context, ancode, host int) error {
	if host == ancode {
		return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d kann nicht sich selbst folgen. Bitte die Prüfung wählen, mit der sie zusammen geschrieben wird.", ancode)
	}
	if exam, err := p.AssembledExam(ctx, host); err != nil || exam == nil {
		return apierr.Newf(apierr.CodeNotFound, "Ancode %d ist keine aufbereitete Prüfung. Termin und Raum lassen sich nur von einer Prüfung übernehmen, die wir selbst planen.", host)
	}
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return err
	}
	hostConstraints := constraints[host]
	if hostConstraints != nil && hostConstraints.NotPlannedByMe {
		return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d plant eine andere Fakultät. Termin und Raum lassen sich nur von einer Prüfung übernehmen, die wir selbst planen.", host)
	}
	if hostOfHost, ok := followedHost(hostConstraints); ok {
		return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d übernimmt selbst Termin und Raum von Ancode %d. Bitte direkt Ancode %d wählen.", host, hostOfHost, hostOfHost)
	}
	if followers := followersByHost(constraints)[ancode]; len(followers) > 0 {
		names := p.newExamNamer(ctx, nil)
		return apierr.Newf(apierr.CodeInvalidInput, "Diese Prüfung ist Vorlage für %s, die Termin und Raum von ihr übernimmt. Eine Prüfung kann nicht zugleich Vorlage sein und einer anderen folgen.", names.list(followers))
	}
	return nil
}

// syncFollowerPlanEntries copies each host's plan entry onto its followers: same start
// time, same lock and phase-fix flags; no entry when the host has none. Called after
// every operation that changes plan entries of our own exams. Removing a follower's
// entry also removes its planned rooms (planned_room cascades on plan_entry).
func (p *Plexams) syncFollowerPlanEntries(ctx context.Context) error {
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return err
	}
	byHost := followersByHost(constraints)
	if len(byHost) == 0 {
		return nil
	}
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return err
	}
	entryByAncode := make(map[int]*model.PlanEntry, len(entries))
	for _, e := range entries {
		entryByAncode[e.Ancode] = e
	}
	for host, followers := range byHost {
		hostEntry := entryByAncode[host]
		for _, f := range followers {
			current := entryByAncode[f]
			if hostEntry == nil || hostEntry.Starttime == nil {
				if current != nil {
					if err := p.dbClient.RemovePlanEntry(ctx, f); err != nil {
						return err
					}
				}
				continue
			}
			if current != nil && current.Starttime != nil && current.Starttime.Equal(*hostEntry.Starttime) &&
				current.Locked == hostEntry.Locked && current.PhaseFixed == hostEntry.PhaseFixed && !current.External {
				continue
			}
			start := *hostEntry.Starttime
			if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{
				Starttime:  &start,
				Ancode:     f,
				Locked:     hostEntry.Locked,
				PhaseFixed: hostEntry.PhaseFixed,
			}); err != nil {
				return err
			}
			log.Debug().Int("ancode", f).Int("host", host).Time("starttime", start).
				Msg("follower takes over the time of its host")
		}
	}
	return nil
}

// syncFollowers runs syncFollowerPlanEntries after a successful plan change and only
// logs a failure: the plan change itself has happened, and ValidateConstraints reports
// a follower that is out of step.
func (p *Plexams) syncFollowers(ctx context.Context) {
	if err := p.syncFollowerPlanEntries(ctx); err != nil {
		log.Error().Err(err).Msg("cannot copy the time of followed exams onto their followers")
	}
}

// followerRooms copies a host's planned rooms for a follower: same room names and
// reserve flag, no students, the follower's own duration. A room in which an NTA
// student of the host sits alone belongs to that student and is not copied. A room
// name is taken once: the host has a row per duration when NTA students with extended
// time share an ordinary room.
func followerRooms(hostRooms []*model.PlannedRoom, followerAncode, duration int) []*model.PlannedRoom {
	seen := make(map[string]bool)
	rooms := make([]*model.PlannedRoom, 0, len(hostRooms))
	for _, r := range hostRooms {
		if r.HandicapRoomAlone || seen[r.RoomName] {
			continue
		}
		seen[r.RoomName] = true
		rooms = append(rooms, &model.PlannedRoom{
			Starttime:      r.Starttime,
			RoomName:       r.RoomName,
			Ancode:         followerAncode,
			Duration:       duration,
			Reserve:        r.Reserve,
			StudentsInRoom: []string{},
		})
	}
	return rooms
}

// withFollowerRooms appends the copied rooms of every follower to a freshly generated
// room plan, so that followers are written in the same ReplacePlannedRooms call as
// their hosts. It syncs the plan entries first: planned_room has a foreign key onto
// plan_entry, and a follower without the host's time must not get rooms.
func (p *Plexams) withFollowerRooms(ctx context.Context, plannedRooms []*model.PlannedRoom) ([]*model.PlannedRoom, error) {
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	byHost := followersByHost(constraints)
	if len(byHost) == 0 {
		return plannedRooms, nil
	}
	if err := p.syncFollowerPlanEntries(ctx); err != nil {
		return nil, err
	}
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return nil, err
	}
	durByAncode := make(map[int]int, len(assembled))
	for _, e := range assembled {
		durByAncode[e.Ancode] = e.MaxDuration
	}
	roomsByHost := make(map[int][]*model.PlannedRoom)
	for _, r := range plannedRooms {
		if _, ok := byHost[r.Ancode]; ok {
			roomsByHost[r.Ancode] = append(roomsByHost[r.Ancode], r)
		}
	}
	hosts := make([]int, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	sort.Ints(hosts)
	for _, host := range hosts {
		for _, f := range byHost[host] {
			plannedRooms = append(plannedRooms, followerRooms(roomsByHost[host], f, durByAncode[f])...)
		}
	}
	return plannedRooms, nil
}

// refuseFollower rejects a change by hand to the time of a follower: its time is its
// host's.
func (p *Plexams) refuseFollower(ctx context.Context, ancode int) error {
	c, err := p.dbClient.GetConstraintsForAncode(ctx, ancode)
	if err != nil {
		return err
	}
	if host, ok := followedHost(c); ok {
		return apierr.Newf(apierr.CodeInvalidInput, "Ancode %d übernimmt Termin und Raum von Ancode %d. Bitte Ancode %d verschieben oder fixieren; diese Prüfung zieht mit.", ancode, host, host)
	}
	return nil
}

// validateFollowers checks that every follower sits where its host sits: same time,
// same ordinary rooms, and no registrations of its own (they would get no seat). A
// student registered at both writes with the host and is only reported as info.
func (p *Plexams) validateFollowers(ctx context.Context, v *validation, constraints map[int]*model.Constraints, names examNamer) error {
	byHost := followersByHost(constraints)
	if len(byHost) == 0 {
		return nil
	}
	v.step("prüfe die Prüfungen mit „gleicher Termin und Raum wie“")
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return err
	}
	entryByAncode := make(map[int]*model.PlanEntry, len(entries))
	for _, e := range entries {
		entryByAncode[e.Ancode] = e
	}
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return err
	}
	primussByAncode := make(map[int][]*model.EnhancedPrimussExam, len(assembled))
	for _, e := range assembled {
		primussByAncode[e.Ancode] = e.PrimussExams
	}
	startOf := func(a int) *time.Time {
		if e := entryByAncode[a]; e != nil {
			return e.Starttime
		}
		return nil
	}

	hosts := make([]int, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	sort.Ints(hosts)
	for _, host := range hosts {
		hostStart := startOf(host)
		hostRooms, err := p.dbClient.PlannedRoomsForAncode(ctx, host)
		if err != nil {
			return err
		}
		wantRooms := roomNameSet(followerRooms(hostRooms, 0, 0))
		for _, f := range byHost[host] {
			r := ref{Ancode: ptr(f), RelatedAncodes: []int{host}, Starttime: hostStart}
			atHost, own := splitFollowerRegs(primussByAncode[f], primussByAncode[host])
			if len(own) > 0 {
				v.errorf(r.hint("Die Vorgabe „gleicher Termin und Raum wie“ ist für Prüfungen gedacht, deren Studierende alle bei der anderen Prüfung angemeldet sind (oder die gar keine Anmeldungen hat). Entweder die Vorgabe entfernen und die Prüfung normal planen, oder die Anmeldungen der anderen Prüfung zuordnen."),
					"%s übernimmt Termin und Raum von %s, hat aber %d Anmeldungen, die bei %s fehlen. Diese Studierenden bekommen keinen Platz.",
					names.name(f), names.name(host), len(own), names.name(host))
			}
			if len(atHost) > 0 {
				v.infof(r, "%d Studierende sind für %s und %s angemeldet. Sie schreiben einmal, zusammen mit %s, und haben dort ihren Platz.",
					len(atHost), names.name(host), names.name(f), names.name(host))
			}
			if c := constraints[f]; c != nil && (len(c.SameSlot) > 0 || c.FixedDay != nil || c.FixedTime != nil ||
				len(c.ExcludeDays) > 0 || len(c.PossibleDays) > 0) {
				v.warnf(r.hint("Unter „Prüfungen auswählen & Vorgaben“ die Zeitvorgaben dieser Prüfung entfernen oder an die andere Prüfung hängen."),
					"%s übernimmt den Termin von %s; ihre eigenen Zeitvorgaben (fester Termin, Tage, zur selben Zeit wie) werden ignoriert.",
					names.name(f), names.name(host))
			}
			fStart := startOf(f)
			switch {
			case hostStart == nil && fStart != nil:
				v.errorf(r.hint("Die andere Prüfung einplanen oder den Terminplan neu generieren; der Termin wird dann übernommen."),
					"%s hat einen Termin (%s), %s aber nicht.", names.name(f), slotLabelDE(*fStart), names.name(host))
				continue
			case hostStart == nil:
				continue
			case fStart == nil || !fStart.Equal(*hostStart):
				v.errorf(r.hint("Den Terminplan neu generieren oder die andere Prüfung einmal verschieben; der Termin wird dann übernommen."),
					"%s soll zur selben Zeit wie %s am %s stattfinden, hat aber einen anderen oder keinen Termin.",
					names.name(f), names.name(host), slotLabelDE(*hostStart))
				continue
			}
			if len(wantRooms) == 0 {
				continue // the host has no rooms yet: nothing to compare
			}
			fRooms, err := p.dbClient.PlannedRoomsForAncode(ctx, f)
			if err != nil {
				return err
			}
			got := roomNameSet(fRooms)
			if !sameStringSet(got, wantRooms) {
				v.errorf(r.hint("Den Raumplan neu generieren; die Räume werden dann übernommen."),
					"%s soll in denselben Räumen wie %s stattfinden (%s), ist aber in %s eingeplant.",
					names.name(f), names.name(host), joinSorted(wantRooms), orNone(joinSorted(got)))
			}
		}
	}
	return nil
}

func roomNameSet(rooms []*model.PlannedRoom) map[string]bool {
	s := make(map[string]bool, len(rooms))
	for _, r := range rooms {
		s[r.RoomName] = true
	}
	return s
}

func sameStringSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func joinSorted(s map[string]bool) string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "keinem Raum"
	}
	return s
}
