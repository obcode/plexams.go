package plexams

import (
	"context"
	"fmt"
	"sync"

	set "github.com/deckarep/golang-set/v2"
	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

func (p *Plexams) GetZPAStudents(ctx context.Context) ([]*model.ZPAStudent, error) {
	return p.dbClient.GetZPAStudents(ctx)
}

func (p *Plexams) GetStudentsFromZPA(ctx context.Context, reporter Reporter) (studentsFound int, studentsNotFound int, err error) {
	reporter.Step("lese die Studierenden aus dem ZPA …")

	programs, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get programs")
		return 0, 0, err
	}

	mtknrs := set.NewSet[string]()

	for _, program := range programs {
		reporter.Step(fmt.Sprintf("getting student regs for program %s...", program))
		studentRegs, err := p.dbClient.StudentRegsForProgram(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("cannot get studentregs for program")
			return 0, 0, err
		}
		for _, studentReg := range studentRegs {
			mtknrs.Add(studentReg.Mtknr)
		}
	}

	zpaStudentsSlice := make([]*model.ZPAStudent, 0, mtknrs.Cardinality())

	if err := p.SetZPA(); err != nil {
		return 0, 0, err
	}

	for i, mtknr := range mtknrs.ToSlice() {
		reporter.Step(fmt.Sprintf("lese Studierende aus dem ZPA: %d von %d", i+1, mtknrs.Cardinality()))
		zpaStudents, err := p.zpa.client.GetStudents(mtknr)
		if err != nil {
			return 0, 0, err
		}
		if len(zpaStudents) == 0 {
			studentsNotFound++
		} else {
			if zpaStudents[0] == nil || zpaStudents[0].FirstName == "" && zpaStudents[0].LastName == "" {
				studentsNotFound++
				continue
			}
			studentsFound++
			zpaStudents[0].Mtknr = mtknr
			zpaStudentsSlice = append(zpaStudentsSlice, zpaStudents[0])
		}
	}

	reporter.Step(fmt.Sprintf("preparing to save %d students...", studentsFound))
	toSave := make([]interface{}, 0, len(zpaStudentsSlice))
	for _, student := range zpaStudentsSlice {
		if student == nil {
			continue
		}
		toSave = append(toSave, student)
	}

	reporter.Step(fmt.Sprintf("saving %d students...", len(toSave)))
	err = p.dbClient.ReplaceAll(ctx, db.TargetZPAStudents, toSave)
	if err != nil {
		return studentsFound, studentsNotFound, err
	}

	p.logSync(ctx, &model.SyncLogEntry{
		Operation: "zpa-import-students",
		Label:     "Studierende aus ZPA importiert",
		Direction: "import",
		System:    "ZPA",
		OK:        true,
		Summary:   fmt.Sprintf("%d Studierende gefunden, %d nicht gefunden", studentsFound, studentsNotFound),
	})

	reporter.StopProgress(fmt.Sprintf("%d students found, %d students not found", studentsFound, studentsNotFound))
	return studentsFound, studentsNotFound, nil
}

// zpaStudentFetchWorkers bounds the parallel get_student_info requests to the ZPA.
const zpaStudentFetchWorkers = 8

// FetchMissingZPAStudents loads the ZPA record (above all the e-mail address) of every
// registered student that has none stored yet and stores the ones the ZPA knows. Students
// already stored are not asked again; students the ZPA does not know (other faculties) are
// asked again next time, which costs one request each. Returns how many were added and how
// many the ZPA does not know; asked is the number of students without a stored record.
func (p *Plexams) FetchMissingZPAStudents(ctx context.Context) (asked, added, unknown int, err error) {
	known, err := p.dbClient.GetZPAStudents(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	have := make(map[string]bool, len(known))
	for _, s := range known {
		have[s.Mtknr] = true
	}

	programs, err := p.dbClient.GetPrograms(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	missing := set.NewSet[string]()
	for _, program := range programs {
		regs, err := p.dbClient.StudentRegsForProgram(ctx, program)
		if err != nil {
			return 0, 0, 0, err
		}
		for _, reg := range regs {
			if reg.Mtknr != "" && !have[reg.Mtknr] {
				missing.Add(reg.Mtknr)
			}
		}
	}
	asked = missing.Cardinality()
	if asked == 0 {
		return 0, 0, 0, nil
	}

	if err := p.SetZPA(); err != nil {
		return asked, 0, 0, err
	}
	client := p.zpa.client

	jobs := make(chan string)
	type result struct {
		student *model.ZPAStudent
		err     error
	}
	results := make(chan result)
	var wg sync.WaitGroup
	for range zpaStudentFetchWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for mtknr := range jobs {
				students, err := client.GetStudents(mtknr)
				var found *model.ZPAStudent
				if err == nil && len(students) > 0 && students[0] != nil &&
					(students[0].FirstName != "" || students[0].LastName != "") {
					found = students[0]
					found.Mtknr = mtknr
				}
				results <- result{student: found, err: err}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, mtknr := range missing.ToSlice() {
			select {
			case jobs <- mtknr:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	var found []*model.ZPAStudent
	var firstErr error
	for r := range results {
		switch {
		case r.err != nil:
			if firstErr == nil {
				firstErr = r.err
			}
		case r.student != nil:
			found = append(found, r.student)
		default:
			unknown++
		}
	}

	// keep what was found even when some requests failed
	if len(found) > 0 {
		if err := p.dbClient.UpsertZPAStudents(ctx, found); err != nil {
			return asked, 0, unknown, err
		}
	}
	return asked, len(found), unknown, firstErr
}
