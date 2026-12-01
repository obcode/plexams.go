---
name: primuss-mapping-not-renumbering
description: Primuss data is never renumbered locally; a wrong/missing ZPA↔Primuss link is fixed by a manual mapping (fixPrimussAncode removed 2026-11-30)
metadata:
  type: project
---

Decided 2026-11-30: `fixPrimussAncode` (renumber a Primuss exam + regs + conflicts)
was removed in backend and GUI. Corrections go through the ancode mapping only:
`addPrimussAncode` stores a row with `source='added'` in `exam_primuss_ancode`, and
`mergePrimussAncodes` lets it override the ZPA-delivered number **per program**.

**Why:** the Primuss import replaces a program's tables (delete + insert), so a
renumbering vanished on the next import while the mapping survives; it also changed
external source data and put numbers into external communication (Primuss-data
mails, MUC.DAI draft, ICS) that do not exist in Primuss. A planner had used the
button by mistake for a mere re-mapping.

**How to apply:** don't reintroduce writes to `primuss_exam`/`studentreg`/conflicts
outside the import (manual add/remove of single regs excepted). ZPA mappings cannot
be removed, only overridden; `ConnectedExam.addedPrograms` tells the GUI which
programs carry a removable manual mapping (✕ vs. „aus ZPA“).
[[studentreg-dual-ancodes]] [[mucdai-import-linking]]

**External (joint) exams too (fixed 2026-12-01):** the manual mapping was stored for
generated exams (ancode ≥ 90000) but ignored — `computeConnectedExternalExam` only
read the `source='external'` row from the joint CSV. Now `withAddedPrimussAncodes`
overrides it per program in `GetConnectedExam(s)` and `claimedPrimussKeys`. The
`external` row stays the exam's identity for the joint import
(`existingExternalByPrimuss`), so never merge `added` into `db.ExternalExams` itself:
the re-import would then miss the key, delete the exam with its plan entry and create
a new ancode. `AddPrimussAncode` no longer flips an `external` row to `added`.
Same day: a joint re-import now updates module/examiner/type/duration of an existing
generated exam (`UpdateExternalExamData`) instead of only counting it as existing.
Anlass: DH (MUC.HEALTH) — the CSV's „Nr“ (101, 103, 104) is not the Primuss ancode (1–5).
