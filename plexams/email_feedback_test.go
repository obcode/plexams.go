package plexams

import (
	"testing"
	"time"
)

func TestFeedbackDate(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 30, 0, 0, time.Local)

	got, err := feedbackDate(nil, now)
	if err != nil || got != "18.12.26" {
		t.Fatalf("default: got %q, %v; want 18.12.26", got, err)
	}

	later := time.Date(2027, 1, 8, 12, 0, 0, 0, time.Local)
	if got, err := feedbackDate(&later, now); err != nil || got != "08.01.27" {
		t.Fatalf("chosen: got %q, %v; want 08.01.27", got, err)
	}

	today := time.Date(2026, 12, 11, 0, 0, 0, 0, time.Local)
	if got, err := feedbackDate(&today, now); err != nil || got != "11.12.26" {
		t.Fatalf("today: got %q, %v; want 11.12.26", got, err)
	}

	past := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	if _, err := feedbackDate(&past, now); err == nil {
		t.Fatal("a date in the past must be refused")
	}
}

func TestDefaultFeedbackDateIsNoonInSevenDays(t *testing.T) {
	now := time.Date(2026, 12, 11, 23, 59, 0, 0, time.Local)
	want := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	if got := defaultFeedbackDate(now); !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
