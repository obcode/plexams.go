// Package joint holds the pure MUC.DAI CSV import parsing: turning a raw CSV export (of
// varying encoding and delimiter) into db.JointExam records grouped by program. The
// plexams package does the surrounding I/O (replacing collections, generating exams); this
// parser is I/O-free and unit-tested (mirrors plexams/primuss).
package joint

import (
	"encoding/csv"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/obcode/plexams.go/plexams/apierr"

	"github.com/obcode/plexams.go/db"
	"github.com/rs/zerolog/log"
)

// columns maps the (normalized) CSV header names to the db.JointExam fields.
var columns = map[string]string{
	"nr":               "ancode",
	"modulname":        "module",
	"prüfungsform":     "examType",
	"pruefungsform":    "examType",
	"bewertung":        "grading",
	"dauer":            "duration",
	"erstpruefender":   "mainExamer",
	"erstprüfender":    "mainExamer",
	"zweitpruefender":  "secondExamer",
	"zweitprüfender":   "secondExamer",
	"istwiederholung":  "isRepeater",
	"studiengruppe":    "program",
	"prüfungsplanung":  "planer",
	"pruefungsplanung": "planer",
}

// examListColumnNames are the columns of a faculty's exam list in their usual order.
var examListColumnNames = []string{
	"Nr", "Modulname", "Prüfungsform", "Bewertung", "Dauer", "Erstpruefender",
	"Zweitpruefender", "IstWiederholung", "Studiengruppe", "Prüfungsplanung",
}

// ExamListColumns are the columns of a faculty's exam list, as named in the messages.
var ExamListColumns = strings.Join(examListColumnNames, ", ")

// ExamListColumnNames returns the columns of a faculty's exam list in their usual order.
func ExamListColumnNames() []string {
	return append([]string(nil), examListColumnNames...)
}

// headerFields splits the first line of a CSV with the delimiter auto-detected and returns
// its normalized column names. It works on the raw line, so it also recognizes a
// semicolon-separated file that a comma-only reader would see as one column.
func headerFields(csvText string) map[string]bool {
	if !utf8.ValidString(csvText) {
		csvText = latin1ToUTF8(csvText)
	}
	csvText = strings.TrimPrefix(csvText, "\ufeff")
	firstLine := csvText
	if i := strings.IndexAny(csvText, "\r\n"); i >= 0 {
		firstLine = csvText[:i]
	}
	fields := make(map[string]bool)
	for _, h := range strings.Split(firstLine, string(detectDelimiter(firstLine))) {
		fields[normalizeHeader(strings.Trim(strings.TrimSpace(h), `"`))] = true
	}
	return fields
}

// IsExamListHeader reports whether the CSV's header is that of a faculty's exam list
// (the file ParseCSV reads): it has the columns Nr and Modulname.
func IsExamListHeader(csvText string) bool {
	f := headerFields(csvText)
	return f["nr"] && f["modulname"]
}

// IsLinksBackupHeader reports whether the CSV's header is that of the joint-links backup
// (the dataset CSV "joint-links"): it has the columns program, primussAncode and kind.
func IsLinksBackupHeader(csvText string) bool {
	f := headerFields(csvText)
	return f["program"] && f["primussancode"] && f["kind"]
}

// ErrNotAnExamList is ParseCSV's answer to a joint-links backup.
var ErrNotAnExamList = apierr.New(apierr.CodeInvalidInput,
	"Das ist eine Sicherung der Verknüpfungen, keine Prüfungsliste einer Fakultät. "+
		"Bitte im Bereich „Verknüpfungen sichern oder einlesen“ über „Verknüpfungen einlesen“ einlesen.")

// ErrNotALinksBackup is the joint-links import's answer to a faculty's exam list.
var ErrNotALinksBackup = apierr.New(apierr.CodeInvalidInput,
	"Das ist eine Prüfungsliste einer Fakultät, keine Sicherung der Verknüpfungen. "+
		"Bitte oben rechts über „Prüfungsliste einer Fakultät importieren“ einlesen.")

// ParseCSV parses the CSV text (comma/semicolon/tab auto-detected, ISO-8859-1 tolerated)
// into db.JointExam grouped by program (Studiengruppe). Rows without a numeric Nr or a
// program are skipped; the file must have the 'Nr' and 'Studiengruppe' columns.
func ParseCSV(csvText string) (map[string][]*db.JointExam, error) {
	// MUC.DAI files are often ISO-8859-1; decode to UTF-8 if not already valid.
	if !utf8.ValidString(csvText) {
		csvText = latin1ToUTF8(csvText)
	}
	csvText = strings.TrimPrefix(csvText, "\ufeff") // strip BOM
	if IsLinksBackupHeader(csvText) {
		return nil, ErrNotAnExamList
	}
	firstLine := csvText
	if i := strings.IndexAny(csvText, "\r\n"); i >= 0 {
		firstLine = csvText[:i]
	}
	delim := detectDelimiter(firstLine)

	reader := csv.NewReader(strings.NewReader(csvText))
	reader.Comma = delim
	reader.FieldsPerRecord = -1
	// NB: do NOT set TrimLeadingSpace — with a whitespace delimiter (tab) it collapses
	// empty fields between two tabs, shifting all later columns. Field values are
	// trimmed in get() anyway.

	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("Die Datei ist keine lesbare CSV-Datei (%v). Bitte die Datei als CSV exportieren und erneut hochladen.", err)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("Die Datei enthält nur die Kopfzeile oder ist leer.")
	}

	// header -> column index (tolerating mongoimport type suffixes like ".int32()")
	field2col := make(map[string]int)
	for i, h := range rows[0] {
		key := normalizeHeader(h)
		if field, ok := columns[key]; ok {
			field2col[field] = i
		}
	}
	var missing []string
	if _, ok := field2col["ancode"]; !ok {
		missing = append(missing, "„Nr“ (Primuss-Ancode)")
	}
	if _, ok := field2col["program"]; !ok {
		missing = append(missing, "„Studiengruppe“")
	}
	if len(missing) > 0 {
		verb := "fehlen die Spalten"
		if len(missing) == 1 {
			verb = "fehlt die Spalte"
		}
		return nil, apierr.Newf(apierr.CodeInvalidInput,
			"In der Datei %s %s. Erwartet wird eine Prüfungsliste einer Fakultät mit den Spalten %s.",
			verb, strings.Join(missing, " und "), ExamListColumns)
	}

	get := func(row []string, field string) string {
		if col, ok := field2col[field]; ok && col < len(row) {
			return strings.TrimSpace(row[col])
		}
		return ""
	}

	byProgram := make(map[string][]*db.JointExam)
	for _, row := range rows[1:] {
		ancodeStr := get(row, "ancode")
		program := get(row, "program")
		if ancodeStr == "" || program == "" {
			continue
		}
		ancode, err := strconv.Atoi(ancodeStr)
		if err != nil {
			log.Debug().Str("nr", ancodeStr).Msg("skipping MUC.DAI row with non-numeric Nr")
			continue
		}
		duration, _ := strconv.Atoi(get(row, "duration"))
		byProgram[program] = append(byProgram[program], &db.JointExam{
			PrimussAncode:  ancode,
			Module:         get(row, "module"),
			ExamType:       get(row, "examType"),
			Grading:        get(row, "grading"),
			Duration:       duration,
			MainExamer:     get(row, "mainExamer"),
			SecondExamer:   get(row, "secondExamer"),
			IsRepeaterExam: get(row, "isRepeater"),
			Program:        program,
			Planer:         get(row, "planer"),
		})
	}
	return byProgram, nil
}

// headerTypeSuffix matches a mongoimport type suffix, e.g. ".int32()" in "Nr.int32()" or
// ".string()" in "Modulname.string()".
var headerTypeSuffix = regexp.MustCompile(`\.\w+\(\)\s*$`)

// normalizeHeader lowercases a header and strips a mongoimport type suffix, so both "Nr"
// and "Nr.int32()" map to "nr".
func normalizeHeader(h string) string {
	h = headerTypeSuffix.ReplaceAllString(strings.TrimSpace(h), "")
	return strings.ToLower(strings.TrimSpace(h))
}

// latin1ToUTF8 decodes ISO-8859-1 bytes to a UTF-8 string (each byte is a code point).
func latin1ToUTF8(s string) string {
	runes := make([]rune, 0, len(s))
	for _, b := range []byte(s) {
		runes = append(runes, rune(b))
	}
	return string(runes)
}

// detectDelimiter picks the most frequent of ';' '\t' ',' in the header line.
func detectDelimiter(headerLine string) rune {
	semicolons := strings.Count(headerLine, ";")
	tabs := strings.Count(headerLine, "\t")
	commas := strings.Count(headerLine, ",")
	switch {
	case semicolons >= commas && semicolons >= tabs && semicolons > 0:
		return ';'
	case tabs >= commas && tabs > 0:
		return '\t'
	default:
		return ','
	}
}
