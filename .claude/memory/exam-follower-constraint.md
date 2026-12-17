---
name: exam-follower-constraint
description: "Constraints planWithoutRegs + sameTimeAndRoomAs (follower exam takes host's time and rooms); where the sync hooks sit and what was found on the way (2026-11-30)"
metadata:
  type: project
---

Built 2026-11-30 for a forgotten second ZPA exam (same module, reversed examiner
order) without Primuss registrations that must be written together with the first one
and published to the ZPA with the same room and invigilator.

**Two constraints** (columns on `exam_constraint`, migration 00015):
- `planWithoutRegs` — the exam schedule generator normally skips our own exams with
  `StudentRegsCount == 0` (`examplan_build.go`); this keeps the exam in. It gets a room
  only with `additionalSeats`.
- `sameTimeAndRoomAs = host` — the exam is a *follower* (`plexams/exam_followers.go`).
  Never a unit in the generator, never seated by the room solver. Its plan entry mirrors
  the host's (time, Locked, PhaseFixed); its planned rooms are copies of the host's rooms
  without students (NTA-alone rooms excluded, one row per room name, follower's own
  duration). FK `on delete set null (same_time_and_room_as)` clears only the link.
- Rules (`checkFollowerConstraint`): no self, no chains (a follower cannot be a host and
  vice versa), host must be an assembled exam not `notPlannedByMe`. `SetExamTime` /
  `SetExamLocked` on a follower are refused (INVALID_INPUT).

**Where the time sync runs** (`syncFollowers` = log-only wrapper): AddConstraints,
SetExamTime, SetExamLocked, end of a written generation run, ResetExamSchedule,
Fix/UnfixExamRoomsPhase, preplan fix/connect/disconnect. Joint import only touches
external exams, so no hook there. If a new code path writes plan entries of own exams,
add the hook — `ValidateConstraints` (`validateFollowers`) reports drift (time, room set,
follower with registrations; warns about ignored time constraints on the follower).

**Rooms**: `withFollowerRooms` appends the copies before the single
`ReplacePlannedRooms` call, after syncing plan entries (planned_room FKs plan_entry).
`buildRoomPlanProblem` reads followers from the LIVE constraints, not from
`exam.Constraints` — that comes from the assembled-exam cache and is stale until
"Prüfungen aufbereiten" runs again (still true for additionalSeats etc.).

**Downstream needs nothing**: shared rooms are normal (validation sums students per
room, invigilation generation keys rooms by name → one invigilator per room), and
`UploadPlan` looks invigilators up by (time, room), so host and follower get the same one.

**Found on the way** (separate fix commits):
- `invigilation_generate.go` appended `model.Invigilation` values while the typed
  `ReplaceAll` wants pointers → every non-dry `assignInvigilations` failed since the PG
  port. Unnoticed because SS 2026 invigilations were still generated under MongoDB.
- `UploadPlan` dereferenced a nil invigilator (room without invigilation) → now an error.
- E2E on a prod clone could not run the ZPA dry run: `SetZPA` loads teachers eagerly
  and the dev host gets 403 from the ZPA (see dev-host notes).

Constraints CSV gained two trailing columns; `csvDataset.MinColumns` lets older files
without them still import. GUI side: [[gui/exam-follower-constraint]].

**Double registrations (2026-12-17, Michael, 352 EXaHM + 353 same exam other SPO):** the
follower had 2 registrations, both also registered at the host. Three validators reported
errors although those students do have a seat (with the host, same room, same time):
`validateFollowers` ("hat selbst N Anmeldungen"), `ValidateConflicts` (same-slot conflict)
and `ValidateRoomsPerExam` ("keinen Platz"). Now `splitFollowerRegs` separates students
registered at the host too (→ info) from follower-only students (→ still an error, they
really get no seat); host/follower is an allowed pair in the conflict check; a follower's
students count as seated in the host's rooms. Michael had asked for a checkbox "doppelte
Anmeldungen ignorieren" — not needed, the rule is always right. Michael's other attempts:
`sameSlot` put the non-EXaHM exam into the R-building (separate room, as designed), and an
allowed-rooms constraint T3.016 failed the hard rule (non-EXaHM/SEB exam in a booked EXaHM room).
