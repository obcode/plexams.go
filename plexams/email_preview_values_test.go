package plexams

import (
	"reflect"
	"testing"
	"time"
)

func TestWithSemesterValues(t *testing.T) {
	from := time.Date(2027, 1, 25, 0, 0, 0, 0, time.Local)
	until := time.Date(2027, 2, 12, 0, 0, 0, 0, time.Local)
	v := previewSemesterValues{
		semester:     "2026-WS",
		planerName:   "Prüfungsplanung FK07",
		from:         &from,
		until:        &until,
		lastExamDay:  &until,
		feedbackDate: time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local),
	}
	sample := map[string]any{
		"FromDate":     "10.07.2026",
		"ToDate":       "24.07.2026",
		"FeedbackDate": "03.07.26",
		"PlanerName":   "Prof. Dr. Max Planer",
		"Module":       "Algorithmen",
	}
	got := withSemesterValues(sample, v)
	want := map[string]any{
		"FromDate":     "25.01.2027",
		"ToDate":       "12.02.2027",
		"FeedbackDate": "18.12.26",
		"PlanerName":   "Prüfungsplanung FK07",
		"Module":       "Algorithmen",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if sample["FromDate"] != "10.07.2026" {
		t.Fatal("the catalog sample must not be modified")
	}
	if _, added := got.(map[string]any)["Semester"]; added {
		t.Fatal("keys the sample does not have must not be added")
	}
}

func TestWithSemesterValuesKeepsSamplesWithoutSemester(t *testing.T) {
	sample := map[string]any{"FromDate": "10.07.2026", "PlanerName": "Prof. Dr. Max Planer"}
	got := withSemesterValues(sample, previewSemesterValues{})
	if !reflect.DeepEqual(got, sample) {
		t.Fatalf("without semester config the sample must stay: %v", got)
	}

	type view struct{ PlanerName string }
	typed := view{"x"}
	if withSemesterValues(typed, previewSemesterValues{planerName: "y"}) != typed {
		t.Fatal("typed samples stay unchanged")
	}
}
