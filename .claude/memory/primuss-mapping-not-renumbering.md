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
