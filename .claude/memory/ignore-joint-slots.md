---
name: ignore-joint-slots
description: "Constraint ignoreJointSlots lifts the joint-program reservation for one exam in the schedule generator; conflicts still count (2026-12-07)"
metadata:
  type: project
---

Built 2026-12-07 on the planner's request: two large exams (ancodes 111, 246) had only a
few MUC.DAI students, he had checked their other exams by hand and wanted them planned
outside the reserved times. Until then the only way was to fix the exams by hand.

- `Constraints.ignoreJointSlots` (column `exam_constraint.ignore_joint_slots`,
  migration 00018; constraints CSV gained a third trailing column, `MinColumns` keeps
  older files importable).
- The reservation is applied in exactly one place for ordinary exams:
  `restrictToJointSlots` in `plexams/examplan_build.go` (extracted from
  `buildExamPlanProblem` to be testable without a database, test in
  `joint_slots_test.go`). The flag is per ancode: an exam with the flag does not add its
  joint programs to its unit, a `sameSlot` partner without the flag still restricts the
  merged unit.
- Nothing else changes: the students stay in the conflict graph, so same-slot stays hard
  and proximity stays penalised against their other exams (the external joint exams are
  fixed units in the reserved slots).
- The generation log names the exams the flag had an effect on
  (`examPlanBuildInfo.jointSlotsIgnored`); an exam with the flag but without restricting
  joint students is not listed.
- **Not covered:** the pre-plan solver (`preplan_assign.go`) has its own reservation on
  `PreplanExam`s, which carry no `Constraints`. `AllowedSlots` (manual placement) never
  applied the reservation, and no validator checks it.

Verified on a clone of production (2026-WS): without the flag both exams landed in
DE/GS reserved slots, with it in other slots, 0 hard violations, no conflict involving
either exam.

GUI side: [[gui/ignore-joint-slots]]. Background: [[mucdai-to-joint-generalization]],
[[terminplan-generator-design]].
