---
name: zpa-plan-changes
description: Plan uploads to the ZPA are recorded (zpa_plan_upload) and zpaPlanChanges diffs the current plan against one; base for the 2026-WS preliminary plan came from the ZPA mirror in migration 00024.
metadata:
  type: project
---

Since 2026-12-13 every successful `UploadPlan` records what it sent (`zpa_plan_upload` +
`zpa_plan_upload_exam`: ZPA ancode, start time, room names if the scope had rooms).
`zpaPlanChanges(uploadId)` compares that with the plan as an upload would send it NOW
(default base: the first recorded upload = the preliminary plan): MOVED / ADDED / REMOVED,
and ROOMS only when the base carried rooms. GUI: Termine → „Änderungen seit ZPA-Upload“
(`plan/exams/changes`), CSV `/download/csv/zpa-plan-changes?upload=<id>`. Asked for by
Michael to agree changes with the planners of the other faculties.

**One rule for both:** which exams an upload sends is decided by `zpaUploadStart` (no
time, NotPlannedByMe, ancode ≥ 1000, DoNotPublish) — used by `UploadPlan` and the diff.
Change it there only, or the page reports phantom changes. Additional exams are included.

**Base without an upload record (scope `zpa`):** the preliminary 2026-WS plan was uploaded
on 2026-12-12, before recording existed. Migration 00024 builds that base once from the
ZPA mirror on `exam` (`zpa_date`/`zpa_starttime`, kept current by the nightly import),
dated to the last `zpa-upload-plan-*` sync_log entry. `recordZPAPlanFromZPA` does the same
live from the ZPA, as a fallback button on the page. The mirror itself is NOT a stable base:
the next upload overwrites it.

Verified on a copy of prod 2026-12-10 with a simulated upload: base of 118 exams, only the
two really moved exams reported.
