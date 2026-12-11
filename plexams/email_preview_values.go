package plexams

import "time"

// previewSemesterValues are the values of the active semester the template preview uses
// instead of the catalog's samples: the exam period, the planner's name, the default
// feedback deadline and the semester. Everything else (recipients, exams, rooms) stays
// sample data -- a preview has no recipient.
type previewSemesterValues struct {
	semester     string
	planerName   string
	from, until  *time.Time
	lastExamDay  *time.Time
	feedbackDate time.Time
}

func (p *Plexams) previewSemesterValues() previewSemesterValues {
	v := previewSemesterValues{semester: p.semester, feedbackDate: p.DefaultFeedbackDate()}
	if p.planer != nil {
		v.planerName = p.planer.Name
	}
	if c := p.semesterConfig; c != nil {
		from, until := c.From, c.Until
		v.from, v.until = &from, &until
		if n := len(c.Days); n > 0 && c.Days[n-1] != nil {
			last := c.Days[n-1].Date
			v.lastExamDay = &last
		}
	}
	return v
}

// withSemesterValues returns sample with the keys it shares with the active semester
// replaced by the real values. Dates keep the sample's format, because the senders differ:
// most write "02.01.06", the registration list "02.01.2006". Samples that are not a flat
// map (the typed views of the report mails) are returned unchanged.
func withSemesterValues(sample any, v previewSemesterValues) any {
	m, ok := sample.(map[string]any)
	if !ok {
		return sample
	}
	out := make(map[string]any, len(m))
	for k, val := range m {
		out[k] = val
	}
	setString := func(key, value string) {
		if _, has := out[key]; has && value != "" {
			out[key] = value
		}
	}
	setDate := func(key string, t *time.Time) {
		old, has := out[key].(string)
		if !has || t == nil {
			return
		}
		layout := "02.01.06"
		if len(old) == len("02.01.2006") {
			layout = "02.01.2006"
		}
		out[key] = t.In(time.Local).Format(layout)
	}
	setString("PlanerName", v.planerName)
	setString("Semester", v.semester)
	setDate("FromDate", v.from)
	setDate("UntilDate", v.until)
	setDate("ToDate", v.lastExamDay)
	setDate("FeedbackDate", &v.feedbackDate)
	return out
}
