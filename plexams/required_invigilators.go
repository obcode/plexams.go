package plexams

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/examplan"
	"github.com/obcode/plexams.go/plexams/invigplan"
)

// An exam can require certain people as invigilators (Constraints.RequiredInvigilators),
// e.g. a professor of the same field for a lecturer's exam. Any room of the exam will do.
// Nothing is stored per room: the schedule generator keeps the exam away from times at
// which they cannot, and every run of the invigilation generator picks the rooms anew, so
// the requirement follows the exam when its time or rooms change.

// requiredInvigilators returns the required people per ancode. A follower
// (sameTimeAndRoomAs) and an exam another faculty plans require nobody.
func requiredInvigilators(constraints map[int]*model.Constraints) map[int][]int {
	required := make(map[int][]int)
	for ancode, c := range constraints {
		if c == nil || c.NotPlannedByMe || len(c.RequiredInvigilators) == 0 {
			continue
		}
		if _, ok := followedHost(c); ok {
			continue
		}
		required[ancode] = c.RequiredInvigilators
	}
	return required
}

// checkRequiredInvigilators validates the people required for exam ancode and returns
// them without duplicates, sorted.
func (p *Plexams) checkRequiredInvigilators(ctx context.Context, ancode int, ids []int, constraints *model.Constraints) ([]int, error) {
	if host, ok := followedHost(constraints); ok {
		return nil, apierr.Newf(apierr.CodeInvalidInput, "Diese Prüfung übernimmt Termin und Raum von Ancode %d. Bitte die festen Aufsichten dort eintragen.", host)
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	invigilators, err := p.InvigilatorsWithReq(ctx)
	if err != nil {
		return nil, err
	}
	pool := make(map[int]bool, len(invigilators))
	for _, inv := range invigilators {
		pool[inv.Teacher.ID] = true
	}
	name := p.teacherNames(ctx)
	mainExamer := 0
	if exam, err := p.ExamByAncode(ctx, ancode); err == nil && exam != nil {
		mainExamer = exam.MainExamerID
	}
	for _, id := range ids {
		if id == mainExamer {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "%s ist für diese Prüfung selbst verantwortlich und kann hier keine feste Aufsicht sein. Wähle eine andere Person.", name(id))
		}
		if !pool[id] {
			return nil, apierr.Newf(apierr.CodeInvalidInput, "%s macht in diesem Semester keine Aufsichten und kann keine feste Aufsicht sein. Wähle eine andere Person oder ändere das unter „Aufsichts-Vorgaben“.", name(id))
		}
	}
	return ids, nil
}

// ---- schedule -----------------------------------------------------------------

// examPresence is an exam a person has to be at: as its main examiner or because it
// requires them as invigilator.
type examPresence struct {
	ancode   int
	own      bool
	duration int // minutes
}

// requiredRules is what the required invigilators mean for the exam schedule.
type requiredRules struct {
	byAncode     map[int][]int
	duration     map[int]int // of the requiring exams
	availability map[int]*invigplan.Invigilator
	presences    map[int][]examPresence // required person -> their exams, sorted by ancode
	name         func(int) string
}

func examMinutes(e *model.AssembledExam) int {
	if e.ZpaExam != nil && e.ZpaExam.Duration > 0 {
		return e.ZpaExam.Duration
	}
	return e.MaxDuration
}

func (p *Plexams) requiredInvigilatorRules(ctx context.Context, constraints map[int]*model.Constraints, assembled []*model.AssembledExam) (*requiredRules, error) {
	r := &requiredRules{
		byAncode:     requiredInvigilators(constraints),
		duration:     make(map[int]int),
		availability: make(map[int]*invigplan.Invigilator),
		presences:    make(map[int][]examPresence),
	}
	if len(r.byAncode) == 0 {
		return r, nil
	}
	r.name = p.teacherNames(ctx)

	people := make(map[int]bool)
	for _, ids := range r.byAncode {
		for _, id := range ids {
			people[id] = true
		}
	}
	invigilators, err := p.InvigilatorsWithReq(ctx)
	if err != nil {
		return nil, err
	}
	for _, inv := range invigilators {
		if !people[inv.Teacher.ID] {
			continue
		}
		gi := &invigplan.Invigilator{ID: inv.Teacher.ID, ExcludedDays: make(map[int]bool)}
		if inv.Requirements != nil {
			p.applyAvailability(gi, inv.Requirements)
		}
		r.availability[gi.ID] = gi
	}

	for _, e := range assembled {
		if e.ZpaExam != nil && people[e.ZpaExam.MainExamerID] {
			// MaxDuration: the examiner stays until the last NTA student is done
			id := e.ZpaExam.MainExamerID
			r.presences[id] = append(r.presences[id], examPresence{ancode: e.Ancode, own: true, duration: max(e.MaxDuration, examMinutes(e))})
		}
		for _, id := range r.byAncode[e.Ancode] {
			r.duration[e.Ancode] = examMinutes(e)
			r.presences[id] = append(r.presences[id], examPresence{ancode: e.Ancode, duration: examMinutes(e)})
		}
	}
	for _, ps := range r.presences {
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].ancode < ps[j].ancode })
	}
	return r, nil
}

// available reports whether the person may invigilate exam ancode at start. Someone who
// does no invigilations at all is not judged here; the validation reports them.
func (r *requiredRules) available(id, ancode int, start time.Time) bool {
	in := r.availability[id]
	if in == nil {
		return true
	}
	pos := invigplan.Position{Start: start, Block: r.duration[ancode]}
	return in.Available(pos) && in.AllowsTime(pos)
}

// restrict removes the slots at which a required invigilator is not available from every
// movable unit. It returns the reason for each exam left without any slot by this.
func (r *requiredRules) restrict(units []examplan.Unit, slots []examplan.Slot) map[int]string {
	reasons := make(map[int]string)
	for u := range units {
		if units[u].Fixed {
			continue
		}
		people := make([]string, 0)
		for _, a := range units[u].Ancodes {
			for _, id := range r.byAncode[a] {
				people = append(people, r.name(id))
			}
		}
		if len(people) == 0 {
			continue
		}
		base := units[u].Allowed
		if len(base) == 0 { // empty means "all slots"
			for i := range slots {
				if !slots[i].Anchor {
					base = append(base, i)
				}
			}
		}
		hadSlots := false
		allowed := make([]int, 0, len(base))
		for _, idx := range base {
			if idx < 0 || idx >= len(slots) {
				continue
			}
			hadSlots = true
			ok := true
			for _, a := range units[u].Ancodes {
				for _, id := range r.byAncode[a] {
					ok = ok && r.available(id, a, slots[idx].Start)
				}
			}
			if ok {
				allowed = append(allowed, idx)
			}
		}
		if len(allowed) == 0 {
			allowed = []int{-1} // unplaceable
			if hadSlots {
				for _, a := range units[u].Ancodes {
					reasons[a] = fmt.Sprintf("keine passende Zeit: die feste Aufsicht (%s) kann zu keiner der erlaubten Zeiten", strings.Join(people, ", "))
				}
			}
		}
		units[u].Allowed = allowed
	}
	return reasons
}

// separations returns the unit pairs that must not overlap because a required
// invigilator is needed at both, and raises their minimum distance in hardSep. Two own
// exams of the person are not our concern, neither are pairs declared shareable.
func (r *requiredRules) separations(units []examplan.Unit, unitOf map[int]int, canShare map[[2]int]bool, lag int, hardSep map[[2]int]int) [][2]int {
	pairs := make([][2]int, 0)
	seen := make(map[[2]int]bool)
	people := make([]int, 0, len(r.presences))
	for id := range r.presences {
		people = append(people, id)
	}
	sort.Ints(people)
	for _, id := range people {
		ps := r.presences[id]
		for i := range ps {
			for j := i + 1; j < len(ps); j++ {
				if ps[i].own && ps[j].own {
					continue
				}
				a, okA := unitOf[ps[i].ancode]
				b, okB := unitOf[ps[j].ancode]
				if !okA || !okB || a == b || (units[a].Fixed && units[b].Fixed) {
					continue
				}
				up := [2]int{min(a, b), max(a, b)}
				if canShare[up] {
					continue
				}
				hardSep[[2]int{a, b}] = max(hardSep[[2]int{a, b}], ps[i].duration+lag)
				hardSep[[2]int{b, a}] = max(hardSep[[2]int{b, a}], ps[j].duration+lag)
				if !seen[up] {
					seen[up] = true
					pairs = append(pairs, up)
				}
			}
		}
	}
	return pairs
}

// validateRequiredInvigilators checks the planned times: every required invigilator does
// invigilations, is available and is not needed at another exam at the same time.
func (p *Plexams) validateRequiredInvigilators(ctx context.Context, v *validation, constraints map[int]*model.Constraints, names examNamer) error {
	if len(requiredInvigilators(constraints)) == 0 {
		return nil
	}
	v.step("prüfe die festen Aufsichten")
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return err
	}
	r, err := p.requiredInvigilatorRules(ctx, constraints, assembled)
	if err != nil {
		return err
	}
	entries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return err
	}
	startOf := make(map[int]time.Time, len(entries))
	for _, e := range entries {
		if e.Starttime != nil {
			startOf[e.Ancode] = *e.Starttime
		}
	}
	plannedRooms, err := p.dbClient.PlannedRooms(ctx)
	if err != nil {
		return err
	}
	rooms := make(map[int]map[string]bool)
	for _, room := range plannedRooms {
		if rooms[room.Ancode] == nil {
			rooms[room.Ancode] = make(map[string]bool)
		}
		rooms[room.Ancode][room.RoomName] = true
	}
	shareRoom := func(a, b int) bool {
		for room := range rooms[a] {
			if rooms[b][room] {
				return true
			}
		}
		return false
	}
	const hint = "Die Prüfung verschieben oder unter „Prüfungen auswählen & Vorgaben“ eine andere feste Aufsicht wählen."

	ancodes := make([]int, 0, len(r.byAncode))
	for a := range r.byAncode {
		ancodes = append(ancodes, a)
	}
	sort.Ints(ancodes)
	for _, a := range ancodes {
		start, planned := startOf[a]
		for _, id := range r.byAncode[a] {
			rf := ref{Ancode: ptr(a), InvigilatorID: ptr(id)}
			if r.availability[id] == nil {
				v.errorf(rf.hint("Unter „Prüfungen auswählen & Vorgaben“ eine andere feste Aufsicht wählen; bis dahin bricht „Aufsichten einteilen“ ab."),
					"%s ist feste Aufsicht bei %s, macht in diesem Semester aber keine Aufsichten.", r.name(id), names.name(a))
				continue
			}
			if !planned {
				continue
			}
			rf.Starttime = &start
			if !r.available(id, a, start) {
				v.errorf(rf.hint(hint), "%s ist feste Aufsicht bei %s, hat den Termin am %s aber gesperrt.",
					r.name(id), names.name(a), slotLabelDE(start))
			}
			end := start.Add(time.Duration(r.duration[a]) * time.Minute)
			for _, other := range r.presences[id] {
				if other.ancode == a || (!other.own && other.ancode < a) {
					continue // itself, or reported from the other exam
				}
				otherStart, ok := startOf[other.ancode]
				if !ok || !otherStart.Before(end) || !start.Before(otherStart.Add(time.Duration(other.duration)*time.Minute)) {
					continue
				}
				rf := rf
				rf.RelatedAncodes = []int{other.ancode}
				if other.own {
					v.errorf(rf.hint(hint), "%s ist feste Aufsicht bei %s am %s, hat zu dieser Zeit aber eine eigene Prüfung: %s.",
						r.name(id), names.name(a), slotLabelDE(start), names.name(other.ancode))
					continue
				}
				if otherStart.Equal(start) && shareRoom(a, other.ancode) {
					continue // one duty for both
				}
				v.errorf(rf.hint(hint), "%s ist feste Aufsicht bei zwei Prüfungen, die sich am %s überschneiden: %s und %s. Das geht nur in einem gemeinsamen Raum.",
					r.name(id), slotLabelDE(start), names.name(a), names.name(other.ancode))
			}
		}
	}
	return nil
}

// ---- invigilations ------------------------------------------------------------

// requiredAssignment puts a required invigilator into a room.
type requiredAssignment struct {
	start         time.Time
	room          string
	invigilatorID int
}

// roomMatch asks for one room out of an ordered list of candidates.
type roomMatch struct {
	id    int
	rooms []string // best first
}

// matchRooms gives every person a room of their own, preferring the front of each list
// (augmenting paths). The second result lists the people left without a room.
func matchRooms(wishes []roomMatch) (map[int]string, []int) {
	takenBy := make(map[string]int) // room -> index into wishes
	var try func(i int, seen map[string]bool) bool
	try = func(i int, seen map[string]bool) bool {
		for _, room := range wishes[i].rooms {
			if seen[room] {
				continue
			}
			seen[room] = true
			if j, taken := takenBy[room]; !taken || try(j, seen) {
				takenBy[room] = i
				return true
			}
		}
		return false
	}
	var without []int
	for i := range wishes {
		if !try(i, make(map[string]bool)) {
			without = append(without, wishes[i].id)
		}
	}
	rooms := make(map[int]string, len(takenBy))
	for room, i := range takenBy {
		rooms[wishes[i].id] = room
	}
	return rooms, without
}

// candidateRooms lists the rooms all given exams share, the best place for a required
// invigilator first: no NTA room, many students of these exams, then by name.
func candidateRooms(roomsByAncode map[int][]*model.PlannedRoom, ancodes []int) []string {
	type info struct {
		exams    map[int]bool
		nta      bool
		students int
	}
	infos := make(map[string]*info)
	for _, a := range ancodes {
		for _, r := range roomsByAncode[a] {
			i := infos[r.RoomName]
			if i == nil {
				i = &info{exams: make(map[int]bool)}
				infos[r.RoomName] = i
			}
			i.exams[a] = true
			i.nta = i.nta || r.Handicap || r.HandicapRoomAlone || r.NtaMtknr != nil
			i.students += len(r.StudentsInRoom)
		}
	}
	rooms := make([]string, 0, len(infos))
	for name, i := range infos {
		if len(i.exams) == len(ancodes) {
			rooms = append(rooms, name)
		}
	}
	sort.Slice(rooms, func(a, b int) bool {
		x, y := infos[rooms[a]], infos[rooms[b]]
		if x.nta != y.nta {
			return !x.nta
		}
		if x.students != y.students {
			return x.students > y.students
		}
		return rooms[a] < rooms[b]
	})
	return rooms
}

// requiredRoomAssignments picks a room for every required invigilator of every exam that
// has rooms. Pre-planned rooms and rooms with a self-invigilation are left alone; someone
// already pre-planned in one of the exam's rooms needs nothing more. All requirements that
// cannot be met are reported together in one error.
func (p *Plexams) requiredRoomAssignments(
	ctx context.Context, prePlanned []*model.PrePlannedInvigilation, selfInvigilations []*model.Invigilation, inPool map[int]bool,
) ([]requiredAssignment, error) {
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	byAncode := requiredInvigilators(constraints)
	if len(byAncode) == 0 {
		return nil, nil
	}
	plannedRooms, err := p.dbClient.PlannedRooms(ctx)
	if err != nil {
		return nil, err
	}
	name := p.teacherNames(ctx)
	names := p.newExamNamer(ctx, nil)

	roomsByAncode := make(map[int][]*model.PlannedRoom)
	examsAt := make(map[int64][]int)
	startAt := make(map[int64]time.Time)
	for _, r := range plannedRooms {
		if len(byAncode[r.Ancode]) == 0 || r.Starttime == nil {
			continue
		}
		if roomsByAncode[r.Ancode] == nil {
			key := r.Starttime.Unix()
			examsAt[key] = append(examsAt[key], r.Ancode)
			startAt[key] = *r.Starttime
		}
		roomsByAncode[r.Ancode] = append(roomsByAncode[r.Ancode], r)
	}

	type place struct {
		start int64
		room  string
	}
	blocked := make(map[place]bool)
	for _, si := range selfInvigilations {
		if si.Starttime != nil && si.RoomName != nil {
			blocked[place{si.Starttime.Unix(), *si.RoomName}] = true
		}
	}
	type duty struct {
		start int64
		id    int
	}
	prePlannedAt := make(map[duty]*model.PrePlannedInvigilation)
	for _, pp := range prePlanned {
		if pp.Starttime == nil {
			continue
		}
		prePlannedAt[duty{pp.Starttime.Unix(), pp.InvigilatorID}] = pp
		if pp.RoomName != nil {
			blocked[place{pp.Starttime.Unix(), *pp.RoomName}] = true
		}
	}

	keys := make([]int64, 0, len(examsAt))
	for k := range examsAt {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var assignments []requiredAssignment
	var problems []string
	for _, key := range keys {
		when := slotLabelDE(startAt[key])
		examsOf := make(map[int][]int) // person -> exams at this time
		people := make([]int, 0)
		sort.Ints(examsAt[key])
		for _, a := range examsAt[key] {
			for _, id := range byAncode[a] {
				if examsOf[id] == nil {
					people = append(people, id)
				}
				examsOf[id] = append(examsOf[id], a)
			}
		}
		sort.Ints(people)

		wishes := make([]roomMatch, 0, len(people))
		for _, id := range people {
			exams := names.list(examsOf[id])
			if !inPool[id] {
				problems = append(problems, fmt.Sprintf("%s ist feste Aufsicht bei %s, macht in diesem Semester aber keine Aufsichten.", name(id), exams))
				continue
			}
			rooms := candidateRooms(roomsByAncode, examsOf[id])
			if len(rooms) == 0 {
				problems = append(problems, fmt.Sprintf("%s ist am %s feste Aufsicht bei mehreren Prüfungen ohne gemeinsamen Raum: %s.", name(id), when, exams))
				continue
			}
			if pp := prePlannedAt[duty{key, id}]; pp != nil {
				if pp.RoomName == nil || !slices.Contains(rooms, *pp.RoomName) {
					problems = append(problems, fmt.Sprintf("%s ist feste Aufsicht bei %s, am %s aber für %s vorgeplant.", name(id), exams, when, invigilationPlaceDE(pp.RoomName)))
				}
				continue
			}
			free := make([]string, 0, len(rooms))
			for _, room := range rooms {
				if !blocked[place{key, room}] {
					free = append(free, room)
				}
			}
			wishes = append(wishes, roomMatch{id: id, rooms: free})
		}

		matched, without := matchRooms(wishes)
		for _, id := range without {
			problems = append(problems, fmt.Sprintf("Für %s als feste Aufsicht bei %s ist am %s kein Raum frei; alle Räume haben schon eine andere feste, vorgeplante oder Eigenaufsicht.", name(id), names.list(examsOf[id]), when))
		}
		for _, w := range wishes {
			if room, ok := matched[w.id]; ok {
				assignments = append(assignments, requiredAssignment{start: startAt[key], room: room, invigilatorID: w.id})
			}
		}
	}
	if len(problems) > 0 {
		return nil, errRequiredInvigilators(problems)
	}
	return assignments, nil
}

func errRequiredInvigilators(problems []string) error {
	return apierr.Newf(apierr.CodeInvalidInput,
		"Feste Aufsichten lassen sich nicht einteilen: %s Ändere die festen Aufsichten unter „Prüfungen auswählen & Vorgaben“ oder verschiebe die Prüfung.",
		strings.Join(problems, " "))
}

// checkRequiredFeasible fails if fixing the required invigilators breaks a hard rule
// (excluded day, own exam, too little time between two duties). Violations among the
// pre-planned and self-invigilations alone are not its business.
func checkRequiredFeasible(problem *invigplan.Problem) error {
	if len(problem.Required) == 0 {
		return nil
	}
	reg := invigplan.DefaultRegistry()
	withoutRequired := *problem
	withoutRequired.Fixed = make(map[int]int, len(problem.Fixed))
	people := make(map[int]bool)
	for posIdx, id := range problem.Fixed {
		if problem.Required[posIdx] {
			people[id] = true
			continue
		}
		withoutRequired.Fixed[posIdx] = id
	}
	known := make(map[string]bool)
	for _, viol := range reg.HardViolations(&withoutRequired, invigplan.NewPlan(&withoutRequired)) {
		known[viol.Message] = true
	}
	var problems []string
	for _, viol := range reg.HardViolations(problem, invigplan.NewPlan(problem)) {
		if people[viol.InvigilatorID] && !known[viol.Message] {
			problems = append(problems, viol.Message)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return errRequiredInvigilators(slices.Compact(problems))
}

// validateRequiredAssigned checks that every required invigilator is assigned to one of
// the rooms of the exam in the persisted plan.
func (p *Plexams) validateRequiredAssigned(ctx context.Context, v *validation, invigilations []*model.Invigilation, name func(int) string) error {
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return err
	}
	byAncode := requiredInvigilators(constraints)
	if len(byAncode) == 0 {
		return nil
	}
	plannedRooms, err := p.dbClient.PlannedRooms(ctx)
	if err != nil {
		return err
	}
	names := p.newExamNamer(ctx, nil)
	assigned := make(map[string]map[int]bool)
	for _, inv := range invigilations {
		if inv.Starttime == nil || inv.RoomName == nil {
			continue
		}
		key := positionKey(*inv.Starttime, false, *inv.RoomName)
		if assigned[key] == nil {
			assigned[key] = make(map[int]bool)
		}
		assigned[key][inv.InvigilatorID] = true
	}
	startOf := make(map[int]*time.Time)
	present := make(map[int]map[int]bool) // ancode -> people in its rooms
	for _, r := range plannedRooms {
		if len(byAncode[r.Ancode]) == 0 || r.Starttime == nil {
			continue
		}
		startOf[r.Ancode] = r.Starttime
		if present[r.Ancode] == nil {
			present[r.Ancode] = make(map[int]bool)
		}
		for id := range assigned[positionKey(*r.Starttime, false, r.RoomName)] {
			present[r.Ancode][id] = true
		}
	}
	ancodes := make([]int, 0, len(startOf))
	for a := range startOf {
		ancodes = append(ancodes, a)
	}
	sort.Ints(ancodes)
	for _, a := range ancodes {
		for _, id := range byAncode[a] {
			if present[a][id] {
				continue
			}
			v.errorf(ref{Ancode: ptr(a), InvigilatorID: ptr(id), Starttime: startOf[a]}.hint(
				"Unter „Aufsichten einteilen“ neu einteilen; feste Aufsichten werden dabei berücksichtigt."),
				"%s ist feste Aufsicht bei %s am %s, dort aber in keinem Raum eingeteilt.",
				name(id), names.name(a), slotLabelDE(*startOf[a]))
		}
	}
	return nil
}
