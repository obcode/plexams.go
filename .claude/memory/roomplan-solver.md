---
name: roomplan-solver
description: Room planning is now a 4th SA solver (plexams/roomplan); greedy allocator removed; summer heat + turnaround constraints; on feat/roomplan-solver → main.
metadata:
  type: project
---

Raumplanung (room assignment) was rebuilt as the **fourth** simulated-annealing solver, package
`plexams/roomplan`, mirroring `examplan` (immutable `Problem`, mutable `State` implementing
`optimize.Model`, self-describing `Registry()`). The old greedy allocator (`PrepareRoomForExams` +
package `plexams/rooms`) was **deleted** ("replace outright"). Built & validated against Test26SS-v2
on Mongo port 27013 (2026-07-12).

**Key design decisions:**
- Decision variable = **room per single student-seat** (`roomOf []int`), NOT seat-groups with counts.
  Splits / shared rooms emerge from single-seat moves. DB-agnostic package (no `graph/model` import);
  feature/availability/handicap pre-filtered into per-exam `AllowedNormal`/`AllowedAlone`.
- **Room turnaround** is a precise **pairwise** time check (`State.turnaroundConflict`) matching
  `ValidateRoomsTimeDistance` exactly (lag + prev PostExtra + cur PreExtra); an earlier over-block
  and a seat-capacity model were both wrong. EXaHM/SEB 30/30 buffers make back-to-back T3 slots
  mutually exclusive per room — genuine, not a bug.
- **Construct = round-robin across exams in a slot + best-fit room** so two EXaHM/SEB exams co-pack
  the scarce T3 pool instead of one exam filling whole rooms and starving the next.
- **Summer heat (Hitzeschutz)**, active only in SS (or `roomHeatMode=SUMMER`), only own rooms
  (`RequestWith==NONE`; booked ANNY/MANAGEMENT incl. R1.046/049 exempt): `heat-floor` soft (later slot
  → lower floor, floor from `Rx.abc` name or optional `model.Room.Hitzewert` override) + `summer-cooldown`
  hard (own room never in two directly consecutive same-day slots). See [[slot-time-avoidance]].
- 7 hard + 8 soft constraints, shown via new query `roomPlanConstraints` (reuses `OptimizerConstraint`).
- **Room preferences (soft; `seb-rbau` REPLACED 2026-12-16 by `seb-tbau`, see end):** `seb-rbau` (SEB exam prefers plain
  R-Bau SEB rooms over booked EXaHM rooms) + `exahm-booked` (EXaHM exam incl. room-alone NTA prefers a
  booked T-Bau EXaHM room; an OWN R-Bau EXaHM room like the 1-seat NTA room **R1.011** is only a
  fallback when T3.021 isn't booked). `ValidateRoomsPerExam` emits an INFO hint when that fallback is
  used. Weights `SebAvoidExahm`/`OwnExahmFallback` (internal, not yet in GenerationConfig). With R1.011
  active this took Test26SS-v2 from 52 unplaced to **0** (SEB moves to R-Bau → frees T3 for EXaHM;
  room-alone NTA takes 1-seat R1.011 instead of wasting a 30-seat T3 room).

**GraphQL:** `assignRoomsForExams` repurposed to the solver (now takes `dryRun/seed/iterations/keepAssigned`,
streams `LogLine`, final RESULT carries `RoomPlanReport` with `costByConstraint`/`hardViolations`).
New `GenerationConfig` fields `room*` weights + `roomHeatMode` + `Room.hitzewert`. Refuses to write on
hard violations, else `ReplacePlannedRooms`+`ReplaceUnplacedExams`+`markCondition(condRoomsAssigned)`.

**Follow-ups / notes:** weights are placeholders (`DefaultWeights`) — tune on real data. Reserve rooms
not yet explicitly marked (free-seat buffer emerges as a partly-filled room). SebSeats override not used
(capacity uses physical seats). Pre-existing inconsistencies surfaced (not fixed): `roomcalc.SatisfiesConstraints`
socket check is stricter than `ValidateRoomsPerExam` (socket-only vs socket||lab); `ValidateRoomsNeedRequest`
vs `computeRoomsForSlots` reservation mismatch on MANAGEMENT rooms. Also fixed a latent nil-deref in
`ValidateRoomsPerExam` when a needsRoomAlone NTA is unplaced. GUI-sync pending (see [[gui-and-cli-sync]]).

**Moves fix (2026-12-10):** in production the solver spread small exams over many rooms
(Michael: 46 students in 7 rooms, 8 in 3). Cause: only single-seat relocations to a RANDOM
allowed room + swaps. Gathering an exam is a chain of cost-neutral steps (the split penalty
drops only when the last seat leaves a room) with a ~1/60 chance per step of hitting a room
the exam already uses, so SA (and `keepAssigned`/StrictImprove even more so) stayed on the
plateau. `Propose` now has a **merge move** (25%: all movable Normal seats of an exam from
one room into another, all or nothing; target 70% a room the exam already uses) and biases
half the single moves to the exam's own rooms. Prod snapshot 2026-12-04: exam-room pairs
114 → 86, exam-split cost 2760 → ~1900. StartTemp (20 000) was tested at 2000/300/100 —
no real effect, left as is. Test `TestSolveKeepsExamsTogether` reproduces the 10:00 slot.

**Own rooms per exam (2026-12-16):** Michael: "jede Prüfung möglichst im eigenen Raum, geteilte
Räume nur selten" (Anlass: 289 in 3 Räumen, R2.007 mit 383 geteilt). Root cause was the
**construction**, not SA: round-robin seats + "fullest room first" interleaved all exams of a
slot over the same rooms (prod 2026-12-16: 120/125/128 each over 6 rooms), and SA cannot
untangle a tight slot because every single-seat swap is cost-neutral. Now `chooseRoom` takes
(1) a room the exam already uses, (2) an empty room — smallest that fits remaining+buffer, else
the largest — (3) only then a room another exam uses. Plus soft constraint `room-share`
(`W.Share = 100` per extra exam in a (room, slot) cell, internal, not in GenerationConfig):
must exceed Split+Compaction (50) **and** two buffer seats, at 60 SA traded sharing for one
buffer seat. Prod snapshot 2026-12-16 (fresh runs, 3 seeds): shared cells 22–23 → 8 (all
T-building EXaHM/SEB, scarce), exam-room pairs 233 → 216. Test `TestSolveGivesExamsOwnRooms`.
Evaluation harness: a throwaway `_test.go` in package `plexams` calling
`buildRoomPlanProblem` + `roomplan.Solve` against a restored prod DB (`NewPlexams` with the
db URI) — quicker than a second backend.

**seb-rbau ≈ 21 760 is constant noise (found 2026-12-16):** that cost is 40 × ~546 SEB seats
the EXaHM/SEB phase (`examplan_roomsphase.go`, `AllocateTbau`) pinned as `generated`
pre-planned rooms into T3 EXaHM rooms — fixed seats, so the room solver cannot move them.
The two phases disagree on policy: the phase puts SEB into the T-building FIRST and only the
overflow into R-building SEB rooms; `seb-rbau` in the room solver prefers R-building. The 8
shared rooms left after the own-rooms change are all such pins too (e.g. two small SEB exams
together in T3.023). Open question for Oliver/Michael: which policy is wanted.

**Decision 2026-12-16 (Oliver): SEB lieber im T-Bau**, "wenn wir Räume haben — die sind
besser/größer und der Support ist vor Ort; R-Bau ist schlechter". So `seb-rbau` was turned
around into **`seb-tbau`** (`W.SebPreferTbau = 40` per SEB seat in an OWN room, i.e. R-building).
EXaHM keeps priority in the T-building via the dominant unplaced penalty
(`TestSebYieldsTbauToExahm`). This now agrees with the EXaHM/SEB phase. Prod 2026-12-16:
SEB cost 21 760 → 3 920 = 98 seats of genuine overflow (121/241 at a time without T-building
booking, 27 seats of 181 beyond the T-building). The 8 shared T-building rooms stay — they are
the phase's pins and acceptable under this policy.

**Platz-Puffer visible (2026-12-17, Michael):** `additionalSeats` were always seated as
placeholder seats (Normal, Mtknr "") but `Assignments()` dropped them, so the plan had no
trace. Now `RoomAssignment.BufferSeats` → `planned_room.buffer_seats` (migration 00025,
view `planned_room_v` recreated — it was `pr.*`, expanded at creation) → GraphQL
`PlannedRoom.bufferSeats: Int!`. Counted as TAKEN in `roomsWithFreeSeatsAt` and the room
over-capacity check, but as FREE in the per-exam reserve check (that is their purpose).
Trap found on the way: the room plan reads exams **and constraints** from the
assembled-exam cache; `addConstraints` only marks it dirty. A Platz-Puffer entered after the
last "Aufbereitete Prüfungen → Generieren" is silently missing — `GenerateRoomPlan` now
warns (`warnIfAssembledExamsStale`). Setting constraints for a local test: use the
`addConstraints` mutation, a raw `exam_room_constraint` insert is not read without an
`exam_constraint` row.

**"knapp belegt" warnings after the own-rooms change (2026-12-17, Michael):** the validator's
free-seat reserve used to be met *for free* by rooms shared with other exams (a shared room's
free seats count fully for every exam in it). With fewer shared rooms the reserve fell short
— the opposite of Michael's guess "more exams per room". Root cause: **the annealing never
beats the construction on real data** (StartTemp 20 000 vs. move deltas of tens of points;
all seeds gave the identical result), and the random single-seat moves practically never
hit "one seat of exactly this exam into a room it does not use yet". Fixes:
- `proposeBufferRoom` (5 % of proposals): picks an exam with `bufferByExam > 0` and opens a
  further allowed room for one of its seats (`TestProposeBufferRoom`).
- `Solve` runs a **greedy polish** (`StrictImprove`) after the annealing; that pass is what
  actually improves the plan. Prod copy: buffer cost 1 350 → 850 (rest = pinned T-building
  seats), total 10 287 → 10 027.
- Validator false positive: a follower (`sameTimeAndRoomAs`, 0 students) counted as a second
  exam in its host's room → `ValidateRoomsEnoughSeats` skips followers in the shared check.
**Shared rooms need the SUM of the buffers (decided 2026-12-17, Oliver):** the solver used to
count a shared room's free seats once per exam in it, the validator demands the sum of the
exams' buffers. The validator's view won (late registrations can hit both exams at once).
New soft term `shared-buffer` (`sharedBufferPenaltyOf(slot)`, W.Buffer per seat short,
kept in `bufferBySlot` and folded into `bufferTotal`). Prod copy afterwards: no shared room
left except the fixed T-building pins of the EXaHM/SEB phase; the former shared-room warning
(two exams in one R0 room on 21.01 15:00) became an honest per-exam warning for the larger
exam -- that start time is simply full (193 seats, 184 students, 11 reserve seats needed).

**Duration per room (2026-12-28):** `planned_room.duration_min` is the longest writing time of the
students IN that room (`Seat.Duration`), no longer the exam's `MaxDuration` for every room. Before, one
NTA with a room alone (+50 %) made all rooms of the exam 135 min: false room-request errors and too many
invigilation minutes. The turnaround check still uses `MaxDuration` (safe side). Takes effect with the
next room generation. Prod copy of 2026-12-18: 74 of 238 rooms get shorter, 0 unplaced.
