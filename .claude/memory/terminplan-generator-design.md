---
name: terminplan-generator-design
description: Design for the exam-schedule (Terminplan) generator and shared SA optimizer core; the big next feature.
metadata:
  node_type: memory
  type: project
  originSessionId: 6285039b-3933-4bb1-a8f3-24a7355c4a1d
---

Terminplan (exam schedule) generation — design settled 2026-07-02.

STATUS (2026-07-02): IMPLEMENTED — generic `plexams/optimize` SA core; `plexams/examplan` solver (incremental cost ~1M iters/3s; calibrated DefaultWeights Adjacent 2500/SameDay 900/WorstCase 0.05); builder `buildExamPlanProblem` + `GenerateExamSchedule` (reporter/streaming, writes non-locked entries, gated); GraphQL subscription `generateExamSchedule` + queries `examScheduleConstraints`/`examScheduleConflicts` + conflict-rating CRUD (`setConflictRating`/`setExamsCanShareSlot`/`canShareSlotSuggestions`); planning-state `examScheduleGenerated` + EXAMS gate. CONFLICT MODEL SIMPLIFIED (2026-07): conflicts are per-student only. Pair-level ratings (UNDESIRED/FORBIDDEN) and the "separated"/different-day hard constraint were REMOVED. Kept: per-student acceptance (acceptStudentConflict/removeStudentConflictAcceptance/studentConflictAcceptances; drops that student's proximity penalty, same-slot stays hard) and canShareSlot (pair may run simultaneously; parallel-section suggestions via canShareSlotSuggestions, excluding sameSlot pairs). examScheduleConflicts / examReport.conflicts list only SAME_SLOT/ADJACENT/SAME_DAY (NEXT_DAY dropped, always acceptable); each conflict carries groups1/2, affectedStudents{mtknr,name,program,group,accepted}, infoOnly (both external). Across-day spread uses REAL hours (weekend = cheap). Generation deterministic (seed in examReport.seed). generateExamSchedule.ignoreRatings flag.

EXAM-GAP / travel buffer (done 2026-07): hard constraint `exam-gap` (was "nta-overrun") — a student needs a travel buffer between two of their exams; if an exam's duration (NTA-extended per that student, `duration*(100+delta)/100`) plus buffer reaches into the next slot, that slot is forbidden for them. Buffer is GUI-configurable: SemesterConfigInput.examGapMinutes (+ derived SemesterConfig.examGapMinutes), edited via setSemesterConfigInput/createSemester; effective value = configured else default 30 (legacy planer.examGapMinutes read only on YAML→DB migration). Live: gap 10/30/60 → 62/314/2045 blocks, all feasible. With uniform 2h slots: a 90-min exam is still fine back-to-back, longer/NTA-extended blocks the next slot. examplan Problem tracks nextSlot/prevSlot + SetNTAOverruns([][2]int); feasible()/canSwap() enforce (swap-aware, no cost impact); builder computes forbidden ordered pairs per student; registered for introspection; run reports #pairs. Verified live (dry) Test26SS: buffer 30 → 314 blocks, 106 placed, 0 unplaced, 0 hard (NTA-only was 9).

WARM-START (done 2026-07): generateExamSchedule(keepAssigned) — starts from the exams' current plan (Unit.StartSlot / constructWarm) and does a strict-improvement local search (optimize.Options.StrictImprove: accept only delta<0, no lateral drift), so a re-run only improves and stays close to the previous plan. Off by default (cold generation unchanged; deterministic cold+same-seed still gives exact reproduction). Live Test26SS: warm churn ~24-29 vs cold ~96 after a change.

SHARED CORE (2026-07): DONE — all three solvers share optimize.Anneal. ③ pre-plan PORTED (preplanModel in preplan_solve.go; commit 6894c9b). ④ invigilation PORTED (invigModel in invigplan/optimizer.go; commit c873d86) — deleted its duplicate temperature+loop; output-preserving via new optimize.Options.Rng (the greedy start and the anneal share one rng stream, so the schedule/accept/early-stop and rng are identical to the old inline loop). The progress bridge: invigModel.Converged() caches balance+unfilled (engine calls it when best is snapshotted) → OnProgress reconstructs invigplan.Progress{Balance,Unfilled}. Verified deterministic + converges + all invigplan tests pass. optimize.Options.Rng: use caller rng instead of seeding (for construct+anneal sharing a stream).

INTERIOR-HOLE term (done 2026-07-05): new soft constraint `slot-hole` (examplan) — an empty slot with occupied slots BOTH before and after it on the same day is penalized (Weights.Hole, DefaultWeights 1500 — below Adjacent 2500 so it never creates a directly-consecutive pair to close a hole, above SameDay 900 so it may accept a mild same-day proximity; roomPhase/Phase A sets it 0). Purpose: a free slot mid-day is bad for Aufsichtenplanung; drive it to the day edge, else fill it. ONE term subsumes both remedies the user asked for AND handles the SEB-fixed-in-last-slot case for free (last occupied by fixed SEB ⇒ an earlier empty slot is a hole ⇒ pushed to the first slot). Deliberately BELOW Adjacent(2500)/SameSlot: it only moves/fills when cheap, never creates a student conflict to close a hole (user is fine keeping a hole if fixing it would hurt). Occupancy is measured in OWN seats (State.slotOwn, excludes Foreign/notPlannedByMe units), NOT total slotSeats: a slot holding only foreign exams (e.g. FK10/FK03 exams sitting in one of our slots) is free for our invigilation planning and IS treated as a hole/fillable. Diagnostics.SlotsUsed likewise counts own-occupied slots only (was total incl. foreign — user saw "Slots genutzt: 50" when only 49 had own exams). Impl: Problem.days/dayOfSlot (slots grouped per exam day, sorted by slot no.); State.slotOwn maintained in setPhysical (own = !Unit.Foreign); State.holeTotal maintained incrementally in moveUnit (touched days = dayOfSlot[old]/[new]) + Snapshot/Restore; dayHoleCount/holeCost read slotOwn; holeC registered (tier 31); Diagnostics.InteriorHoles reported in the generation log ("freie Slots mitten am Tag: N"). Note: filling a foreign-only slot with an own exam is blocked by the hard student-clash veto if a student shares our exam and the foreign one → then the term drives the own-empty slot to the day edge instead. Warm-start (StrictImprove) now also closes holes when strictly improving. Tests: TestHoleDrivesEmptySlotToDayEdge / TestHoleFillsInteriorGap / TestHoleIncrementalMatchesFull. NOTE: weight not yet calibrated on live Test26SS (no DB reachable in that session) — dry-run to confirm/tune. No GraphQL/CLI change (surfaced via existing constraints-introspection list + streamed diagnostics).

PARALLEL SECTIONS (done 2026-12-08): Züge of one exam (same ZPA module name + same first Primuss program, via `examplan.SectionKey`; same module in another program = different exam) are pulled into the SAME SLOT. Own weight `Weights.Section` (default 400; farness is now unitless: same slot 0, per position apart on the same day ×1, other day ≥ ×6) — config `examParallelSections` (optional in the input, 0 = backfilled default). Before, they shared `Attract` 50 with the small-same-examer tie-breaker and were skipped for the same examer — practically no effect. Now: examer irrelevant; a FIXED section pulls its movable partner (both fixed → no pair). `AttractPair.Kind` (AttractSection/AttractSmallExamer), effective weight via `Problem.attractWeight`. Separate soft constraint `parallel-sections` (tier 15, violations per pair apart) + Diagnostics SectionPairs/Apart/OtherDay → log line „Parallelzüge: x von n Paaren zur selben Zeit“. Stays SOFT: a student in both sections (no canShareSlot) makes the slot hard-forbidden and the spread (Adjacent 2500) then beats the pull → other day. canShareSlotSuggestions uses the same key (examer condition dropped). Independent of canShareSlot confirmations. NOT yet calibrated on real data (no DB in that session) — dry-run and count pairs apart.

STILL TODO: GUI-side diff of successive conflict lists (mostly GUI).

Original agreed design below.

**Architecture:** extract a GENERIC optimization core `plexams/optimize` (simulated annealing: geometric cooling, Metropolis, hard=move-veto/soft=weighted Registry, incremental cost deltas) used by all three solvers. Build order: ① core → ② Terminplan in `plexams/examplan` (the feature) → ③ port the pre-plan solver onto it (its twin) → ④ port the invigilation optimizer (`plexams/invigplan`) → ⑤ GraphQL/GUI/planning-state. The pre-plan solver ([[preplanning-seb-exahm]]) is essentially "Terminplan for a subset" and is the closest analog.

**Unit to schedule:** AssembledExam that is toPlan, not Locked, not external/notPlannedByMe. Domain = AllowedSlots(ancode). Fixed obstacles (untouched, but count for conflicts): Locked plan entries, external + notPlannedByMe (times set via GUI).

**Hard constraints:** fixed placements untouched · SameSlot groups together · no student two exams in same slot (baseline hard, lifted ONLY by pair canShareSlot) · EXaHM per slot ≤ booked EXaHM Anny seats · global seats per slot ≤ total room capacity · allowed slots per exam · "unzulässig"-rated pairs hard-separated else infeasibility report.

**Soft objective (tiers high→low):** ① spread (primary): distance = real time between slot Starttimes (weekends auto-farther); per (student, pair) decreasing penalty; **sum + convex worst-case-per-student**; ladder same-slot(hard)/adjacent-same-day(very high)/same-day(high)/consecutive-days(medium, then ~1/Δ); repeater discount via IsRepeaterExam flag OR group-vs-Groups semester heuristic. ② unerwünscht pairs boosted. ③ section clustering: same module+program, different examer → pull together (canShareSlot removes their conflict; auto-suggest+confirm like [[mucdai-import-linking]]). ④ small-exam (≤5 regs) same-examer → same slot. ⑤ slot-load: convex penalty on total seats/rooms per slot (two 100-exams never together). ⑥ SEB Anny preference (overflow to R allowed).

**Conflict rating (DB, replaces YAML knownConflicts; GUI loop):** two acceptance mechanisms of DIFFERENT strength — pair-level `canShareSlot` (structural, on ZPA/external exam constraints, mirrors pre-plan; removes pair from conflict graph incl. lifting the hard same-slot ban) vs. per-student acceptance `(mtknr, A, B)` (zeroes only that student's SOFT proximity term; same-slot stays HARD for him). Pair ratings 3-level: akzeptiert/unerwünscht/unzulässig (+default). Each regeneration recomputes actual conflicts → show diff (gone/stayed/new) + flag stored ratings "no longer relevant"; option to regenerate ignoring ratings (kept stored).

**Defaults:** warm start both from-scratch and keepAssigned; seed=1 deterministic; adjacency only within a day; NTA time-overrun makes the next slot a hard conflict for affected students; weights calibrated so spread dominates, clustering is a tie-breaker.

**Constraint introspection (read-only):** constraints in the generic core are self-describing (Name/Title/Description + kind hard/soft + weight/tier); a read-only GraphQL query lists, per generator (Terminplan/Pre-Plan/Aufsichten), the currently-applied hard & soft constraints so the user can see what is considered. No configuration via GUI, only understanding.

**Surface:** streaming subscription `generateExamSchedule(dryRun, seed, iterations)` (like AssignInvigilations); writes only non-locked PlanEntries; validate via existing ValidateConflicts; new phase-1 planning-state point "Terminplan generiert" + gate (see [[planning-state-model]]). Reuse: ValidateConflicts already does the per-student same-slot/adjacent/same-day pairwise detection.

**Update 2026-12-10 — moves and plan times.** `ExamScheduleReport.moves` lists every exam
whose time in the run differs from the saved plan (read before any write, so a dry run
shows it too): `{ancode module mainExamer from to}`, `from` null = newly placed, `to` null =
left unplaced, ordered by new time; fixed units never appear. Pure helper `scheduleMoves`
(plexams/examplan_moves.go, unit-tested). The kept phase-A report decodes old JSON without
`moves` as an empty list. New light query `planEntries(ancodes: [Int!]!)` (VIEWER) — the
plan entries of the given exams, for showing their time next to them.
**Trap seen while testing:** the generator reads constraints from the *assembled* exams. A
new `excludeDays` has no effect — even with keepAssigned the exam stays on the excluded day
— until the exams are re-assembled (`generateAssembledExams`; the GUI shows the "Aufbereitete
Prüfungen sind veraltet" banner). After re-assembling, a keepAssigned dry run moved exactly the
affected exam plus four neighbours.

**Update 2026-12-10 — anchors for other faculties' off-grid exams.** 42 of 44 foreign exams
of 2026-WS sat at off-grid times (10:15, 10:30, 13:30 …). They were only a hard overlap
obstacle (placedFixed domain), never a unit, so same-day / directly-consecutive costs with
them were 0 — the GS case: Lineare Algebra next to Physik, Machine Learning 1 next to
Geoinformatik 1, 17/12 students. Now `buildExamPlanProblem` (phase B only) gives each such
start time an **anchor slot** (`examplan.Slot.Anchor`): only fixed units sit there,
`allows` refuses it for movable units, it has no load/holes/grid position; `consecutive`
treats it as sitting between the grid positions around it (`anchorGap`). Conflict lists
(`ExamScheduleConflicts` and the run's report) include off-grid exams too. Expect the
"same day" count to jump (~11 → ~50 on the 07.12. state): the pairs were always there, now
they are counted; a keepAssigned run moved 52 exams on that copy.

**Update 2026-12-10 — hold a joint program ("Studiengang festhalten").** Table
`program_pin` (migration 00022), API `programPins` / `setProgramPinned(program, pinned)`
(joint programs only, else INVALID_INPUT). While a program is held, every exam of ours
that its students write (`ownExamsByProgram`: by `Student.Program`, foreign/external
exams excluded) and that has a time is **fixed** in `buildExamPlanProblem` (both phases,
also in the placedFixed overlap domain) and kept by `ResetExamSchedule`
(`DeleteGeneratedPlanEntries` got a `keep` list). Separate from the per-exam lock on
purpose: releasing never unlocks a hand lock, and exams with new registrations of the
program are held automatically. A mixed exam (GS + IF students) is held as a whole, and
a sameSlot partner follows via the existing pinning to a fixed partner. Michael's wish,
Oliver's go 2026-12-10.
