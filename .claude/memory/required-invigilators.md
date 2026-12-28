---
name: required-invigilators
description: "Constraint requiredInvigilators: people who must invigilate an exam in any of its rooms; resolved to a room in every invigilation run, restricts the schedule generator (2026-12-28)"
metadata:
  type: project
---

Built 2026-12-28 on the planner's request: a lecturer (LBA) is responsible for an exam and
a professor of the same field shall invigilate it. Any room of the exam will do.

- Column `exam_constraint.required_invigilators int[]` (migration 00028), ZPA teacher ids
  without a foreign key. All logic is in `plexams/required_invigilators.go`.
- **Not** a `pre_planned_invigilation`: that one is keyed by (time, room) and makes the
  generator fail once the exam moves. The requirement is resolved anew in every run
  (`requiredRoomAssignments`): a matching of people to rooms, ordinary rooms before NTA
  rooms, then most students; pre-planned and self-invigilation rooms are left alone; two
  exams at the same time can be met by one duty in a shared room.
- The result is `Problem.Fixed` plus `Problem.Required`, so that it is not stored as
  `pre_planned`. Requirements that cannot be met end the run with one INVALID_INPUT error
  naming all of them (`checkRequiredFeasible` runs the ordinary hard rules on the fixed
  positions).
- **Self-invigilations give way** (`roomsTakenFromExaminers`, 2026-12-28): the main examiner
  of a single-room exam is put there automatically, which used to block that room ("kein
  Raum frei"). Now a room goes to the planner's choice if it is pre-planned, or if an exam
  has at least as many required people as rooms. Self-invigilations also respect the time
  windows now, not only the excluded days. Before, a pre-planned duty in a self-invigilation
  room was silently not saved.
- Someone who owes no more duties (contributed enough, free semester) is normally not in
  the pool; if required they are, for that duty only.
- **Schedule generator:** `restrict` narrows the allowed slots to when the person is
  available, `separations` + `examplan.Problem.AddHardConflicts` keep exams apart that need
  the same person (their own ones included). `SetHardSeparations` alone does nothing for a
  pair without common students: it only applies to pairs already in `hardConf`.
- Validation: `validateRequiredInvigilators` (constraints report, planned times) and
  `validateRequiredAssigned` (invigilation-constraints report).
- Follower exams (`sameTimeAndRoomAs`) cannot have it; enter it at the host.
- `syncPreplanGroupZPAConstraints` replaces the whole constraints record of a connected
  exam; it now carries the required invigilators over. Other ZPA-only constraints
  (online, planWithoutRegs, exclude days, ...) are still dropped there.

Verified on a clone of production (2026-WS): two required people each in a room of their
own, 0 hard violations in a schedule dry run.

GUI side: [[gui/required-invigilators]]. Related: [[exam-follower-constraint]],
[[ignore-joint-slots]].
