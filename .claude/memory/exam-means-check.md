---
name: exam-means-check
description: Hilfsmittel (ZPA aids) compared with the EXaHM/SEB marking since 2026-12-22 -- rules in plexams/meanscheck, phase-0 step examMeansChecked, inquiry mail, nightly "aids arrived" notice
metadata:
  type: project
---

Wish of the planners (2026-12-22): the aids are fixed in the first weeks of the semester,
long before the registrations; a "digitale Prüfung" in the aids that is planned on paper
was noticed too late in 2026-WS. Built on top of [[cover-pages]] (the aids come with the
regular ZPA exam import).

- **Rules** (`plexams/meanscheck`, pure + table tests): catalogue names and free text are
  scanned; EXaHM > SEB (SEB, Safe Exam Browser, HMEB, Moodle) > digital > computer
  (laptop, PC, "Computer; alle eigenen"). Both EXaHM and SEB named -> DIGITAL (either
  marking fits). A match preceded in the same clause by kein*/ohne/nicht does not count
  ("keine elektronischen Hilfsmittel"). "Rechner" is NOT a pattern (Taschenrechner).
  Go's `\b` is ASCII-only -- fine for these words.
- **Marking = constraints only** (`roomConstraints.exahm/seb`). Connecting a pre-planned
  exam copies its kind there. A first version fell back to the pre-plan kind when both
  flags were off -- that made "Papier" impossible to set; now the pre-plan kind is only a
  hint (`preplanDiffers`).
- **Status**: MISSING / COMPUTER / KIND_DIFFERS / NOT_IN_MEANS are deviations; NO_MEANS
  (marked, nothing entered) is not. `open` = planned (toPlan and not notPlannedByMe) +
  deviation + no valid acceptance.
- **Stored** (table `exam_means_check`, migration 00026): only decisions -- acceptance
  with note and a fingerprint of aids + marking kind (changes -> `stale`, open again),
  and the last inquiry. Everything else is computed on read.
- **API**: query `examMeansCheck`, mutations `acceptExamMeansCheck`,
  `removeExamMeansCheckAcceptance`, `setExamMeansMarking(ancode, EXAHM|SEB|NONE)` (sets
  both flags; `exahm`/`seb` only ever set their own), subscription
  `sendEmailExamMeansInquiry(ancode, run)` (repeatable, reply by mail, template
  `examMeansInquiryEmail.md.tmpl`).
- **Phase 0**: auto condition `examMeansChecked` after `sebExahmZpaConnected` = aids exist
  and nothing open. Open deviations also go into the exam-planning info mail
  (`ExamPlanningMailExam.meansHint`, "Bitte prüfen").
- **Nightly sync**: counts exams with aids before the exam import; 0 -> >0 means the
  examers have entered them -> section + subject "Phase 0 kann starten". Open deviations
  are listed only when the exams changed that night, so they do not repeat daily. Only the
  ACTIVE semester is synced (see [[nightly-autosync-zpa-anny]]).
- First run against production 2026-12-18: 8 open (3 own-laptop exams, 2 digital/SEB not
  marked, 3 marked EXaHM/SEB with paper aids).
