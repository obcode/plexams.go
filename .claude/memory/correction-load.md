---
name: correction-load
description: Terminplan solver terms for grading load (Korrekturlast) per examer and large exams at the end; design, calibration on 2026-WS and why Lineare Algebra still lands late (2026-12-13)
metadata:
  type: project
---

Since 2026-12-13 the examplan solver has two soft terms (`plexams/examplan/correction.go`),
asked for after an examiner complained about a 99-seat exam on the second-to-last day.

- **correction-examer** (`examCorrectionExamer`, default 3): per examer, every pair of
  their exams costs `seats_a·seats_b·late_a·late_b`, late = 0 on the first, 1 on the last
  exam day (calendar days). One exam at the end pulls the other as far forward as
  possible. Incremental via per-examer `S = Σ seats·late`, `Q = Σ (seats·late)²`, cost
  `(S² − Q)/2`.
- **correction-end** (`examCorrectionEnd`, default 3; `examCorrectionEndDays`, default 5):
  `seats^1.5 · ramp` over the last N exam days.
- Loads are per **member exam** (`Unit.Grading`): a same-slot group of two examers' exams
  (e.g. two Lineare Algebra exams written together) is two loads with their own seats,
  not one 171-seat load of the representative's examer. First version had that wrong.
- Settings are pointers in `GenerationConfig` (0 = off ≠ missing), backfilled by
  `fillCorrectionDefaults`, kept on save by `keepStoredCorrection`.

**Calibration (2026-WS dump, cold runs, seeds 1-3):** spread 11.2-11.35M with and
without the terms (seed noise ≈ the whole range). Per-examer pair score 13-15k → 8-12k at
weight 3; at 10 → 9-10k, also no visible spread cost. Software Entwicklung I (117) moved
from 04.02 to 02.02 in every seed at weight ≥ 1.

**Limit seen:** Lineare Algebra (first semester, 171 seats with its parallel exam) stays
on 04./05.02 even at absurd weights. Its allowed early slots (18.-22.01.) are the first-
semester block; putting it there costs the students ~700k spread (worst-case term). A
keepAssigned run on the plan with LA moved to 18.01 by hand moves it back to 04.02 — even
without the new terms. Fix it by hand + lock if wanted, not via weights.

Calibration script pattern: graphql-ws client from the GUI's node_modules against a
worktree backend, `setGenerationConfig` with the full input read via introspection, then
`generateExamSchedule(dryRun: true)` and evaluate `examReport.moves` against the plan.
