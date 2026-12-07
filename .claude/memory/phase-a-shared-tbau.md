---
name: phase-a-shared-tbau
description: "EXaHM/SEB phase (2026-12-04): shared physical T-Bau pool, SEB overflow capped by R-Bau, tbauReductionPercent, EXaHM never left over, detailed report + saved room proposal (generated pre_planned_room)"
metadata:
  node_type: memory
  type: project
---

Done 2026-12-04. Supersedes the capacity model in [[two-phase-exahm-seb]] and the
"SEB uncapped" part of [[phase-a-overflow-fix]].

**What was wrong.** Every T-Bau room is flagged EXaHM *and* SEB. `annyBookedByTime` put such
a room into both `exahmSeats` and `sebSeats`, the solver capped EXaHM against the one and
left SEB uncapped against the other, and nothing compared the sum with the physical seats.
Result on the real plan: 158 seats on 120 booked ones at one start time, reported as fine
(`TbauUsage` capped with `minInt`, and the GUI tested the `hardViolations` list with `> 0`).

**Model now (phase A only, `Problem.SetSharedTbau(rbauSebSeats)`).**
- `Slot.TbauSeats` = physical usable seats, each room once. The rooms both kinds can use are
  `ExahmSeats + SebSeats - TbauSeats`. `SebTbauCap(slot, exahmUsed)`: EXaHM fills EXaHM-only
  rooms first, then the shared ones; SEB gets the rest.
- SEB that does not fit overflows to the R-Bau labs, hard-capped by `nonAnnySebSeats`.
  Beyond that the SEB exam is infeasible there → it is the SEB exam that stays unplaced.
- Phase B is deliberately unchanged (independent pools, SEB uncapped): a locked or
  phase-fixed SEB exam in a slot without a booking would otherwise become a hard violation
  and block every write.
- `Weights.UnplacedExahm` (phase A: 9 × Unplaced), greedy order EXaHM first, and
  `State.proposeEject` (takes movable SEB units out of the way of an unplaced EXaHM unit —
  relocate/swap never unplace). `overflowTotal` is now part of `Cost()`; before, the
  overflow penalty only steered the greedy start.
- `tbauReductionPercent` (generation config, default 10, 0–90, nullable in the type so a
  stored 0 is not mistaken for "missing"): `tbauUsableSeats` rounds DOWN per room. Applied
  to slot capacities, the booking-window gate and `roomplan_build.go` (ANNY rooms).

**Lesson from the reported case.** The EXaHM exam that "was left over" was not a priority
problem at all: it belongs to a joint program, only one of that program's allowed times had
an own confirmed T-Bau booking, and a locked exam sharing students sat exactly there.
`noExahmBookingReason` now says so (allowed times, the booked time that would work, the
fixed exam blocking it, what to do). Check the reason text and the per-slot capacities
before touching the solver — only 11 of 45 start times had own bookings at all; most
accepted Anny bookings in the dump belong to other people.

**Report + proposal.** `ExamScheduleReport.roomsPhase` (`ExamRoomsPhaseDetail`): assumptions
as German sentences, per start time the booked rooms (seats/usable/used, exams) and the
exams (kind, seats, fixed, carriedOver, rooms, rbauSeats). Built by `roomsPhaseDetail` from
`examplan.AllocateTbau` — the room-level twin of `SebTbauCap`, deterministic, rooms shared,
pins first (hand-entered pre-planned rooms; rooms of an exam still running from an earlier
start time). The same allocation is saved on a write run as `pre_planned_room` rows with
`generated = true` (migration 00016) via `ReplaceGeneratedPrePlannedRooms`; hand-entered
rows always win. `SetExamTime` drops an exam's generated rows when its time changes, and
`buildRoomPlanProblem` ignores a generated row whose room is not available at the exam's
current time.

**Not hard on purpose.** `roomsPhaseOverTimeWarnings` (EXaHM occupancy over time via
`cumulativeOverloads`) only prints hints: a locked exam with a 60/60 buffer reaching past
its booking is the planner's decision, and blocking the run for it helps nobody. A
carried-over exam in a later start time is likewise no seat problem of that start time.

**Open.** Off-grid fixed EXaHM/SEB exams are handled by subtracting their seats from the
start times they overlap — an approximation that assumes all rooms are shared ones; no such
exam existed in the data it was tested on. A full room-planning run on top of the saved
proposal was not exercised end to end.

**Follow-up 2026-12-04 (same day, after the first look at real output).**
- `AllocateTbau` takes `TbauExam.Preferred`: the rooms whose merged booking covers the exam's
  whole window (start − Vorlauf … end + Nachlauf, FULL buffers). Two passes, preferred rooms
  first; exams with such a restriction are seated before the others of their kind. Before
  this, a locked exam with 60/60 buffers was proposed into a room booked only from 09:30
  although it needs its rooms from 09:00 and two neighbouring rooms were booked from 08:30.
  If an exam still ends up in a room not booked for its whole window, `roomsPhase.warnings`
  says so (also carries the over-time hints).
- A start time with nothing booked that only holds carried-over exams is no longer a card:
  "12:30 – no T-Bau booked – exam still running" described a room occupied until 13:00 and
  read like a problem.
- `ExamRoomsPhaseExam.roomsFrom/roomsUntil` and `UnplacedExamReason.module/mainExamer` exist
  because the GUI could only name exams that were placed.

**Kept report (2026-12-07).** The report of the last EXaHM/SEB phase run, dry or written, is
stored (`exam_rooms_phase_run`, migration 00017, one row per semester, jsonb) and served by
`lastExamRoomsPhaseRun { finishedAt startedBy report }`; until then it lived only in the
browser tab that started the run. The resolver stores it right before it sends the RESULT
line, so a run that outlives its tab leaves its result behind too. Three decisions worth
knowing:
- `SaveExamRoomsPhaseRun` drops `conflicts`/`resolvedConflicts` itself, whatever the caller
  passes: they name students, and a snapshot would keep a name after its registration is
  gone. The phase page never asked for them.
- A snapshot of another `format_version` reads as "none" (warn log), not as an error — the
  exception to [[pg-db-layer-conventions]], because nothing is computed from it and an error
  would fail the whole page load. Bump the version on a rename/removal in
  `ExamScheduleReport` or the `ExamRoomsPhase*` types; an added field needs no bump.
- It is a snapshot, not the plan: exams moved by hand afterwards do not show up. The GUI
  says so next to it. The schedule run (phase B) and the room run still keep nothing.

**Extended Nachlauf vs. the next start time (2026-12-07).** An EXaHM exam with a Nachlauf
above the shared 30 min "overruns" into the next start time of the day (`Problem.overrun`).
`State.feasible` demanded free booked EXaHM seats there unconditionally -- so such an exam
could only be placed where the NEXT start time was booked too, and nowhere when the booking
ends with its own Nachlauf (the normal case: one booking per exam block). The only exam with
a 60/60 override stayed unplaced in every run ("N mögliche Termine, aber keiner frei"),
while the same exam locked to one of those times went through: `capacityC` never looked at
the overrun, so fixed and movable were judged by two different rules. Now a later slot only
limits the exam while an EXaHM exam sits there. Whether the exam's own rooms are booked for
its whole window is the booking-window gate's job (`exahmWindowSeats`, full buffers), not
the solver's.
- An extended VORLAUF reaching back into the previous start time is still not a solver
  constraint in `examplan` -- only the over-time hint in `roomsPhase.warnings`.
- `annyBookedByTime` (seats per start time) now merges adjacent/overlapping bookings of a
  room like `bookedExahmIntervals` (the gate) always did; before, ONE booking had to cover
  the block, so a start time straddling the seam of two of our bookings counted as unbooked
  while the gate accepted it. No start time changed on the real plan: the case that made me
  report this was a neighbouring booking of SOMEBODY ELSE whose name merely contains one of
  ours. When looking at bookings by hand, match the configured personalization names
  exactly (`anny_config.personalization_names`), never by substring.

**Small SEB rest stays in the T-building (2026-12-07).** Asked by the planner on a real
case: 109 students on 108 usable seats sent ONE student to the R-building, which means
another room, another invigilator and an examiner in two buildings. The reduction is a
buffer, not a wall, so:
- `tbauBorrowSeats` (generation config, default 3, 0–20, nullable like the reduction): a SEB
  overflow of at most that many seats per start time takes seats from the reserve instead.
  **All or nothing** -- a larger overflow goes to the R-building completely, since the labs
  are open then anyway. A room lends at most half of its reserve, rounded down
  (`tbauBorrowableSeats`), so a reserve of one seat is never touched; with reduction 0
  there is nothing to lend and everything behaves as before.
- Solver: `Slot.BorrowSeats` (= min(setting, what the booked rooms may lend)) and
  `Problem.SebRbau`; only `sebOverflowOK` uses it. The overflow PENALTY still counts the
  reserve seats like R-building seats -- on purpose: the solver keeps looking for a start
  time where everything fits, so existing plans do not shift because of this.
- Rooms: `AllocateTbau(rooms, exams, borrow)` seats the rest seat by seat in the reserve
  (rooms the exam already uses first, then the room with the most left to lend) and reports
  it as `TbauPlacement.Reserve`. Report fields: `roomsPhase.borrowSeats`,
  slot/room `reserveUsed`, exam `reserveSeats`; `tbauUsed` INCLUDES the reserve seats and
  may therefore exceed `tbauUsable`.
- Room planning counts only the usable seats of a T-building room, so the saved proposal
  (e.g. 29 + 3 seats in a room with 31 usable) was a capacity violation waiting to happen.
  `reserveSeatsForPins` raises exactly the (room, slot) cells where PINNED seats exceed the
  usable ones, up to the physical seats (`roomplan.Problem.ExtraSeats`). That also covers a
  planner who pins one seat more by hand; seats the solver places itself still stop at
  usable.
- EXaHM never borrows: an EXaHM exam that does not fit the usable seats is still unplaced.
  Not asked for, and a broken computer hurts more where there is no second building.
- Not touched: the Vorplanung (`preplan_*`) has its own R-building rule and no reduction.
