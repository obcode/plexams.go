package plexams

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/logrusorgru/aurora"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
	"github.com/theckman/yacspin"
)

// PrepareAssembledExams regenerates the cached assembled exams. It first fetches the ZPA
// records of registered students that have none yet and reports how that went; a ZPA
// that cannot be reached does not stop the generation.
func (p *Plexams) PrepareAssembledExams() (*model.ZPAStudentsFetch, error) {
	ctx := context.Background()
	zpaFetch := p.fetchMissingZPAStudentsForGeneration(ctx)
	// from connected exams to exam generated
	connectedExams, err := p.GetConnectedExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get connected exams")
		return nil, err
	}

	// TODO: connectedExamsMap?

	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get connected exams")
		return nil, err
	}

	allNtas, err := p.Ntas(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get ntas")
		return nil, err
	}

	ntaMap := make(map[string]*model.NTA)
	for _, nta := range allNtas {
		if !nta.Deactivated {
			log.Debug().Str("mtknr", nta.Mtknr).Msg("adding nta")
			ntaMap[nta.Mtknr] = nta
		} else {
			log.Debug().Str("mtknr", nta.Mtknr).Msg("NOT adding deactivated nta")
		}
	}

	studyPrograms, err := p.dbClient.StudyPrograms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get study programs")
		return nil, err
	}
	knownPrograms := make(map[string]bool, len(studyPrograms))
	for _, sp := range studyPrograms {
		knownPrograms[sp.Shortname] = true
	}

	zpaStudents, err := p.GetZPAStudents(ctx)
	if err != nil {
		log.Debug().Err(err).Msg("cannot get zpa students")
	}

	zpaStudentsMap := make(map[string]*model.ZPAStudent)
	for _, zpaStudent := range zpaStudents {
		zpaStudentsMap[zpaStudent.Mtknr] = zpaStudent
	}

	// per-ancode duration overrides (DB); applied only to exams with ZPA duration 0
	durationMap, err := p.examDurationOverridesMap(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get exam duration overrides")
		return nil, err
	}

	// Batch-load student regs and conflicts once per program (indexed by ancode),
	// instead of one DB lookup per primuss exam.
	programsSet := make(map[string]bool)
	for _, connectedExam := range connectedExams {
		for _, primussExam := range connectedExam.PrimussExams {
			programsSet[primussExam.Program] = true
		}
	}
	studentRegsIdx := make(map[string]map[int][]*model.StudentReg, len(programsSet))
	conflictsIdx := make(map[string]map[int]*model.Conflicts, len(programsSet))
	for program := range programsSet {
		studentRegs, err := p.dbClient.GetPrimussStudentRegsPerAncode(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("cannot get student regs for program")
			return nil, err
		}
		studentRegsIdx[program] = studentRegs

		conflicts, err := p.dbClient.GetPrimussConflictsPerAncode(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("cannot get conflicts for program")
			return nil, err
		}
		conflictsIdx[program] = conflicts
	}

	// ancodesMap := primussAncodesToZpaAncodes(connectedExams, externalExams)
	ancodesMap := primussAncodesToZpaAncodes(connectedExams)

	exams := make([]*model.AssembledExam, 0, len(connectedExams))

	for _, connectedExam := range connectedExams {
		// // TODO: remove me
		// if connectedExam.ZpaExam.AnCode != 390 && connectedExam.ZpaExam.AnCode != 393 && connectedExam.ZpaExam.AnCode != 294 {
		// 	continue
		// }

		cfg := yacspin.Config{
			Frequency: 100 * time.Millisecond,
			CharSet:   yacspin.CharSets[69],
			Suffix: aurora.Sprintf(aurora.Cyan(" generating exam %d. %s (%s)"),
				aurora.Yellow(connectedExam.ZpaExam.AnCode),
				aurora.Magenta(connectedExam.ZpaExam.Module),
				aurora.Magenta(connectedExam.ZpaExam.MainExamer),
			),
			SuffixAutoColon:   true,
			StopCharacter:     "✓",
			StopColors:        []string{"fgGreen"},
			StopFailMessage:   "error",
			StopFailCharacter: "✗",
			StopFailColors:    []string{"fgRed"},
		}

		spinner, err := yacspin.New(cfg)
		if err != nil {
			log.Debug().Err(err).Msg("cannot create spinner")
		}
		err = spinner.Start()
		if err != nil {
			log.Debug().Err(err).Msg("cannot start spinner")
		}

		spinner.Message("adding primuss data")
		enhancedPrimussExams := make([]*model.EnhancedPrimussExam, 0, len(connectedExam.PrimussExams))
		for _, primussExam := range connectedExam.PrimussExams {
			enhancedPrimussExams = append(enhancedPrimussExams,
				enhancePrimussExam(primussExam, ntaMap, zpaStudentsMap, studentRegsIdx, conflictsIdx))
		}
		duplicateRegs := dedupeAcrossPrograms(enhancedPrimussExams)
		enhancedPrimussExams = moveToEnrolmentPrograms(enhancedPrimussExams, connectedExam.ZpaExam.AnCode,
			func(program string) bool { return knownPrograms[program] })
		studentRegsCount, ntas := distinctStudentsAndNtas(enhancedPrimussExams)

		conflictsMap := make(map[int]*model.ZPAConflict)
		for _, enhanced := range enhancedPrimussExams {
			for _, primussConflict := range enhanced.Conflicts {
				if primussConflict.AnCode == enhanced.Exam.AnCode {
					continue
				}
				zpaAncode, ok := ancodesMap[model.ZPAPrimussAncodes{
					Program: enhanced.Exam.Program,
					Ancode:  primussConflict.AnCode,
				}]
				if ok {
					zpaConflict, ok := conflictsMap[zpaAncode]
					if ok {
						conflictsMap[zpaAncode] = &model.ZPAConflict{
							Ancode:        zpaAncode,
							NumberOfStuds: zpaConflict.NumberOfStuds + primussConflict.NumberOfStuds,
							PrimussAncodes: append(zpaConflict.PrimussAncodes, &model.PrimussExamAncode{
								Ancode:        primussConflict.AnCode,
								Program:       enhanced.Exam.Program,
								NumberOfStuds: primussConflict.NumberOfStuds,
							}),
						}
					} else {
						conflictsMap[zpaAncode] = &model.ZPAConflict{
							Ancode:        zpaAncode,
							NumberOfStuds: primussConflict.NumberOfStuds,
							PrimussAncodes: []*model.PrimussExamAncode{{
								Ancode:        primussConflict.AnCode,
								Program:       enhanced.Exam.Program,
								NumberOfStuds: primussConflict.NumberOfStuds,
							}},
						}
					}
				}
			}
		}

		keys := make([]int, 0, len(conflictsMap))
		for key := range conflictsMap {
			keys = append(keys, key)
		}
		sort.Ints(keys)

		conflicts := make([]*model.ZPAConflict, 0, len(conflictsMap))
		for _, key := range keys {
			conflicts = append(conflicts, conflictsMap[key])
		}

		// duration override only for exams without a ZPA duration (0)
		if connectedExam.ZpaExam.Duration == 0 {
			if d, ok := durationMap[connectedExam.ZpaExam.AnCode]; ok {
				connectedExam.ZpaExam.Duration = d
			}
		}

		duration := connectedExam.ZpaExam.Duration
		maxDuration := duration
		for _, nta := range ntas {
			ntaDuration := (duration * (100 + nta.DeltaDurationPercent)) / 100
			if ntaDuration > maxDuration {
				maxDuration = ntaDuration
			}
		}

		constraints := constraints[connectedExam.ZpaExam.AnCode]
		if connectedExam.ZpaExam.AnCode >= 1000 {
			constraints = &model.Constraints{
				NotPlannedByMe: true,
			}
		}

		exams = append(exams, &model.AssembledExam{
			Ancode:           connectedExam.ZpaExam.AnCode,
			ZpaExam:          connectedExam.ZpaExam,
			PrimussExams:     enhancedPrimussExams,
			Constraints:      constraints,
			Conflicts:        conflicts,
			StudentRegsCount: studentRegsCount,
			Ntas:             ntas,
			MaxDuration:      maxDuration,
			DuplicateRegs:    duplicateRegs,
		})

		err = spinner.Stop()
		if err != nil {
			log.Debug().Err(err).Msg("cannot stop spinner")
		}
	}

	// TODO: External Exams with student regs, ...
	// automatically set notPlannedByMe constraint

	// spinner.Message("recalculating conflicts")
	// TODO: for recalculating the conflicts wee need also the exams which have to be in the same slot
	// primussExamsForConflicts := make([]*model.EnhancedPrimussExam)

	conflictsPerAncode := make(map[int][]*model.ZPAConflict)
	for _, exam := range exams {
		conflictsPerAncode[exam.Ancode] = exam.Conflicts
	}

	fmt.Println()

	for _, exam := range exams {
		// // TODO: remove me
		// if exam.ZpaExam.AnCode != 390 && exam.ZpaExam.AnCode != 393 && exam.ZpaExam.AnCode != 294 {
		// 	continue
		// }

		if exam.Constraints != nil && len(exam.Constraints.SameSlot) > 0 {
			cfg := yacspin.Config{
				Frequency: 100 * time.Millisecond,
				CharSet:   yacspin.CharSets[69],
				Suffix: aurora.Sprintf(aurora.Cyan(" recalculating conflicts for exam %d. %s (%s) with same slot constraints %v, was %2d"),
					aurora.Yellow(exam.ZpaExam.AnCode),
					aurora.Magenta(exam.ZpaExam.Module),
					aurora.Magenta(exam.ZpaExam.MainExamer),
					aurora.Red(exam.Constraints.SameSlot),
					aurora.Red(len(exam.Conflicts)),
				),
				SuffixAutoColon:   true,
				StopCharacter:     "✓",
				StopColors:        []string{"fgGreen"},
				StopFailMessage:   "error",
				StopFailCharacter: "✗",
				StopFailColors:    []string{"fgRed"},
			}
			spinner, err := yacspin.New(cfg)
			if err != nil {
				log.Debug().Err(err).Msg("cannot create spinner")
			}
			err = spinner.Start()
			if err != nil {
				log.Debug().Err(err).Msg("cannot start spinner")
			}

			conflictsMap := make(map[int]*model.ZPAConflict)
			for _, conflict := range exam.Conflicts {
				conflictsMap[conflict.Ancode] = conflict
			}

			for _, ancode := range exam.Constraints.SameSlot {
				otherConflicts, ok := conflictsPerAncode[ancode]
				if !ok {
					spinner.Message("cannot get other conflicts")
				}

				for _, otherConflict := range otherConflicts {
					conflictEntry, ok := conflictsMap[otherConflict.Ancode]
					if !ok {
						conflictsMap[otherConflict.Ancode] = otherConflict
					} else {
						conflictsMap[otherConflict.Ancode] = &model.ZPAConflict{
							Ancode:         conflictEntry.Ancode,
							NumberOfStuds:  conflictEntry.NumberOfStuds + otherConflict.NumberOfStuds,
							PrimussAncodes: append(conflictEntry.PrimussAncodes, otherConflict.PrimussAncodes...),
						}
					}
				}
			}

			keys := make([]int, 0, len(conflictsMap))
			for key := range conflictsMap {
				keys = append(keys, key)
			}
			sort.Ints(keys)

			conflicts := make([]*model.ZPAConflict, 0, len(conflictsMap))
			for _, key := range keys {
				conflicts = append(conflicts, conflictsMap[key])
			}

			exam.Conflicts = conflicts

			spinner.StopMessage(aurora.Sprintf(aurora.Green("now %d constraints"),
				aurora.Red(len(exam.Conflicts)),
			))
			err = spinner.Stop()
			if err != nil {
				log.Debug().Err(err).Msg("cannot stop spinner")
			}
		}
	}

	if err := p.dbClient.CacheAssembledExams(ctx, exams); err != nil {
		return nil, err
	}
	// the cache is now in sync with its inputs again
	if err := p.dbClient.SetAssembledExamsDirty(ctx, false, "", time.Now()); err != nil {
		log.Error().Err(err).Msg("cannot clear generated-exams dirty flag")
	}
	p.markCondition(ctx, condAssembledExams)
	return zpaFetch, nil
}

// enhancePrimussExam enriches a primuss exam with its student regs, conflicts and
// NTAs from the preloaded per-program indices (pure, no DB access).
func enhancePrimussExam(exam *model.PrimussExam, ntaMap map[string]*model.NTA, zpaStudents map[string]*model.ZPAStudent,
	studentRegsIdx map[string]map[int][]*model.StudentReg, conflictsIdx map[string]map[int]*model.Conflicts) *model.EnhancedPrimussExam {
	studentRegs := studentRegsIdx[exam.Program][exam.AnCode]

	var conflicts []*model.Conflict
	if c, ok := conflictsIdx[exam.Program][exam.AnCode]; ok && c != nil {
		conflicts = c.Conflicts
	}

	ntas := make([]*model.NTA, 0)
	enhancedStudentRegs := make([]*model.EnhancedStudentReg, 0, len(studentRegs))

	for _, studentReg := range studentRegs {
		if nta, ok := ntaMap[studentReg.Mtknr]; ok {
			ntas = append(ntas, nta)
		}
		enhancedStudentRegs = append(enhancedStudentRegs, &model.EnhancedStudentReg{
			Mtknr:         studentReg.Mtknr,
			PrimussAncode: studentReg.PrimussAncode,
			Program:       studentReg.Program,
			Group:         studentReg.Group,
			Name:          studentReg.Name,
			Presence:      studentReg.Presence,
			ZpaStudent:    zpaStudents[studentReg.Mtknr],
		})
	}

	return &model.EnhancedPrimussExam{
		Exam:        exam,
		StudentRegs: enhancedStudentRegs,
		Conflicts:   conflicts,
		Ntas:        ntas,
	}
}

// primussAncodesToZpaAncodes maps each Primuss identity (program, primussAncode) of the
// connected exams to its internal ZPA ancode. The key is model.ZPAPrimussAncodes, the same
// type used inside model.Ancodes.
func primussAncodesToZpaAncodes(exams []*model.ConnectedExam) map[model.ZPAPrimussAncodes]int {
	ancodesMap := make(map[model.ZPAPrimussAncodes]int)
	for _, exam := range exams {
		zpaAncode := exam.ZpaExam.AnCode
		for _, primussExam := range exam.PrimussExams {
			ancodesMap[model.ZPAPrimussAncodes{
				Program: primussExam.Program,
				Ancode:  primussExam.AnCode,
			}] = zpaAncode
		}
	}

	// TODO: add external exams

	return ancodesMap
}

func (p *Plexams) AssembledExams(ctx context.Context) ([]*model.AssembledExam, error) {
	return p.dbClient.GetAssembledExams(ctx)
}

func (p *Plexams) AssembledExamsForExamer(ctx context.Context, examerID int) ([]*model.AssembledExam, error) {
	return p.dbClient.GetAssembledExamsForExamer(ctx, examerID)
}

func (p *Plexams) AssembledExam(ctx context.Context, ancode int) (*model.AssembledExam, error) {
	return p.dbClient.GetAssembledExam(ctx, ancode)
}

func (p *Plexams) ConflictingAncodes(ctx context.Context, ancode int) ([]*model.Conflict, error) {
	exam, err := p.dbClient.GetAssembledExam(ctx, ancode)
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot get assembled exam")
		return nil, err
	}

	conflicts := make([]*model.Conflict, 0, len(exam.Conflicts))
	for _, zpaConflict := range exam.Conflicts {
		conflicts = append(conflicts, &model.Conflict{
			AnCode:        zpaConflict.Ancode,
			NumberOfStuds: zpaConflict.NumberOfStuds,
		})
	}

	return conflicts, nil
}

// distinctStudentsAndNtas counts the students of an exam and collects its NTAs,
// each student once. A student in two Sammellisten for the same exam (e.g. WD
// and WT) is listed twice; the per-program lists keep what Primuss delivers, but
// the count (seats, room requests) and the NTAs must not double them.
func distinctStudentsAndNtas(exams []*model.EnhancedPrimussExam) (int, []*model.NTA) {
	students := make(map[string]bool)
	seenNtas := make(map[string]bool)
	ntas := make([]*model.NTA, 0)
	for _, e := range exams {
		for _, reg := range e.StudentRegs {
			students[reg.Mtknr] = true
		}
		for _, nta := range e.Ntas {
			if !seenNtas[nta.Mtknr] {
				seenNtas[nta.Mtknr] = true
				ntas = append(ntas, nta)
			}
		}
	}
	return len(students), ntas
}

// dedupeAcrossPrograms keeps a student listed in several Sammellisten of one exam
// (e.g. DC and IF) in one list only: the list of the program the student is
// enrolled in (Primuss column Stg), otherwise the first list. The student is
// taken out of the other lists, NTAs included, and reported.
func dedupeAcrossPrograms(exams []*model.EnhancedPrimussExam) []*model.DuplicateStudentReg {
	type occurrence struct {
		exam *model.EnhancedPrimussExam
		reg  *model.EnhancedStudentReg
	}
	byStudent := make(map[string][]occurrence)
	var order []string
	for _, e := range exams {
		for _, reg := range e.StudentRegs {
			if _, ok := byStudent[reg.Mtknr]; !ok {
				order = append(order, reg.Mtknr)
			}
			byStudent[reg.Mtknr] = append(byStudent[reg.Mtknr], occurrence{e, reg})
		}
	}

	remove := make(map[*model.EnhancedPrimussExam]map[string]bool)
	duplicates := make([]*model.DuplicateStudentReg, 0)
	for _, mtknr := range order {
		occs := byStudent[mtknr]
		if len(occs) < 2 {
			continue
		}
		keep := 0
		for i, o := range occs {
			if o.reg.Program != "" && o.reg.Program == o.exam.Exam.Program {
				keep = i
				break
			}
		}
		dup := &model.DuplicateStudentReg{
			Mtknr:       mtknr,
			Name:        occs[keep].reg.Name,
			KeptIn:      occs[keep].exam.Exam.Program,
			RemovedFrom: []string{},
		}
		for i, o := range occs {
			if i == keep {
				continue
			}
			if remove[o.exam] == nil {
				remove[o.exam] = make(map[string]bool)
			}
			remove[o.exam][mtknr] = true
			dup.RemovedFrom = append(dup.RemovedFrom, o.exam.Exam.Program)
		}
		duplicates = append(duplicates, dup)
	}

	for e, gone := range remove {
		regs := e.StudentRegs[:0]
		for _, reg := range e.StudentRegs {
			if !gone[reg.Mtknr] {
				regs = append(regs, reg)
			}
		}
		e.StudentRegs = regs
		ntas := make([]*model.NTA, 0, len(e.Ntas))
		for _, nta := range e.Ntas {
			if !gone[nta.Mtknr] {
				ntas = append(ntas, nta)
			}
		}
		e.Ntas = ntas
	}
	sort.Slice(duplicates, func(i, j int) bool { return duplicates[i].Name < duplicates[j].Name })
	return duplicates
}

// moveToEnrolmentPrograms takes students out of a Sammelliste when they are
// enrolled in another program that the exam has no Sammelliste for, and puts them
// into a group of their own program, marked withoutPrimussList. Example: a Master
// IN student who has to repeat a Bachelor module registers through the WD list;
// the exam then shows WD without her and IN with her, and a filter on IN finds it.
//
// known says which programs qualify: for the assembled exams the programs of the
// master data (another faculty's student stays in the list they came with), for
// the registration mails every program. A program with the same letters as the list (DC vs.
// DC-M) is not a different program here.
func moveToEnrolmentPrograms(exams []*model.EnhancedPrimussExam, zpaAncode int, known func(string) bool) []*model.EnhancedPrimussExam {
	letters := func(program string) string {
		base, _, _ := strings.Cut(program, "-")
		return base
	}
	hasList := make(map[string]bool)
	for _, e := range exams {
		hasList[letters(e.Exam.Program)] = true
	}

	groups := make(map[string]*model.EnhancedPrimussExam)
	var order []string
	for _, e := range exams {
		keep := e.StudentRegs[:0]
		moved := make(map[string]string) // mtknr -> program
		for _, reg := range e.StudentRegs {
			target := reg.Program
			if target == "" || !known(target) || letters(target) == letters(e.Exam.Program) || hasList[letters(target)] {
				keep = append(keep, reg)
				continue
			}
			g, ok := groups[target]
			if !ok {
				g = &model.EnhancedPrimussExam{
					Exam: &model.PrimussExam{
						AnCode:     zpaAncode,
						Module:     e.Exam.Module,
						MainExamer: e.Exam.MainExamer,
						Program:    target,
						ExamType:   e.Exam.ExamType,
						Presence:   e.Exam.Presence,
					},
					StudentRegs:        []*model.EnhancedStudentReg{},
					Conflicts:          []*model.Conflict{},
					Ntas:               []*model.NTA{},
					WithoutPrimussList: true,
				}
				groups[target] = g
				order = append(order, target)
			}
			g.StudentRegs = append(g.StudentRegs, reg)
			moved[reg.Mtknr] = target
		}
		e.StudentRegs = keep
		if len(moved) == 0 {
			continue
		}
		ntas := make([]*model.NTA, 0, len(e.Ntas))
		for _, nta := range e.Ntas {
			if target, ok := moved[nta.Mtknr]; ok {
				groups[target].Ntas = append(groups[target].Ntas, nta)
				continue
			}
			ntas = append(ntas, nta)
		}
		e.Ntas = ntas
	}

	sort.Strings(order)
	for _, program := range order {
		exams = append(exams, groups[program])
	}
	return exams
}

// examForMail returns a copy of the exam for the registration mail to the
// examiner, where every student enrolled in a program without its own Sammelliste
// for this exam, another faculty's included (e.g. RS), is listed under that
// program. A student the ZPA knows only with a placeholder address (another
// faculty's student, e.g. DI, comes as dummy@cs.hm.edu without a gender) is
// shown as not in the ZPA, so the mail does not offer the placeholder as a
// contact. The stored exam is not changed.
func examForMail(exam *model.AssembledExam) *model.AssembledExam {
	mail := *exam
	mail.PrimussExams = make([]*model.EnhancedPrimussExam, 0, len(exam.PrimussExams))
	for _, pe := range exam.PrimussExams {
		c := *pe
		c.StudentRegs = make([]*model.EnhancedStudentReg, 0, len(pe.StudentRegs))
		for _, reg := range pe.StudentRegs {
			if reg.ZpaStudent != nil && isPlaceholderEmail(reg.ZpaStudent.Email) {
				r := *reg
				r.ZpaStudent = nil
				reg = &r
			}
			c.StudentRegs = append(c.StudentRegs, reg)
		}
		c.Ntas = append([]*model.NTA(nil), pe.Ntas...)
		mail.PrimussExams = append(mail.PrimussExams, &c)
	}
	mail.PrimussExams = moveToEnrolmentPrograms(mail.PrimussExams, exam.Ancode,
		func(program string) bool { return program != "" })
	return &mail
}

// fetchMissingZPAStudentsForGeneration runs FetchMissingZPAStudents and turns its outcome
// into the result shown in the GUI.
func (p *Plexams) fetchMissingZPAStudentsForGeneration(ctx context.Context) *model.ZPAStudentsFetch {
	asked, added, unknown, err := p.FetchMissingZPAStudents(ctx)
	res := &model.ZPAStudentsFetch{Asked: asked, Added: added, Unknown: unknown}
	if err != nil {
		log.Warn().Err(err).Int("asked", asked).Int("added", added).Msg("cannot fetch all missing students from the ZPA")
		msg := fmt.Sprintf("Die Angaben der Studierenden (vor allem die E-Mail-Adressen) ließen sich nicht vollständig aus dem ZPA laden: %v. "+
			"Die Prüfungen wurden mit den bisher gespeicherten Angaben erzeugt; beim nächsten Generieren wird es erneut versucht.", err)
		res.Error = &msg
	} else if asked > 0 {
		log.Info().Int("asked", asked).Int("added", added).Int("unknownToZPA", unknown).Msg("fetched missing students from the ZPA")
	}
	return res
}

// isPlaceholderEmail reports whether a ZPA student's address is no real contact:
// empty, or the ZPA's placeholder dummy@… for students it does not manage.
func isPlaceholderEmail(addr string) bool {
	local, _, _ := strings.Cut(strings.TrimSpace(addr), "@")
	return local == "" || strings.EqualFold(local, "dummy")
}
