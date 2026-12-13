---
name: exam-time-change-undo
description: Manual exam moves are recorded in exam_time_change (old + new time and lock) and can be undone from /plan/exams; why not the mutation log, what is not recorded (2026-12-13)
metadata:
  type: project
---

Since 2026-12-13 `setExamTime` and `fixExamTime` record every change of time or lock in
`exam_time_change` (migration 00023): old and new start time, old and new lock, user,
operation. `examTimeChanges(limit)` lists them (default 20), `undoExamTimeChange(id)`
puts the exam back -- old time with exactly the old lock, or out of the plan when it had
none. The GUI shows them on `/plan/exams` under „Letzte Änderungen von Hand".

**Why a table of its own:** the mutation log keeps only the call arguments, i.e. the new
time, never the old one. Asked for by the co-planner after a scare that they had moved
exams by accident (the mutation log showed they had not).

**Rules:**
- An undo is a change of its own (`undoes_id`), the reverted one gets `undone_at`. Undoing
  the undo is a redo.
- Refused (INVALID_INPUT) when the exam no longer sits where the change put it -- an undo
  must not silently throw away a later move. `undoable` in the list says the same.
- `MarkExamTimeChangeUndone` is a conditional update, so of two concurrent undos only one
  wins; a failed restore clears the mark again.
- Not recorded: the generator (whole-plan rewrite, has its dry run), `setExamLocked` alone,
  external exams (`setExternalExamTime`). Followers move with their host via
  `syncFollowers`, the record is only for the host.
- Recording is best effort (logged on failure): the move itself has happened.

Related: [[mutation-log]] if present; GUI side in the GUI memory is not needed, the
component is `src/lib/exam/ExamTimeChanges.svelte`.
