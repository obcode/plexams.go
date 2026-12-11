package plexams

import (
	"time"

	"github.com/obcode/plexams.go/plexams/apierr"
)

// defaultFeedbackDays is how long the recipients of a mail with a feedback deadline
// (draft plan, invigilation requirements) get when the planner does not choose a date.
const defaultFeedbackDays = 7

// DefaultFeedbackDate is the feedback deadline proposed for a mail sent today.
func (p *Plexams) DefaultFeedbackDate() time.Time {
	return defaultFeedbackDate(time.Now())
}

func defaultFeedbackDate(now time.Time) time.Time {
	y, m, d := now.In(time.Local).AddDate(0, 0, defaultFeedbackDays).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local)
}

// feedbackDate resolves the deadline a mail announces: the planner's choice, or the
// default without one. A date before today is refused -- nobody can answer in the past.
func feedbackDate(chosen *time.Time, now time.Time) (string, error) {
	if chosen == nil {
		return defaultFeedbackDate(now).Format("02.01.06"), nil
	}
	day := chosen.In(time.Local)
	y, m, d := now.In(time.Local).Date()
	if day.Before(time.Date(y, m, d, 0, 0, 0, 0, time.Local)) {
		return "", apierr.Newf(apierr.CodeInvalidInput,
			"Die Rückmeldefrist %s liegt in der Vergangenheit.", day.Format("02.01.2006"))
	}
	return day.Format("02.01.06"), nil
}
