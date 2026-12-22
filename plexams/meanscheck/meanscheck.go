// Package meanscheck compares the aids (Hilfsmittel) an examer entered in the ZPA with
// the way we plan the exam: does the text speak of EXaHM, SEB/Moodle or a digital exam,
// and is the exam marked as EXaHM/SEB in its constraints or its pre-planned exam?
//
// The examers set their aids in the first weeks of the semester, long before the
// registrations arrive, so a mismatch found here is the earliest hint that an exam needs
// (or no longer needs) a computer room. Everything in this package is pure: it gets the
// exam's aids and our marking and returns what it found; loading and storing live in
// the plexams package.
package meanscheck

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Kind is what the aids say about the exam form, ordered from weak to specific.
type Kind int

const (
	// KindNone: nothing in the aids points to a computer.
	KindNone Kind = iota
	// KindComputer: a computer is used (own laptop, provided PC) but the aids do not say
	// it is a digital exam -- often a programming exam in a lab.
	KindComputer
	// KindDigital: a digital exam, but neither EXaHM nor SEB is named (or both are).
	KindDigital
	// KindSEB: SEB, Safe Exam Browser, HMEB or a Moodle exam.
	KindSEB
	// KindEXaHM: EXaHM.
	KindEXaHM
)

// String returns the GraphQL enum value of the kind.
func (k Kind) String() string {
	switch k {
	case KindComputer:
		return "COMPUTER"
	case KindDigital:
		return "DIGITAL"
	case KindSEB:
		return "SEB"
	case KindEXaHM:
		return "EXAHM"
	default:
		return "NONE"
	}
}

// Label is the German description used in the GUI and in mails.
func (k Kind) Label() string {
	switch k {
	case KindComputer:
		return "Prüfung am Computer"
	case KindDigital:
		return "digitale Prüfung"
	case KindSEB:
		return "SEB-Prüfung"
	case KindEXaHM:
		return "EXaHM-Prüfung"
	default:
		return "keine digitale Prüfung"
	}
}

// Mean is one entry of the ZPA's aid catalogue as the exam carries it.
type Mean struct {
	ShortName string
	Name      string
}

// Detection is what the aids of one exam say.
type Detection struct {
	Kind Kind
	// Hits are the phrases that matched, as written by the examer (deduplicated, in
	// order of appearance), e.g. "digitale Prüfung", "SafeExamBrowser".
	Hits []string
	// HasMeans is false when the examer entered nothing at all.
	HasMeans bool
}

type pattern struct {
	re   *regexp.Regexp
	kind Kind
}

// The free-text patterns. Case-insensitive; a match preceded in the same clause by
// "kein…", "ohne" or "nicht" does not count ("keine elektronischen Hilfsmittel").
// "Rechner" alone is not a pattern: it matches every "Taschenrechner".
var textPatterns = []pattern{
	{regexp.MustCompile(`(?i)e\s*-?\s*xa\s*-?\s*hm`), KindEXaHM},
	{regexp.MustCompile(`(?i)safe\s*-?\s*exam\s*-?\s*browser`), KindSEB},
	{regexp.MustCompile(`(?i)\b(seb|hmeb)\b`), KindSEB},
	{regexp.MustCompile(`(?i)moodle\w*`), KindSEB},
	{regexp.MustCompile(`(?i)\w*digital\w*`), KindDigital},
	{regexp.MustCompile(`(?i)\be-?prüfung\w*`), KindDigital},
	{regexp.MustCompile(`(?i)\w*(computer|laptop|notebook)\w*`), KindComputer},
	{regexp.MustCompile(`(?i)\bpcs?\b`), KindComputer},
}

var negation = regexp.MustCompile(`(?i)\b(kein\w*|ohne|nicht)\b`)

// clauseStart finds where the clause containing position i begins.
func clauseStart(s string, i int) int {
	j := strings.LastIndexAny(s[:i], ",.;:!?\n()")
	return j + 1
}

// scan adds the matches of the text patterns in s to found.
func scan(s string, found map[Kind][]string) {
	for _, pt := range textPatterns {
		for _, loc := range pt.re.FindAllStringIndex(s, -1) {
			if negation.MatchString(s[clauseStart(s, loc[0]):loc[0]]) {
				continue
			}
			found[pt.kind] = append(found[pt.kind], strings.TrimSpace(s[loc[0]:loc[1]]))
		}
	}
}

// Detect reads the catalogue entries and the free text of one exam's aids.
func Detect(means []Mean, extra string) Detection {
	d := Detection{HasMeans: len(means) > 0 || strings.TrimSpace(extra) != ""}
	found := make(map[Kind][]string)
	for _, m := range means {
		name := m.Name
		if name == "" {
			name = m.ShortName
		}
		// The catalogue names are fixed ZPA texts; the same patterns read them
		// ("digitale Prüfung", "bereitgestellter Computer", "Computer; alle eigenen …").
		// The hit is the whole catalogue name, not the matched word.
		sub := make(map[Kind][]string)
		scan(name, sub)
		for k := range sub {
			found[k] = append(found[k], name)
		}
	}
	scan(extra, found)

	switch {
	case len(found[KindEXaHM]) > 0 && len(found[KindSEB]) > 0:
		// Both named: we cannot tell which one, any digital marking fits.
		d.Kind = KindDigital
	case len(found[KindEXaHM]) > 0:
		d.Kind = KindEXaHM
	case len(found[KindSEB]) > 0:
		d.Kind = KindSEB
	case len(found[KindDigital]) > 0:
		d.Kind = KindDigital
	case len(found[KindComputer]) > 0:
		d.Kind = KindComputer
	}

	seen := make(map[string]bool)
	for _, k := range []Kind{KindEXaHM, KindSEB, KindDigital, KindComputer} {
		for _, h := range found[k] {
			key := strings.ToLower(h)
			if !seen[key] {
				seen[key] = true
				d.Hits = append(d.Hits, h)
			}
		}
	}
	return d
}

// Marking is how we plan the exam.
type Marking struct {
	// From the exam's constraints (room requirements).
	Exahm, Seb bool
	// PreplanKind is the kind of the pre-planned exam linked to the ancode ("EXaHM",
	// "SEB") or "" when none is linked. It only counts when the constraints set
	// neither flag: linking a pre-planned exam copies its kind into the constraints, so
	// a later change there is the newer decision.
	PreplanKind string
}

// Kind returns the marking as a Kind: KindEXaHM, KindSEB, KindDigital (both flags) or
// KindNone.
func (m Marking) Kind() Kind {
	exahm, seb := m.Exahm, m.Seb
	if !exahm && !seb {
		switch strings.ToUpper(m.PreplanKind) {
		case "EXAHM":
			exahm = true
		case "SEB":
			seb = true
		}
	}
	switch {
	case exahm && seb:
		return KindDigital
	case exahm:
		return KindEXaHM
	case seb:
		return KindSEB
	default:
		return KindNone
	}
}

// Source says where the marking comes from, for messages.
func (m Marking) Source() string {
	if m.Exahm || m.Seb {
		return "Vorgaben"
	}
	if m.PreplanKind != "" {
		return "Vorplanung"
	}
	return ""
}

// Status is the outcome of comparing the aids with our marking.
type Status string

const (
	// StatusOK: aids and marking agree (or neither speaks of a computer).
	StatusOK Status = "OK"
	// StatusMissing: the aids name a digital exam, we plan it on paper.
	StatusMissing Status = "MISSING"
	// StatusComputer: the aids name a computer but no digital exam, we plan it on paper
	// -- usually a lab exam, worth a look.
	StatusComputer Status = "COMPUTER"
	// StatusKindDiffers: the aids name EXaHM and we plan SEB, or the other way round.
	StatusKindDiffers Status = "KIND_DIFFERS"
	// StatusNotInMeans: we plan EXaHM/SEB, the aids (entered) say nothing digital.
	StatusNotInMeans Status = "NOT_IN_MEANS"
	// StatusNoMeans: we plan EXaHM/SEB, the examer entered no aids at all.
	StatusNoMeans Status = "NO_MEANS"
)

// Deviation reports whether the status needs a decision (a change, an inquiry or an
// explicit "fits"). NO_MEANS does not: an empty entry contradicts nothing.
func (s Status) Deviation() bool {
	switch s {
	case StatusMissing, StatusComputer, StatusKindDiffers, StatusNotInMeans:
		return true
	default:
		return false
	}
}

// Compare classifies one exam.
func Compare(d Detection, m Marking) Status {
	ours := m.Kind()
	switch {
	case d.Kind == KindNone && ours == KindNone:
		return StatusOK
	case d.Kind == KindNone && !d.HasMeans:
		return StatusNoMeans
	case d.Kind == KindNone:
		return StatusNotInMeans
	case ours == KindNone && d.Kind == KindComputer:
		return StatusComputer
	case ours == KindNone:
		return StatusMissing
	case d.Kind == KindEXaHM && ours == KindSEB, d.Kind == KindSEB && ours == KindEXaHM:
		return StatusKindDiffers
	default:
		return StatusOK
	}
}

// Message is the German sentence that explains a status, as shown in the GUI and in
// the mails to the examer. It speaks of "die Hilfsmittel" and "wir"; ours is the
// marking's kind.
func Message(s Status, d Detection, m Marking) string {
	ours := m.Kind()
	hits := quoteHits(d.Hits)
	switch s {
	case StatusMissing:
		return fmt.Sprintf("In den Hilfsmitteln steht %s, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung.", hits)
	case StatusComputer:
		return fmt.Sprintf("In den Hilfsmitteln steht %s, wir planen die Prüfung bisher aber nicht als Prüfung am Computer (EXaHM/SEB).", hits)
	case StatusKindDiffers:
		return fmt.Sprintf("In den Hilfsmitteln steht %s (%s), wir planen die Prüfung bisher als %s.", hits, d.Kind.Label(), ours.Label())
	case StatusNotInMeans:
		return fmt.Sprintf("Wir planen die Prüfung als %s, in den Hilfsmitteln steht aber nichts von einer digitalen Prüfung.", ours.Label())
	case StatusNoMeans:
		return fmt.Sprintf("Wir planen die Prüfung als %s, Hilfsmittel sind im ZPA nicht eingetragen.", ours.Label())
	default:
		if d.Kind == KindNone {
			return "Keine digitale Prüfung."
		}
		return fmt.Sprintf("Passt: %s laut Hilfsmitteln, bei uns als %s geplant.", d.Kind.Label(), ours.Label())
	}
}

func quoteHits(hits []string) string {
	if len(hits) == 0 {
		return "etwas Digitales"
	}
	q := make([]string, len(hits))
	for i, h := range hits {
		q[i] = "„" + h + "“"
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " und " + q[len(q)-1]
}

// Fingerprint identifies the state an acceptance was given for: the aids and our
// marking. When either changes the acceptance no longer applies and the exam shows up
// again.
func Fingerprint(means []Mean, extra string, m Marking) string {
	names := make([]string, 0, len(means))
	for _, mn := range means {
		names = append(names, mn.ShortName+"\x1f"+mn.Name)
	}
	sort.Strings(names)
	sum := sha256.Sum256([]byte(strings.Join(names, "\x1d") + "\x1e" + strings.TrimSpace(extra) + "\x1e" + m.Kind().String()))
	return hex.EncodeToString(sum[:])[:16]
}
