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
be deleted (the next ZPA import brings them back), only overridden per program;
`ConnectedExam.addedPrograms` tells the GUI which programs carry a removable manual
mapping (✕ vs. „aus ZPA“).

**Switching a ZPA mapping off (2026-12-02):** `disconnectPrimussAncode(zpaAncode,
program)` stores an `added` row with `primuss_ancode = 0`; it overrides the ZPA row
like any manual mapping, and every lookup already skips ancodes ≤ 0 (-1 is
`cleanupPrimussAncodes`' placeholder for a group without a number). Such programs
are listed in `ConnectedExam.disconnectedPrograms`, not in `addedPrograms`;
`removePrimussAncode` deletes the row and the ZPA mapping applies again.
`addPrimussAncode` refuses ancodes ≤ 0. Anlass: ZPA linked IF/WD/WT 362 to exam 362
(other examiner) while the planner had them on 434 as well — a shared-Primuss error
with no way to drop the ZPA side.
**ZPA upload follows the mapping (2026-12-03):** registrations go to the connected ZPA
exam, unconnected ones are not sent — see [[zpa-upload-via-gui]].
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

**Orphaned joint exams (2026-12-01, same day):** in production 90013 (DH/101, planned)
lost its `external` row — most likely the pre-fix flip via the GUI's free-text
mapping (DH/101 → turned `added`, then DH/1 replaced it). The next re-import created
90040 for DH/101 and left 90013 orphaned. Now: `restoreOrphanedJointKeys` (import)
gives an external exam without any `external` row its key back from the stored
`joint_link`, unless another exam carries the key already (then a human decides);
the connected view warns on orphans and, at level `error`, on any Primuss exam
connected to more than one exam (`primussOwners`/`addSharedPrimussWarnings`).
The production case itself needed a manual SQL repair (90040 delete, row restore).
Repair without SQL (same day): mutation **`adoptJointExam(ancode, program, primussAncode)`**
gives an orphan its import row back, deletes the exam generated for that row in the
meantime (refused if it has a date or constraints; its manual mappings move over),
takes module/examiner from the import and relinks. `ConnectedExam.jointOrphanCandidates`
(non-null only for orphans, same module first) feeds the GUI's picker on /exam/connected.
