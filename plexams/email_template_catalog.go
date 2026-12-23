package plexams

import "github.com/obcode/plexams.go/graph/model"

// This file is the GUI-facing catalog for the editable email templates: per template a
// human description, the variables (placeholders) it may use — each with a plain-language
// description and the value used in the live preview — plus representative sample data the
// preview renders against. It is the single source of truth behind the emailTemplates /
// emailTemplateFunctions / renderEmailTemplatePreview GraphQL fields, so a non-technical
// user can see which values exist, how to write them, and how the mail will look.

// samplePlanerName is the planner signature used across the preview sample data.
const samplePlanerName = "Prof. Dr. Max Planer"

// The following small typed sample structs are used where a template compares a pointer to
// nil ({{ if ne .ZpaStudent nil }}) — a plain map value can't express a typed nil pointer.
type (
	sampleZpaStudent struct{ Gender, Email string }
	sampleStudentReg struct {
		Name       string
		ZpaStudent *sampleZpaStudent
	}
	sampleNta struct {
		From, Compensation   string
		DeltaDurationPercent int
		NeedsRoomAlone       bool
		NeedsHardware        bool
	}
	sampleNTAStudent struct {
		Name       string
		ZpaStudent *sampleZpaStudent
		Nta        sampleNta
	}
)

// emailTemplateVar documents one placeholder for the GUI editor.
type emailTemplateVar struct {
	Name        string // how to write it, e.g. "{{ .Teacher.Fullname }}"
	Description string // plain-language meaning
	Example     string // the value used in the live preview
}

// emailTemplateInfo is the catalog entry for one editable template.
type emailTemplateInfo struct {
	Description string             // short purpose of the mail
	Jira        bool               // whether the shared "reply via JIRA" note is added
	Variables   []emailTemplateVar // the placeholders it may use
	Sample      any                // representative data for the live preview
}

// v is a small constructor to keep the catalog literal readable.
func v(name, description, example string) emailTemplateVar {
	return emailTemplateVar{Name: name, Description: description, Example: example}
}

// modelVariables converts the catalog entry's documented variables to the GraphQL model.
func (i emailTemplateInfo) modelVariables() []*model.EmailTemplateVariable {
	out := make([]*model.EmailTemplateVariable, 0, len(i.Variables))
	for _, vr := range i.Variables {
		out = append(out, &model.EmailTemplateVariable{Name: vr.Name, Description: vr.Description, Example: vr.Example})
	}
	return out
}

// emailTemplateFuncDocs documents the helper functions available in every email template.
// The list is global — all functions may be used in any template.
var emailTemplateFuncDocs = []*model.EmailTemplateFunction{
	{
		Name:        "jiraURL",
		Usage:       "{{ jiraURL }}",
		Description: "URL des JIRA-Servicedesks der Prüfungsplanung (aus der Konfiguration).",
	},
	{
		Name:        "zpaURL",
		Usage:       "{{ zpaURL }}",
		Description: "Basis-URL des ZPA (ohne abschließenden Slash), z. B. für Links auf den Prüfungsplan.",
	},
	{
		Name:        "plural",
		Usage:       "{{ plural .Minutes \"Minute\" \"Minuten\" }}",
		Description: "Formatiert eine Zahl mit dem passenden Singular/Plural, z. B. „1 Minute“ bzw. „5 Minuten“.",
	},
	{
		Name:        "constraintsText",
		Usage:       "{{ constraintsText .Constraints }}",
		Description: "Wandelt die Besonderheiten/Constraints einer Prüfung in lesbaren Text, z. B. „EXaHM; Labor; Steckdosen“. Leer, wenn keine.",
	},
	{
		Name:        "mailto",
		Usage:       "{{ mailto .ZpaStudent.Email }}",
		Description: "Setzt eine E-Mail-Adresse als anklickbaren Link. Statt <Adresse> verwenden: Adressen mit Unterstrich oder Umlaut verschwinden sonst aus der HTML-Ansicht.",
	},
	{
		Name:        "add",
		Usage:       "{{ add $index 1 }}",
		Description: "Addiert zwei ganze Zahlen (praktisch für Nummerierungen in Aufzählungen).",
	},
}

// emailTemplateCatalog maps each editable template's file name to its GUI catalog entry.
// Keep the keys in sync with the *.md.tmpl files in plexams/email/tmpl.
var emailTemplateCatalog = map[string]emailTemplateInfo{
	"assembledExamEmail.md.tmpl": {
		Description: "An die/den Prüfende:n: Bestätigung der zusammengestellten Anmeldedaten einer Prüfung (mit CSV/Markdown im Anhang), inkl. Nachteilsausgleiche.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .HasStudentRegs }}", "Ob überhaupt Anmeldungen vorliegen (wahr/falsch).", "true"),
			v("{{ .Exam.ZpaExam.AnCode }}", "Ancode (Prüfungsnummer) im ZPA.", "1234"),
			v("{{ .Exam.ZpaExam.Module }}", "Modulname der Prüfung.", "Datenbanken"),
			v("{{ .FromDate }}", "Beginn des Prüfungszeitraums.", "10.07.2026"),
			v("{{ .ToDate }}", "Ende des Prüfungszeitraums.", "24.07.2026"),
			v("{{ range .Exam.PrimussExams }}", "Schleife über die Primuss-Prüfungen (je Studiengang).", "1 Studiengang"),
			v("{{ .Exam.Program }}", "Studiengangskürzel (innerhalb der Schleife).", "IF"),
			v("{{ .WithoutPrimussList }}", "Wahr, wenn der Studiengang keine eigene Sammelliste hat und die Studierenden über die Liste eines anderen Studiengangs angemeldet sind (innerhalb der Schleife).", "false"),
			v("{{ range .StudentRegs }}", "Schleife über die Anmeldungen eines Studiengangs.", "2 Anmeldungen"),
			v("{{ .Name }}", "Name der/des angemeldeten Studierenden.", "Anna Beispiel"),
			v("{{ .ZpaStudent.Gender }}", "Geschlecht laut ZPA (nur wenn im ZPA vorhanden).", "w"),
			v("{{ .ZpaStudent.Email }}", "E-Mail-Adresse laut ZPA.", "anna@hm.edu"),
			v("{{ range .Ntas }}", "Schleife über Studierende mit Nachteilsausgleich.", "1 NTA"),
			v("{{ .Compensation }}", "Art des Nachteilsausgleichs.", "25% Zeitverlängerung"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":        map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"HasStudentRegs": true,
			"FromDate":       "10.07.2026",
			"ToDate":         "24.07.2026",
			"PlanerName":     samplePlanerName,
			"Exam": map[string]any{
				"ZpaExam": map[string]any{"AnCode": 1234, "Module": "Datenbanken"},
				"PrimussExams": []any{
					map[string]any{
						"Exam": map[string]any{"Program": "IF"},
						"StudentRegs": []sampleStudentReg{
							{Name: "Anna Beispiel", ZpaStudent: &sampleZpaStudent{Gender: "w", Email: "anna@hm.edu"}},
							{Name: "Ben Muster", ZpaStudent: nil},
						},
						"Ntas": []any{
							map[string]any{"Name": "Anna Beispiel", "Compensation": "25% Zeitverlängerung"},
						},
					},
				},
			},
		},
	},

	"autoSyncReport.md.tmpl": {
		Description: "Automatischer Nacht-Abgleich mit ZPA/Anny: Ergebnisbericht (Änderungen je Quelle, Fehler, Heartbeat). Versendet als „Plexams“ ohne Antwortadresse.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Semester }}", "Abgeglichenes Semester.", "2026-SS"),
			v("{{ .Started }} / {{ .Finished }}", "Start- und Endzeit des Laufs.", "22.07.2026 03:00 / 03:02"),
			v("{{ .Skipped }} / {{ .SkipReason }}", "Ob der Lauf übersprungen wurde und warum.", "false"),
			v("{{ .HasErrors }}", "Ob eine Quelle beim Abruf fehlschlug.", "false"),
			v("{{ .TotalChanges }}", "Gesamtzahl der Änderungen über alle Quellen.", "3"),
			v("{{ range .Sources }}", "Schleife über die Quellen (Lehrende/Prüfungen/Aufsichtsbedarf/Anny).", "3 Quellen"),
			v("{{ .Label }}", "Bezeichnung der Quelle.", "Prüfungen (ZPA)"),
			v("{{ .Failed }} / {{ .Error }}", "Ob der Abruf dieser Quelle fehlschlug, samt Meldung.", "false"),
			v("{{ .Count }} / {{ .Noun }}", "Anzahl vorhandener Datensätze und ihr Plural-Substantiv.", "128 / Prüfungen"),
			v("{{ .Added }} / {{ .Changed }} / {{ .Removed }}", "Neu / geändert / entfallen.", "2 / 1 / 0"),
			v("{{ .Omitted }}", "Bei Erstbefüllung >0: Anzahl ausgelassener Detailzeilen.", "0"),
			v("{{ range .Details }}", "Schleife über die einzelnen Änderungen.", "3 Änderungen"),
			v("{{ .Label }}: {{ .Name }}", "Art (neu/geändert/entfällt) und Name der Änderung.", "neu: 1234 — Datenbanken"),
			v("{{ .Fields }}", "Bei „geändert“: die geänderten Felder als Text.", "Prüfer: \"A\" → \"B\""),
			v("{{ with .Means }}", "Abschnitt Hilfsmittel ↔ EXaHM/SEB; nur gesetzt, wenn die Hilfsmittel neu eingetragen wurden oder sich Prüfungen geändert haben und Abweichungen offen sind.", "gesetzt"),
			v("{{ .FirstAvailable }}", "Im Abschnitt Means: die Hilfsmittel sind zum ersten Mal eingetragen (Phase 0 kann starten).", "true"),
			v("{{ .ExamsWithMeans }} / {{ .ExamsTotal }}", "Im Abschnitt Means: Prüfungen mit Hilfsmitteln / alle Prüfungen.", "103 / 363"),
			v("{{ range .Open }}", "Im Abschnitt Means: die offenen Abweichungen als Zeilen.", "1 Abweichung"),
		},
		Sample: syncReportView{
			Semester:     "2026-SS",
			Started:      "22.07.2026 03:00",
			Finished:     "03:02",
			TotalChanges: 3,
			Sources: []syncSourceView{
				{
					Label: "Prüfungen (ZPA)", Count: 128, Noun: "Prüfungen",
					Added: 2, Changed: 1, Removed: 0, Changes: 3,
					Details: []syncChangeView{
						{Label: "neu", Name: "1234 — Datenbanken"},
						{Label: "neu", Name: "1250 — Rechnernetze"},
						{Label: "geändert", Name: "1301 — Mathematik", Fields: `Prüfer: "Müller" → "Meier"`},
					},
				},
				{Label: "Lehrende (ZPA)", Count: 84, Noun: "Lehrende", Changes: 0},
				{Label: "Anny-Buchungen", Count: 12, Noun: "Buchungen", Changes: 0},
			},
			Means: &syncMeansView{
				FirstAvailable: true, ExamsWithMeans: 103, ExamsTotal: 128,
				Open: []string{"Datenbanken (Mustermann, Ancode 1234): In den Hilfsmitteln steht „digitale Prüfung“, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung."},
			},
		},
	},

	"adminDigest.md.tmpl": {
		Description: "Täglicher Plattform-Digest an alle Admin-Accounts: Zugriff/Rollen, Auto-Sync-Status, Aktivität/Audit, Fehler, Backup-Fälligkeit, Semester und letzte Transfers. Versendet als „Plexams“ ohne Antwortadresse.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Semester }}", "Aktives Semester.", "2026-SS"),
			v("{{ .GeneratedAt }}", "Zeitpunkt der Erhebung.", "22.07.2026 06:00"),
			v("{{ .Server.Version }}", "Build-Version des Servers.", "1.99.0"),
			v("{{ .Users.Total }}", "Gesamtzahl der Nutzer, plus .Admins/.Planer/.Viewer.", "3"),
			v("{{ range .Users.Emails }}", "Schleife über die Admin-E-Mail-Adressen.", "1 Admin"),
			v("{{ .AutoSync.Enabled }} / {{ .AutoSync.NeverRan }}", "Ob der Auto-Sync aktiv ist bzw. noch nie lief.", "true / false"),
			v("{{ .AutoSync.LastRun }} / {{ .AutoSync.LastStatus }}", "Zeit und Ergebnis des letzten Auto-Sync-Laufs.", "22.07.2026 03:00 / ok"),
			v("{{ .Activity.Last24h }} / {{ .Activity.Last7d }}", "Anzahl Änderungen in 24 h bzw. 7 Tagen.", "4 / 27"),
			v("{{ .Activity.Errors7d }} / {{ .Activity.DistinctUsers7d }}", "Fehler und aktive Nutzer (7 Tage).", "1 / 2"),
			v("{{ range .Activity.TopOperations }}", "Häufigste Operationen (Name/Count).", "3 Operationen"),
			v("{{ range .RecentError }}", "Letzte fehlgeschlagene Operationen (Zeit/Name/User/Error).", "1 Fehler"),
			v("{{ .Backup.HasUnsavedChanges }}", "Ob ein Backup fällig ist (Änderungen seit letztem Dump).", "true"),
			v("{{ .Live.WritesAllowed }} / {{ .Live.ReadOnly }}", "Ob gerade geschrieben werden darf / Semester read-only.", "true / false"),
			v("{{ range .Semesters }}", "Alle Semester (Name/Active/ReadOnly).", "2 Semester"),
			v("{{ range .RecentSync }}", "Letzte externe Transfers (Zeit/System/Label/Summary/OK).", "3 Transfers"),
			v("{{ range .Portal }}", "Ungesichtete Meldungen aus dem Portal je Semester und Art (.Semester/.Kind/.Open).", "1 Eintrag"),
			v("{{ .Recipients }}", "Empfängerliste (für die Fußzeile).", "oliver.braun@hm.edu"),
		},
		Sample: adminDigestView{
			Semester:    "2026-SS",
			GeneratedAt: "22.07.2026 06:00",
			Server:      adminServerView{Version: "1.99.0", DBHost: "postgres:5432"},
			Users: adminUsersView{
				Total: 3, Admins: 1, Planer: 1, Viewer: 1,
				Emails: []string{"oliver.braun@hm.edu"},
			},
			AutoSync: adminAutoSyncView{
				Enabled: true, Time: "03:00", NeverRan: false,
				LastRun: "22.07.2026 03:00", LastStatus: "ok", LastTrigger: "nightly",
				LastChanges: 3, StatusSymbol: "✅",
			},
			AdminMail: adminMailView{Enabled: true, Time: "06:00"},
			Activity: adminActivityView{
				Last24h: 4, Last7d: 27, Errors7d: 1, DistinctUsers7d: 2,
				TopOperations: []adminOpView{
					{Name: "addPreplanExam", Count: 12},
					{Name: "setPlanningCondition", Count: 6},
					{Name: "importExamsFromZPA", Count: 3},
				},
			},
			RecentError: []adminErrorView{
				{Time: "21.07. 14:32", Name: "uploadExamsToZPA", User: "oliver.braun@hm.edu", Error: "ZPA: 500 Internal Server Error"},
			},
			Backup:    adminBackupView{HasUnsavedChanges: true, LastDump: "20.07.2026 18:00", LastChange: "22.07.2026 05:12"},
			Live:      adminLiveView{WritesAllowed: true, ReadOnly: false},
			Semesters: []adminSemesterView{{Name: "2026-SS", Active: true, ReadOnly: false}, {Name: "2025-WS", Active: false, ReadOnly: true}},
			RecentSync: []adminSyncView{
				{Time: "22.07. 03:00", System: "ZPA", Label: "Prüfungen", Summary: "3 geändert", OK: true},
				{Time: "22.07. 03:00", System: "Anny", Label: "Buchungen", Summary: "keine Änderungen", OK: true},
			},
			Portal:     []adminPortalView{{Semester: "2027-SS", Kind: "EXaHM/SEB", Open: 3}},
			Recipients: "oliver.braun@hm.edu",
		},
	},

	"portalActivityEmail.md.tmpl": {
		Description: "An Planende: Eingaben der Prüfenden über das Portal – sofort (gebündelt) oder als Tagesmail, je nach Einstellung unter „Mein Account“. Versendet als „Plexams“ ohne Antwortadresse.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Daily }}", "Tagesmail (wahr) oder Sofortmail (falsch).", "false"),
			v("{{ .Count }}", "Anzahl der Eingaben.", "2"),
			v("{{ range .Semesters }}", "Schleife über die Semester (.Semester, .Items).", "1 Semester"),
			v("{{ range .Items }}", "Schleife über die Eingaben: .Time, .Kind, .Teacher, .Actor, .Token, .Action, .Label, .Hidden, .Changes.", "2 Eingaben"),
			v("{{ range .Changes }}", "Geänderte Felder: .Field, .Old, .New.", "1 Änderung"),
			v("{{ .OverviewURL }}", "Link zur Änderungsübersicht (leer ohne server.publicurl).", "https://plexams.example/inquiries/activity"),
		},
		Sample: portalActivityView{
			Daily: false, Count: 2, OverviewURL: "https://plexams.example/inquiries/activity",
			Semesters: []portalActivitySemesterView{{
				Semester: "2027-SS",
				Items: []portalActivityItemView{
					{Time: "21.01. 10:12", Kind: "EXaHM/SEB", Teacher: "Prof. Dr. Erika Mustermann", Actor: "erika.mustermann@hm.edu",
						Action: "neu gemeldet", Label: "EXaHM Datenbanken",
						Changes: []portalActivityChangeView{{Field: "Modul", New: "Datenbanken"}, {Field: "erwartete Teilnehmende", New: "80"}}},
					{Time: "21.01. 10:30", Kind: "EXaHM/SEB", Teacher: "Max Beispiel", Actor: "erika.mustermann@hm.edu", Token: true,
						Action: "geändert", Label: "SEB Webtechnologien",
						Changes: []portalActivityChangeView{{Field: "erwartete Teilnehmende", Old: "40", New: "55"}}},
				},
			}},
		},
	},

	"coverPageEmail.md.tmpl": {
		Description: "An die/den Prüfende:n: die generierten Deckblätter für ihre/seine Prüfungen im Anhang.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .GeneratorName }}", "Name des Deckblatt-Generators.", "Plexams"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":       map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"GeneratorName": "Plexams",
			"PlanerName":    samplePlanerName,
		},
	},

	"draftEmailFS.md.tmpl": {
		Description: "An die Fachschaft: der vorläufige Prüfungsplan als PDF, mit Rückmeldefrist.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .FeedbackDate }}", "Frist für Rückmeldungen.", "03.07.26"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"FeedbackDate": "03.07.26", "PlanerName": samplePlanerName},
	},

	"draftEmailZPA.md.tmpl": {
		Description: "An die Prüfenden: die vorläufige Planung ist im ZPA sichtbar, mit Rückmeldefrist.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .FeedbackDate }}", "Frist für Rückmeldungen.", "03.07.26"),
			v("{{ .FromDate }}", "Beginn der Prüfungen der FK07.", "10.07.26"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"FeedbackDate": "03.07.26", "FromDate": "10.07.26", "PlanerName": samplePlanerName},
	},

	"exahmEmail.md.tmpl": {
		Description: "An alle Prüfenden: Aufruf, EXaHM-/SEB-Prüfungen frühzeitig per Ticket zu melden (Raumbedarf T-Bau).",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"PlanerName": samplePlanerName},
	},

	"exahmPortalEmail.md.tmpl": {
		Description: "An alle Prüfenden, solange die EXaHM/SEB-Abfrage des Semesters offen ist: Aufruf, EXaHM-/SEB-Prüfungen im Portal für Prüfende zu melden (Jira nur als Rückfallweg).",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Semester }}", "Semester der Abfrage.", "2027-SS"),
			v("{{ .PortalURL }}", "Link auf die Meldeseite im Portal.", "https://plexams.example/portal/2027-SS/exahm-seb"),
			v("{{ .Deadline }}", "Frist der Abfrage (leer ohne Frist).", "05.02.2027"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Semester": "2027-SS", "PortalURL": "https://plexams.example/portal/2027-SS/exahm-seb",
			"Deadline": "05.02.2027", "PlanerName": samplePlanerName,
		},
	},

	"examPlanningInfoEmail.md.tmpl": {
		Description: "An die/den Prüfende:n: welche ihrer/seiner Prüfungen wir planen (oder keine), mit Bitte um Besonderheiten/Constraints.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .Category }}", "\"withExams\" wenn wir Prüfungen planen, sonst leer/anderes.", "withExams"),
			v("{{ .FromDate }}", "Beginn des Prüfungszeitraums.", "10.07.26"),
			v("{{ .UntilDate }}", "Ende des Prüfungszeitraums.", "24.07.26"),
			v("{{ range .Exams }}", "Schleife über die geplanten Prüfungen.", "2 Prüfungen"),
			v("{{ .Ancode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ .Module }}", "Modulname.", "Datenbanken"),
			v("{{ constraintsText .Constraints }}", "Besonderheiten der Prüfung als Text (siehe Funktionen).", "EXaHM; Labor"),
			v("{{ .MeansHint }}", "Offene Abweichung zwischen den Hilfsmitteln im ZPA und unserer EXaHM/SEB-Planung als Satz; leer, wenn alles passt (Seite „Hilfsmittel ↔ EXaHM/SEB“).", "Wir planen die Prüfung als SEB-Prüfung, in den Hilfsmitteln steht aber nichts von einer digitalen Prüfung."),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":    map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"Category":   "withExams",
			"FromDate":   "10.07.26",
			"UntilDate":  "24.07.26",
			"PlanerName": samplePlanerName,
			"Exams": []any{
				map[string]any{
					"Ancode":      1234,
					"Module":      "Datenbanken",
					"Constraints": &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true, Lab: true}},
				},
				map[string]any{
					"Ancode":      1250,
					"Module":      "Software Engineering",
					"Constraints": (*model.Constraints)(nil),
					"MeansHint":   "In den Hilfsmitteln steht „digitale Prüfung“, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung.",
				},
			},
		},
	},

	"examMeansInquiryEmail.md.tmpl": {
		Description: "An die/den Prüfende:n: Rückfrage, weil die Hilfsmittel im ZPA nicht zu unserer EXaHM/SEB-Planung passen (einzeln von der Seite „Hilfsmittel ↔ EXaHM/SEB“).",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Ancode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ range .Means }}", "Schleife über die angekreuzten Hilfsmittel (leer, wenn keine eingetragen sind).", "2 Hilfsmittel"),
			v("{{ .ExtraMeans }}", "Zusatztext der/des Prüfenden zu den Hilfsmitteln, als reiner Text.", "Moodle-Prüfung"),
			v("{{ .Message }}", "Die Abweichung als Satz.", "In den Hilfsmitteln steht „digitale Prüfung“, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung."),
			v("{{ .Status }}", "Art der Abweichung: MISSING, COMPUTER, KIND_DIFFERS, NOT_IN_MEANS, NO_MEANS oder OK.", "MISSING"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":    map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"Module":     "Datenbanken",
			"Ancode":     1234,
			"Means":      []string{"nicht-programmierbarer Taschenrechner", "digitale Prüfung"},
			"ExtraMeans": "Moodle-Prüfung",
			"Status":     "MISSING",
			"Message":    "In den Hilfsmitteln steht „Moodle-Prüfung“ und „digitale Prüfung“, wir planen die Prüfung bisher aber weder als EXaHM- noch als SEB-Prüfung.",
			"PlanerName": samplePlanerName,
		},
	},

	"handicapEmailPlanned.md.tmpl": {
		Description: "An eine:n Studierende:n mit Nachteilsausgleich: in welchem Raum sie/er je Prüfung eingeplant ist.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .NTA.Name }}", "Name der/des Studierenden.", "Studi Beispiel"),
			v("{{ range .ExamsWithRoom }}", "Schleife über die eingeplanten Prüfungen mit Raum.", "1 Prüfung"),
			v("{{ .Date }}", "Datum der Prüfung.", "12.07.2026"),
			v("{{ .Time }}", "Uhrzeit der Prüfung.", "10:30"),
			v("{{ .Room.RoomName }}", "Raumname.", "R1.234"),
			v("{{ .Exam.ZpaExam.MainExamer }}", "Prüfende:r.", "Prof. Mustermann"),
			v("{{ .Exam.ZpaExam.Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Waiver }}", "Verzicht auf eigenen Raum (Text), sonst leer.", "(leer)"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"NTA":        map[string]any{"Name": "Studi Beispiel"},
			"PlanerName": samplePlanerName,
			"ExamsWithRoom": []any{
				map[string]any{
					"Date":   "12.07.2026",
					"Time":   "10:30",
					"Room":   map[string]any{"RoomName": "R1.234"},
					"Exam":   map[string]any{"ZpaExam": map[string]any{"MainExamer": "Prof. Mustermann", "Module": "Datenbanken"}},
					"Waiver": "",
				},
			},
		},
	},

	"handicapEmailRoomAlone.md.tmpl": {
		Description: "An eine:n Studierende:n mit Anspruch auf eigenen Raum: für welche Prüfungen ein extra Raum geplant wird.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .NTA.Name }}", "Name der/des Studierenden.", "Studi Beispiel"),
			v("{{ range .Exams }}", "Schleife über die betroffenen Prüfungen.", "1 Prüfung"),
			v("{{ .ZpaExam.MainExamer }}", "Prüfende:r.", "Prof. Mustermann"),
			v("{{ .ZpaExam.Module }}", "Modulname.", "Datenbanken"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"NTA":        map[string]any{"Name": "Studi Beispiel"},
			"PlanerName": samplePlanerName,
			"Exams": []any{
				map[string]any{"ZpaExam": map[string]any{"MainExamer": "Prof. Mustermann", "Module": "Datenbanken"}},
			},
		},
	},

	"invigilationEmail.md.tmpl": {
		Description: "An das Kollegium: Aufruf, die „Anforderungen an die Aufsichtenplanung“ im ZPA einzutragen, mit Hintergrundinfos.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .FeedbackDate }}", "Frist für die Eingabe der Anforderungen.", "03.07.26"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"FeedbackDate": "03.07.26", "PlanerName": samplePlanerName},
	},

	"invigilationMissingEmail.md.tmpl": {
		Description: "An eine:n Prüfende:n: Erinnerung, dass die Aufsichts-Anforderungen im ZPA noch fehlen (sonst volles Deputat).",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .Semester }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ .Minutes }}", "Volles Aufsichtsdeputat in Minuten.", "1200"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":    map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"Semester":   "Sommersemester 2026",
			"Minutes":    1200,
			"PlanerName": samplePlanerName,
		},
	},

	"invigilationsSecretariatEmail.md.tmpl": {
		Description: "An das Sekretariat: die Prüfungsplanung ist abgeschlossen und im ZPA hinterlegt, der Plan kann ausgehängt werden.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"SemesterName": "Sommersemester 2026", "PlanerName": samplePlanerName},
	},

	"kdpExahmEmail.md.tmpl": {
		Description: "An das KDP-Team: Übersicht der Räume mit EXaHM-/SEB-Prüfungen, nach Tag/Zeit und Raum, mit Platzaufteilung.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ range .Slots }}", "Schleife über die Slots (Tag/Zeit).", "1 Slot"),
			v("{{ .Date }}", "Datum des Slots.", "12.07.2026"),
			v("{{ .Time }}", "Uhrzeit des Slots.", "10:30"),
			v("{{ range .Rooms }}", "Schleife über die Räume eines Slots.", "1 Raum"),
			v("{{ .RoomName }}", "Raumname.", "T2.017"),
			v("{{ range .Exams }}", "Schleife über die Prüfungen eines Raums.", "1 Prüfung"),
			v("{{ .Ancode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ .Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Examer }}", "Prüfende:r.", "Prof. Mustermann"),
			v("{{ .Type }}", "Prüfungssystem (EXaHM oder SEB).", "EXaHM"),
			v("{{ .Seats }}", "Anzahl der Plätze (für plural).", "30"),
			v("{{ .Detail }}", "Zusatzinfo zur Prüfung.", "…"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"SemesterName": "Sommersemester 2026",
			"PlanerName":   samplePlanerName,
			"Slots": []any{
				map[string]any{
					"Date": "12.07.2026",
					"Time": "10:30",
					"Rooms": []any{
						map[string]any{
							"RoomName": "T2.017",
							"Exams": []any{
								map[string]any{"Ancode": 1234, "Module": "Datenbanken", "Examer": "Prof. Mustermann", "Type": "EXaHM", "Seats": 30, "Detail": "vollständig"},
							},
						},
					},
				},
			},
		},
	},

	"lbaRepeaterEmail.md.tmpl": {
		Description: "Interne Übersicht: von LBAs geplante Wiederholungsprüfungen mit Terminen und Aufsichten (Aufsichten in Cc).",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ range .Exams }}", "Schleife über die Prüfungen.", "1 Prüfung"),
			v("{{ .Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Examer.Name }}", "Name der/des Prüfenden (LBA).", "LB Beispiel"),
			v("{{ .Examer.Email }}", "E-Mail der/des Prüfenden.", "lb@hm.edu"),
			v("{{ .Date }}", "Termin (Datum).", "12.07.2026"),
			v("{{ .Time }}", "Termin (Uhrzeit), optional.", "10:30"),
			v("{{ range .Programs }}", "Schleife über die Studiengänge mit Anmeldezahlen.", "2 Studiengänge"),
			v("{{ .Name }} / {{ .Count }}", "Studiengangskürzel und Anmeldezahl.", "IF: 12"),
			v("{{ range .Invigilators }}", "Schleife über die geplanten Aufsichten.", "1 Aufsicht"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"SemesterName": "Sommersemester 2026",
			"PlanerName":   samplePlanerName,
			"Exams": []any{
				map[string]any{
					"Module": "Datenbanken",
					"Examer": map[string]any{"Name": "LB Beispiel", "Email": "lb@hm.edu"},
					"Date":   "12.07.2026",
					"Time":   "10:30",
					"Programs": []any{
						map[string]any{"Name": "IF", "Count": 12},
						map[string]any{"Name": "DE", "Count": 3},
					},
					"Invigilators": []any{
						map[string]any{"Name": "Prof. Aufsicht", "Email": "aufsicht@hm.edu"},
					},
				},
			},
		},
	},

	"newNTAEmail.md.tmpl": {
		Description: "An die Prüfenden: Info über eine:n Studierende:n mit neuem Nachteilsausgleich und dessen Auswirkung auf die Planung.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Student.Name }}", "Name der/des Studierenden.", "Studi Beispiel"),
			v("{{ .Student.ZpaStudent.Gender }}", "Geschlecht laut ZPA (nur wenn vorhanden).", "d"),
			v("{{ .Student.ZpaStudent.Email }}", "E-Mail laut ZPA.", "studi@hm.edu"),
			v("{{ .Student.Nta.From }}", "Datum des Nachteilsausgleichs.", "01.06.2026"),
			v("{{ .Student.Nta.Compensation }}", "Wortlaut des Nachteilsausgleichs.", "25% Zeitverlängerung"),
			v("{{ .Student.Nta.DeltaDurationPercent }}", "Prozentuale Zeitverlängerung.", "25"),
			v("{{ .Student.Nta.NeedsRoomAlone }}", "Braucht eigenen Raum (wahr/falsch).", "false"),
			v("{{ .Student.Nta.NeedsHardware }}", "Braucht besondere Hardware (wahr/falsch).", "false"),
			v("{{ range .Exams }}", "Schleife über die angemeldeten, geplanten Prüfungen.", "1 Prüfung"),
			v("{{ .Ancode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ .ZpaExam.Module }}", "Modulname.", "Datenbanken"),
			v("{{ .ZpaExam.MainExamer }}", "Prüfende:r.", "Prof. Mustermann"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Student": sampleNTAStudent{
				Name:       "Studi Beispiel",
				ZpaStudent: &sampleZpaStudent{Gender: "d", Email: "studi@hm.edu"},
				Nta:        sampleNta{From: "01.06.2026", Compensation: "25% Zeitverlängerung", DeltaDurationPercent: 25},
			},
			"PlanerName": samplePlanerName,
			"Exams": []any{
				map[string]any{"Ancode": 1234, "ZpaExam": map[string]any{"Module": "Datenbanken", "MainExamer": "Prof. Mustermann"}},
			},
		},
	},

	"publishedEmailExams.md.tmpl": {
		Description: "An Prüfende und Fachschaft: der Prüfungsplan ist im ZPA veröffentlicht (Räume folgen).",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{"PlanerName": samplePlanerName},
	},

	"publishedInvigilationPersonalEmail.md.tmpl": {
		Description: "An eine:n Prüfende:n: persönlicher Aufsichtenplan (PNG/ICS im Anhang) plus Transparenz-Statistik.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Fullname }}", "Voller Name der/des Prüfenden.", "Prof. Dr. Erika Mustermann"),
			v("{{ .NoOfInvigilators }}", "Anzahl der Aufsichten (für plural).", "5"),
			v("{{ .InvigilationInRooms }}", "Minuten Aufsicht in Räumen.", "600"),
			v("{{ .ReserveInvigilation }}", "Minuten Reserveaufsicht.", "120"),
			v("{{ .OtherContributions }}", "Anrechenbare Minuten (Beisitz etc.).", "90"),
			v("{{ .TodoPerInvigilator }}", "100%-Deputat in Minuten.", "1200"),
			v("{{ .MaxDeviation }}", "Minuten „zu wenig“ (Spanne).", "30"),
			v("{{ .MinDeviation }}", "Minuten „zu viel“ (Spanne).", "45"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":             map[string]any{"Fullname": "Prof. Dr. Erika Mustermann"},
			"NoOfInvigilators":    5,
			"InvigilationInRooms": 600,
			"ReserveInvigilation": 120,
			"OtherContributions":  90,
			"TodoPerInvigilator":  1200,
			"MaxDeviation":        30,
			"MinDeviation":        45,
			"PlanerName":          samplePlanerName,
		},
	},

	"publishedRoomsPersonalEmail.md.tmpl": {
		Description: "An eine:n Prüfende:n: die veröffentlichten Räume ihrer/seiner Prüfungen, mit Belegung, Reserve, NTAs und Mitnutzung.",
		Jira:        true,
		Variables: []emailTemplateVar{
			v("{{ .Teacher.Shortname }}", "Kürzel der/des Prüfenden.", "must"),
			v("{{ range .Exams }}", "Schleife über die Prüfungen.", "1 Prüfung"),
			v("{{ .Ancode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ .Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Date }}", "Datum.", "12.07.2026"),
			v("{{ .Time }}", "Uhrzeit.", "10:30"),
			v("{{ range .Rooms }}", "Schleife über die Räume einer Prüfung.", "1 Raum"),
			v("{{ .RoomName }}", "Raumname.", "R1.234"),
			v("{{ .Allocations }}", "Liste der Belegungszeilen (Studierende, Reserve, NTA).", "20 Studierende; +2 Reserve"),
			v("{{ range .SharedWith }}", "Schleife über mitnutzende Prüfungen.", "1 Prüfung"),
			v("{{ .ExamHeader }}", "Überschrift der mitnutzenden Prüfung.", "1250. Software Engineering"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Teacher":    map[string]any{"Shortname": "must"},
			"PlanerName": samplePlanerName,
			"Exams": []any{
				map[string]any{
					"Ancode": 1234, "Module": "Datenbanken", "Date": "12.07.2026", "Time": "10:30",
					"Rooms": []any{
						map[string]any{
							"RoomName":    "R1.234",
							"Allocations": []string{"20 Studierende", "+2 Reserve"},
							"SharedWith": []any{
								map[string]any{"ExamHeader": "1250. Software Engineering (Prof. Kollege)", "Allocations": []string{"10 Studierende"}},
							},
						},
					},
				},
			},
		},
	},

	"roomRequestEmail.md.tmpl": {
		Description: "An das Gebäudemanagement: Raumanforderung mit Tagen und Zeiten (inkl. Vor-/Nachlauf).",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ range .Rooms }}", "Schleife über die Räume.", "1 Raum"),
			v("{{ .Room }}", "Raumname.", "R1.234"),
			v("{{ range .Days }}", "Schleife über die Tage eines Raums.", "1 Tag"),
			v("{{ .Date }}", "Datum.", "12.07.2026"),
			v("{{ range .Times }}", "Schleife über die Zeitfenster eines Tages.", "1 Zeit"),
			v("{{ .From }} / {{ .Until }}", "Beginn und Ende des Zeitfensters.", "10:15 – 12:00"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: roomOccupancySample(),
	},

	"roomRequestChangesEmail.md.tmpl": {
		Description: "An das Gebäudemanagement: nur die Änderungen seit der letzten Raumanforderung (neu, geänderte Zeiten, nicht mehr benötigt).",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ if .Added }} / {{ range .Added }}", "Zusätzlich benötigte Räume (je Raum → Tage → Zeiten).", "1 Raum"),
			v("{{ if .Changed }} / {{ range .Changed }}", "Räume mit geänderten Zeiten.", "1 Raum"),
			v("{{ if .Cancelled }} / {{ range .Cancelled }}", "Nicht mehr benötigte Räume und Zeiten.", "1 Raum"),
			v("{{ .Room }}", "Raumname.", "R1.234"),
			v("{{ range .Days }}", "Schleife über die Tage eines Raums.", "1 Tag"),
			v("{{ .Date }}", "Datum.", "12.07.2026"),
			v("{{ range .Times }}", "Schleife über die Zeitfenster eines Tages.", "1 Zeit"),
			v("{{ .From }} / {{ .Until }}", "Beginn und Ende des Zeitfensters.", "08:15 – 10:45"),
			v("{{ .OldFrom }} / {{ .OldUntil }}", "Nur bei geänderten Zeiten: das bisher angefragte Zeitfenster.", "08:15 – 10:15"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: roomRequestChangesSample(),
	},

	"roomsSecretariatEmail.md.tmpl": {
		Description: "An das Sekretariat: die eingeplanten Räume mit Belegungszeiten, zum Abgleich mit dem ZPA.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .SemesterName }}", "Semesterbezeichnung.", "Sommersemester 2026"),
			v("{{ range .Rooms }}", "Schleife über die Räume.", "1 Raum"),
			v("{{ .Room }}", "Raumname.", "R1.234"),
			v("{{ range .Days }}", "Schleife über die Tage eines Raums.", "1 Tag"),
			v("{{ .Date }}", "Datum.", "12.07.2026"),
			v("{{ range .Times }}", "Schleife über die Zeitfenster eines Tages.", "1 Zeit"),
			v("{{ .From }} / {{ .Until }}", "Beginn und Ende des Zeitfensters.", "10:15 – 12:00"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: roomOccupancySample(),
	},

	"unplannedExamEmail.md.tmpl": {
		Description: "An die/den Prüfende:n einer nicht von uns geplanten Prüfung: die Anmeldedaten im Anhang.",
		Jira:        false,
		Variables: []emailTemplateVar{
			v("{{ .Exam.MainExamer }}", "Prüfende:r (Name aus den Primuss-Daten).", "Prof. Mustermann"),
			v("{{ .Exam.AnCode }}", "Ancode (Prüfungsnummer).", "1234"),
			v("{{ .Exam.Module }}", "Modulname.", "Datenbanken"),
			v("{{ .Exam.Program }}", "Studiengangskürzel.", "IF"),
			v("{{ .PlanerName }}", "Name der/des Planenden (Unterschrift).", samplePlanerName),
		},
		Sample: map[string]any{
			"Exam":       map[string]any{"MainExamer": "Prof. Mustermann", "AnCode": 1234, "Module": "Datenbanken", "Program": "IF"},
			"PlanerName": samplePlanerName,
		},
	},
}

// roomOccupancySample is the shared preview data for the room-request / rooms-secretariat
// mails, which use the same {Rooms -> Days -> Times} shape.
func roomRequestChangesSample() map[string]any {
	room := func(name, from, until, oldFrom, oldUntil string) []any {
		return []any{map[string]any{
			"Room": name,
			"Days": []any{map[string]any{
				"Date": "Mo, 12.07.2026",
				"Times": []any{map[string]any{
					"From": from, "Until": until, "OldFrom": oldFrom, "OldUntil": oldUntil,
				}},
			}},
		}}
	}
	return map[string]any{
		"SemesterName": "Sommersemester 2026",
		"PlanerName":   samplePlanerName,
		"Added":        room("R1.049", "13:15", "15:45", "", ""),
		"Changed":      room("R1.006", "08:15", "10:45", "08:15", "10:15"),
		"Cancelled":    room("R1.046", "10:45", "13:15", "", ""),
	}
}

func roomOccupancySample() map[string]any {
	return map[string]any{
		"SemesterName": "Sommersemester 2026",
		"PlanerName":   samplePlanerName,
		"Rooms": []any{
			map[string]any{
				"Room": "R1.234",
				"Days": []any{
					map[string]any{
						"Date":  "12.07.2026",
						"Times": []any{map[string]any{"From": "10:15", "Until": "12:00"}},
					},
				},
			},
		},
	}
}
