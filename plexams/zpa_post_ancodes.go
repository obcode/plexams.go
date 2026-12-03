package plexams

import (
	"fmt"
	"sort"

	set "github.com/deckarep/golang-set/v2"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

// zpaAncodeMap maps (program of the Sammelliste, Primuss ancode) to the ZPA exam
// the registrations belong to, as the planner has connected them: the ZPA's own
// links merged with the manual ones (added, or switched off with 0) — exactly
// what GetZPAExams returns in PrimussAncodes.
//
// A Primuss exam connected to several ZPA exams goes to the one we plan; if that
// is still ambiguous, to the smallest ancode (the connected view warns about
// such shared links).
func zpaAncodeMap(exams []*model.ZPAExam, toPlan map[int]bool) map[programmAndAncode]int {
	candidates := make(map[programmAndAncode][]int)
	for _, exam := range exams {
		for _, pa := range exam.PrimussAncodes {
			if pa.Ancode <= 0 {
				continue
			}
			key := programmAndAncode{pa.Program, pa.Ancode}
			candidates[key] = append(candidates[key], exam.AnCode)
		}
	}

	m := make(map[programmAndAncode]int, len(candidates))
	for key, ancodes := range candidates {
		sort.Ints(ancodes)
		chosen := ancodes[0]
		for _, a := range ancodes {
			if toPlan[a] {
				chosen = a
				break
			}
		}
		if len(ancodes) > 1 {
			log.Warn().Str("program", key.Program).Int("primussAncode", key.Ancode).
				Ints("zpaAncodes", ancodes).Int("chosen", chosen).
				Msg("primuss exam connected to several ZPA exams")
		}
		m[key] = chosen
	}
	return m
}

// ancodeMove counts the registrations of one Primuss exam sent to a ZPA exam
// with a different number.
type ancodeMove struct {
	program       string
	primussAncode int
	zpaAncode     int
	count         int
}

func (m ancodeMove) String() string {
	return fmt.Sprintf("%s/%d → %d: %d Anmeldungen", m.program, m.primussAncode, m.zpaAncode, m.count)
}

// sortedMoves returns the moves ordered by program and Primuss ancode.
func sortedMoves(moves map[programmAndAncode]*ancodeMove) []*ancodeMove {
	out := make([]*ancodeMove, 0, len(moves))
	for _, m := range moves {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].program != out[j].program {
			return out[i].program < out[j].program
		}
		return out[i].primussAncode < out[j].primussAncode
	})
	return out
}

// regRouter sends each registration to the ZPA exam its Primuss exam is
// connected to and records what that changed.
type regRouter struct {
	ancodes      map[programmAndAncode]int
	moves        map[programmAndAncode]*ancodeMove
	notConnected []*model.RegWithError
	// staleAncodes are Primuss numbers whose old applications in the ZPA must be
	// deleted although nothing is sent to them now (e.g. 362 after its
	// registrations moved to 434)
	staleAncodes set.Set[int]
}

func newRegRouter(ancodes map[programmAndAncode]int) *regRouter {
	return &regRouter{
		ancodes:      ancodes,
		moves:        make(map[programmAndAncode]*ancodeMove),
		notConnected: make([]*model.RegWithError, 0),
		staleAncodes: set.NewSet[int](),
	}
}

// route sets reg.AnCode (the Primuss ancode on entry) to the connected ZPA
// ancode. It returns false for a registration without a connected ZPA exam,
// which is then recorded as not sent instead.
func (r *regRouter) route(listProgram string, reg *model.ZPAStudentReg) bool {
	primussAncode := reg.AnCode
	key := programmAndAncode{listProgram, primussAncode}
	zpaAncode, ok := r.ancodes[key]
	if !ok {
		r.staleAncodes.Add(primussAncode)
		r.notConnected = append(r.notConnected, &model.RegWithError{
			Registration: reg,
			Error:        &model.ZPAStudentRegError{NotConnected: true, ListProgram: listProgram},
		})
		return false
	}
	if zpaAncode != primussAncode {
		r.staleAncodes.Add(primussAncode)
		mv, ok := r.moves[key]
		if !ok {
			mv = &ancodeMove{program: listProgram, primussAncode: primussAncode, zpaAncode: zpaAncode}
			r.moves[key] = mv
		}
		mv.count++
		reg.AnCode = zpaAncode
	}
	return true
}
