package plexams

import (
	"bytes"
	"flag"
	htmltmpl "html/template"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	txttmpl "text/template"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/email"
)

var updateGolden = flag.Bool("update", false, "update the email golden files")

// parseFuncs is the superset of template funcs used across all email templates: the
// global emailFuncs plus the few registered ad hoc at some call sites (e.g. "add" for the
// assembled-exam markdown). Used only to parse every template in the guard below.
func parseFuncs() map[string]any {
	fns := map[string]any{"add": func(a, b int) int { return a + b }}
	for k, v := range emailFuncs {
		fns[k] = v
	}
	return fns
}

// TestAllEmailTemplatesParse is a cheap global guard: every embedded email template must
// parse. It catches a syntax break in any template during the templates refactor, without
// needing per-template fixture data. HTML templates are parsed with html/template, the
// rest with text/template, matching how they are used.
func TestAllEmailTemplatesParse(t *testing.T) {
	entries, err := fs.ReadDir(email.Templates(), "tmpl")
	if err != nil {
		t.Fatalf("read embedded templates: %v", err)
	}
	funcs := parseFuncs()
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".tmpl") {
			continue
		}
		n++
		path := "tmpl/" + name
		if strings.HasSuffix(name, "HTML.tmpl") {
			if _, err := htmltmpl.New(name).Funcs(htmltmpl.FuncMap(funcs)).ParseFS(email.Templates(), path); err != nil {
				t.Errorf("html template %s does not parse: %v", name, err)
			}
			continue
		}
		if _, err := txttmpl.New(name).Funcs(txttmpl.FuncMap(funcs)).ParseFS(email.Templates(), path); err != nil {
			t.Errorf("text template %s does not parse: %v", name, err)
		}
	}
	if n < 20 {
		t.Errorf("suspiciously few email templates found (%d) — glob broken?", n)
	}
	t.Logf("parsed %d email templates", n)
}

// assertGolden compares got against testdata/email/<name>; with -update it (re)writes the
// golden. Used to lock an email's rendered output before/through the templates refactor.
func assertGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "email", name)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read golden %s (run: go test -run <Test> -update): %v", path, err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s differs from golden (run -update to refresh and inspect the diff)", name)
	}
}

// TestAdminDigestGolden locks the daily admin-overview digest (text + HTML), rendered
// through the production Markdown single-source path against the catalog's sample data.
func TestAdminDigestGolden(t *testing.T) {
	data := emailTemplateCatalog["adminDigest.md.tmpl"].Sample

	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("adminDigest.md.tmpl", false, data)
	if err != nil {
		t.Fatalf("render admin digest: %v", err)
	}
	if strings.Contains(string(text), "<no value>") {
		t.Error("admin digest text has an unfilled placeholder (<no value>)")
	}
	assertGolden(t, "adminDigest.txt", text)
	assertGolden(t, "adminDigest.html", html)
}

// TestPortalActivityEmailGolden locks the planners' notification about portal changes.
func TestPortalActivityEmailGolden(t *testing.T) {
	data := emailTemplateCatalog["portalActivityEmail.md.tmpl"].Sample
	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("portalActivityEmail.md.tmpl", false, data)
	if err != nil {
		t.Fatalf("render portal activity mail: %v", err)
	}
	if strings.Contains(string(text), "<no value>") {
		t.Error("unfilled placeholder (<no value>)")
	}
	assertGolden(t, "portalActivity.txt", text)
	assertGolden(t, "portalActivity.html", html)
}

// TestExahmPortalEmailGolden locks the portal invitation. The Jira one stays untouched.
func TestExahmPortalEmailGolden(t *testing.T) {
	data := emailTemplateCatalog["exahmPortalEmail.md.tmpl"].Sample
	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("exahmPortalEmail.md.tmpl", false, data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(string(text), "<no value>") {
		t.Error("unfilled placeholder (<no value>)")
	}
	assertGolden(t, "exahmPortal.txt", text)
	assertGolden(t, "exahmPortal.html", html)
}

// TestExahmEmailGolden locks the EXaHM/SEB request email (text + HTML) against a golden,
// rendered through the production Markdown single-source path. First migrated email; the
// rest follow the same pattern.
func TestExahmEmailGolden(t *testing.T) {
	data := &ExahmEmail{PlanerName: "Test Planer"}

	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("exahmEmail.md.tmpl", true, data)
	if err != nil {
		t.Fatalf("render markdown email: %v", err)
	}
	assertGolden(t, "exahmEmail.txt", text)
	assertGolden(t, "exahmEmail.html", html)
}

// TestDraftEmailsGolden locks the draft-plan emails (ZPA, with JIRA; FS, without).
func TestDraftEmailsGolden(t *testing.T) {
	data := &ConstraintsEmail{FromDate: "06.07.26", UntilDate: "17.07.26", FeedbackDate: "13.07.26", PlanerName: "Test Planer"}

	textZ, htmlZ, err := email.New(nil, renderFuncs(), jiraURL).Render("draftEmailZPA.md.tmpl", true, data)
	if err != nil {
		t.Fatalf("render ZPA: %v", err)
	}
	assertGolden(t, "draftEmailZPA.txt", textZ)
	assertGolden(t, "draftEmailZPA.html", htmlZ)

	textF, htmlF, err := email.New(nil, renderFuncs(), jiraURL).Render("draftEmailFS.md.tmpl", false, data)
	if err != nil {
		t.Fatalf("render FS: %v", err)
	}
	assertGolden(t, "draftEmailFS.txt", textF)
	assertGolden(t, "draftEmailFS.html", htmlF)
}

// TestSimpleEmailsGolden locks the simple single-recipient emails migrated in batch 2.
func TestSimpleEmailsGolden(t *testing.T) {
	teacher := &model.Teacher{Fullname: "Prof. Test"}

	cases := []struct {
		name string
		tmpl string
		jira bool
		data any
	}{
		{"coverPageEmail", "coverPageEmail.md.tmpl", false,
			&CoverMailData{Teacher: teacher, PlanerName: "Test Planer", GeneratorName: "Prof. Dr. Edda Eich-Söllner"}},
		{"invigilationsSecretariatEmail", "invigilationsSecretariatEmail.md.tmpl", false,
			&secretariatInvigEmail{SemesterName: "2026 SS", PlanerName: "Test Planer"}},
		{"invigilationMissingEmail", "invigilationMissingEmail.md.tmpl", true,
			&InvigilationMissingMailData{Teacher: teacher, Semester: "2026 SS", PlanerName: "Test Planer", Minutes: 180}},
	}
	for _, c := range cases {
		text, html, err := email.New(nil, renderFuncs(), jiraURL).Render(c.tmpl, c.jira, c.data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		assertGolden(t, c.name+".txt", text)
		assertGolden(t, c.name+".html", html)
	}
}

// TestBatch3EmailsGolden locks the invigilation-request and unplanned-exam mails.
func TestBatch3EmailsGolden(t *testing.T) {
	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("invigilationEmail.md.tmpl", true,
		&ConstraintsEmail{FeedbackDate: "13.07.26", PlanerName: "Test Planer"})
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "invigilationEmail.txt", text)
	assertGolden(t, "invigilationEmail.html", html)

	textU, htmlU, err := email.New(nil, renderFuncs(), jiraURL).Render("unplannedExamEmail.md.tmpl", false,
		&UnpplannedExamMailData{Exam: &model.PrimussExam{MainExamer: "Prof. Test", AnCode: 123, Module: "Mathe", Program: "IF"}, PlanerName: "Test Planer"})
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "unplannedExamEmail.txt", textU)
	assertGolden(t, "unplannedExamEmail.html", htmlU)
}

// TestBatch3bEmailsGolden locks the four nested-list emails (rooms, KDP, LBA repeaters).
func TestBatch3bEmailsGolden(t *testing.T) {
	rooms := []*email.RoomRequestEmailRoom{{
		Room: "R1.234",
		Days: []*email.RoomRequestEmailDay{{
			Date:  "Mo, 06.07.2026",
			Times: []*email.RoomRequestEmailTime{{From: "08:15", Until: "10:15"}, {From: "10:15", Until: "12:15"}},
		}},
	}}
	kdp := &email.KdpEmail{SemesterName: "2026 SS", PlanerName: "Test Planer", Slots: []*email.KdpSlot{{
		Date: "Mo, 06.07.2026", Time: "08:30",
		Rooms: []*email.KdpRoom{{RoomName: "T3.023", Exams: []*email.KdpExamInRoom{
			{Ancode: 111, Module: "Mathe", Examer: "Prof. A", Type: "EXaHM", Seats: 30, Detail: "30 Plätze, 90 Min."},
			{Ancode: 222, Module: "Physik", Examer: "Prof. B", Type: "SEB", Seats: 5, Detail: "5 Plätze, 90 Min."},
		}}},
	}}}
	lba := &email.LbaRepeaterEmail{SemesterName: "2026 SS", PlanerName: "Test Planer", Exams: []*email.LbaRepeaterExam{{
		Module: "Programmieren", Examer: email.LbaPerson{Name: "LBA X", Email: "x@hm.edu"},
		Date: "Mo, 06.07.2026", Time: "08:30",
		Programs:     []email.LbaProgram{{Name: "IF", Count: 3}, {Name: "IB", Count: 1}},
		Invigilators: []email.LbaPerson{{Name: "Prof. C", Email: "c@hm.edu"}},
	}}}

	changeTime := func(from, until, oldFrom, oldUntil string) []*email.RoomRequestEmailRoom {
		return []*email.RoomRequestEmailRoom{{Room: "R1.006", Days: []*email.RoomRequestEmailDay{{
			Date:  "Mo, 06.07.2026",
			Times: []*email.RoomRequestEmailTime{{From: from, Until: until, OldFrom: oldFrom, OldUntil: oldUntil}},
		}}}}
	}
	changes := &email.RoomRequestChangesEmail{
		SemesterName: "2026 SS", PlanerName: "Test Planer",
		Added:     changeTime("13:15", "15:45", "", ""),
		Changed:   changeTime("08:15", "10:45", "08:15", "10:15"),
		Cancelled: changeTime("10:45", "13:15", "", ""),
	}

	cases := []struct {
		name string
		tmpl string
		data any
	}{
		{"roomRequestEmail", "roomRequestEmail.md.tmpl", &email.RoomRequestEmail{SemesterName: "2026 SS", PlanerName: "Test Planer", Rooms: rooms}},
		{"roomRequestChangesEmail", "roomRequestChangesEmail.md.tmpl", changes},
		{"roomsSecretariatEmail", "roomsSecretariatEmail.md.tmpl", &email.SecretariatRoomsEmail{SemesterName: "2026 SS", PlanerName: "Test Planer", Rooms: rooms}},
		{"kdpExahmEmail", "kdpExahmEmail.md.tmpl", kdp},
		{"lbaRepeaterEmail", "lbaRepeaterEmail.md.tmpl", lba},
	}
	for _, c := range cases {
		text, html, err := email.New(nil, renderFuncs(), jiraURL).Render(c.tmpl, false, c.data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		assertGolden(t, c.name+".txt", text)
		assertGolden(t, c.name+".html", html)
	}
}

// TestExamPlanningInfoGolden locks both categories of the consolidated planning-info mail.
func TestExamPlanningInfoGolden(t *testing.T) {
	withExams := &examPlanningInfoMailData{
		Teacher: &model.Teacher{Fullname: "Prof. Test"}, Category: "withExams",
		FromDate: "06.07.26", UntilDate: "17.07.26", PlanerName: "Test Planer",
		Exams: []*model.ExamPlanningMailExam{{Ancode: 111, Module: "Mathe"}},
	}
	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("examPlanningInfoEmail.md.tmpl", true, withExams)
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "examPlanningInfoEmail_withExams.txt", text)
	assertGolden(t, "examPlanningInfoEmail_withExams.html", html)

	none := &examPlanningInfoMailData{
		Teacher: &model.Teacher{Fullname: "Prof. Test"}, Category: "fk07NoExams",
		FromDate: "06.07.26", UntilDate: "17.07.26", PlanerName: "Test Planer",
	}
	textN, htmlN, err := email.New(nil, renderFuncs(), jiraURL).Render("examPlanningInfoEmail.md.tmpl", true, none)
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "examPlanningInfoEmail_none.txt", textN)
	assertGolden(t, "examPlanningInfoEmail_none.html", htmlN)
}

// TestNTAEmailsGolden locks the three NTA/handicap student emails.
func TestNTAEmailsGolden(t *testing.T) {
	student := &model.Student{
		Name:       "Stud Test",
		ZpaStudent: &model.ZPAStudent{Gender: "w", Email: "s@hm.edu"},
		Nta:        &model.NTA{From: "01.06.2026", Compensation: "25% mehr Zeit", DeltaDurationPercent: 25, NeedsRoomAlone: true},
	}
	exam := &model.PlannedExam{Ancode: 123, ZpaExam: &model.ZPAExam{Module: "Mathe", MainExamer: "Prof. A"}}

	roomAlone := &NTAEmail{NTA: student, Exams: []*model.PlannedExam{exam}, PlanerName: "Test Planer"}
	planned := &NTAEmailWithRooms{NTA: student, PlanerName: "Test Planer", ExamsWithRoom: []NTAEmailExamAndRoom{{
		Exam: exam, Room: &model.PlannedRoom{RoomName: "R1.234"}, Date: "Mo, 06.07.2026", Time: "08:30",
	}}}
	newNTA := &NewNTA{Student: student, Exams: []*model.PlannedExam{exam}, PlanerName: "Test Planer"}

	cases := []struct {
		name string
		tmpl string
		data any
	}{
		{"handicapEmailRoomAlone", "handicapEmailRoomAlone.md.tmpl", roomAlone},
		{"handicapEmailPlanned", "handicapEmailPlanned.md.tmpl", planned},
		{"newNTAEmail", "newNTAEmail.md.tmpl", newNTA},
	}
	for _, c := range cases {
		text, html, err := email.New(nil, renderFuncs(), jiraURL).Render(c.tmpl, false, c.data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		assertGolden(t, c.name+".txt", text)
		assertGolden(t, c.name+".html", html)
	}
}

// TestPublishedEmailsGolden locks the four "published" emails (batch 4b).
func TestPublishedEmailsGolden(t *testing.T) {
	stats := &InvigilationsEmail{
		NoOfInvigilators: 10, InvigilationInRooms: 1200, ReserveInvigilation: 600,
		OtherContributions: 120, TodoPerInvigilator: 900, MaxDeviation: 30, MinDeviation: 20,
		PlanerName: "Test Planer", Teacher: &model.Teacher{Fullname: "Prof. Test"},
	}
	rooms := &email.PublishedRoomsEmail{
		Teacher: &model.Teacher{Shortname: "tst"}, PlanerName: "Test Planer",
		Exams: []*email.PublishedRoomsExam{{
			Ancode: 111, Module: "Mathe", Date: "Mo, 06.07.2026", Time: "08:30",
			Rooms: []*email.PublishedRoomsRoom{{
				RoomName: "R1.100", Allocations: []string{"20 Stud., 90 min"},
				SharedWith: []*email.PublishedRoomsShared{{ExamHeader: "222. Physik (Prof. B)", Allocations: []string{"5 Stud., 90 min", "1 Stud., 120 min, NTA: 25%"}}},
			}},
		}},
	}
	cases := []struct {
		name string
		tmpl string
		data any
	}{
		{"publishedEmailExams", "publishedEmailExams.md.tmpl", &ConstraintsEmail{PlanerName: "Test Planer"}},
		{"publishedInvigilationPersonalEmail", "publishedInvigilationPersonalEmail.md.tmpl", stats},
		{"publishedRoomsPersonalEmail", "publishedRoomsPersonalEmail.md.tmpl", rooms},
	}
	for _, c := range cases {
		text, html, err := email.New(nil, renderFuncs(), jiraURL).Render(c.tmpl, true, c.data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		assertGolden(t, c.name+".txt", text)
		assertGolden(t, c.name+".html", html)
	}
}

// TestAssembledExamGolden locks the assembled-exam mail body (with regs incl. NTA, and
// the no-registrations case). The CSV and Markdown attachments are separate and unchanged.
func TestAssembledExamGolden(t *testing.T) {
	exam := &model.AssembledExam{
		ZpaExam: &model.ZPAExam{AnCode: 123, Module: "Mathe"},
		PrimussExams: []*model.EnhancedPrimussExam{{
			Exam:        &model.PrimussExam{Program: "IF"},
			StudentRegs: []*model.EnhancedStudentReg{{Name: "Stud A", ZpaStudent: &model.ZPAStudent{Gender: "m", Email: "a@hm.edu"}}},
			Ntas:        []*model.NTA{{Name: "Stud A", Compensation: "25% mehr Zeit"}},
		}, {
			// a student of another faculty: not in the ZPA, listed in a group of
			// their own program
			Exam:               &model.PrimussExam{Program: "RS"},
			StudentRegs:        []*model.EnhancedStudentReg{{Name: "Stud B"}},
			Ntas:               []*model.NTA{},
			WithoutPrimussList: true,
		}},
	}
	withRegs := &AssembledExamMailData{
		FromDate: "06.07.26", ToDate: "17.07.26", Exam: exam,
		Teacher: &model.Teacher{Fullname: "Prof. Test"}, PlanerName: "Test Planer", HasStudentRegs: true,
	}
	text, html, err := email.New(nil, renderFuncs(), jiraURL).Render("assembledExamEmail.md.tmpl", true, withRegs)
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "assembledExamEmail_withRegs.txt", text)
	assertGolden(t, "assembledExamEmail_withRegs.html", html)

	none := &AssembledExamMailData{
		Exam:    &model.AssembledExam{ZpaExam: &model.ZPAExam{AnCode: 123, Module: "Mathe"}},
		Teacher: &model.Teacher{Fullname: "Prof. Test"}, PlanerName: "Test Planer", HasStudentRegs: false,
	}
	textN, htmlN, err := email.New(nil, renderFuncs(), jiraURL).Render("assembledExamEmail.md.tmpl", true, none)
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "assembledExamEmail_none.txt", textN)
	assertGolden(t, "assembledExamEmail_none.html", htmlN)
}
