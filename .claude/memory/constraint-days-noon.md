---
name: constraint-days-noon
description: Excluded/possible days of exam constraints are stored at 12:00 local — compare by calendar date, never by instant
metadata:
  type: project
---

The GUI stores `excludeDays` / `possibleDays` of an exam constraint at **noon** local time
(`2027-01-25 12:00+01`), so no time-zone shift can move them to the neighbouring date.
Compare them **by date** (`sameDate(day.In(time.Local), t.In(time.Local))`), never with
`Equal(midnight)`.

Found 2026-12-10 (Michael: Kryptographie lay in an excluded week, validation silent):
`ValidateConstraints` compared with local midnight, so no excluded day was ever reported
(16 exams with excluded days in 2026-WS, all at 12:00) and every exam with possible days
would have been. Fixed in v5.44.1 (`plexams/validate.go`, test `validate_days_test.go`).
The generator (`getSlotsForDay`/`removeSlotsForDay`, day+month) was always right.
Also remember: the generator reads constraints from the **assembled** exams — after a new
constraint, re-assemble before generating ([[terminplan-generator-design]]).
