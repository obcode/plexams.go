---
name: zpa-upload-via-gui
description: ZPA plan upload happens via the GUI going forward; errors must surface through the streaming reporter.
metadata:
  node_type: memory
  type: feedback
  originSessionId: 6285039b-3933-4bb1-a8f3-24a7355c4a1d
---

The user uploads the exam plan to ZPA via the GUI from now on, not the CLI
(`zpa upload-plan`). The GUI uses the streaming subscriptions
`uploadExamsToZPA` / `uploadExamsWithRoomsToZPA` / `uploadExamsWithInvigilatorsToZPA`,
which call `Plexams.UploadPlan` through `runExclusiveOp`.

**Why:** When `UploadPlan` returns an error, `runExclusiveOp` emits it as a
`LogLevelError` line in the stream, so the GUI shows it. Anything that should be
visible to the user on upload must therefore come back as a returned error or a
`reporter.Warnf`/`Println` line — not just a `log`/`fmt.Print`.

**How to apply:** For any upload/transfer change, make failures flow through the
`Reporter` and the returned error, and keep the GUI subscriptions in sync (not
just the CLI). ZPA validates laxly (it accepted a room literally named "No Room"
with 201), so rely on local validation, not ZPA's response. `zpa.post()` now
returns an error on non-2xx, carrying ZPA's response body. See
[[gui-and-cli-sync]] and [[cli-to-gui-migration]].

**Student-reg upload (`application`), 2026-12-02:** the ZPA answers a chunk with
any invalid registration with 400 and a per-item list (`{}` = no complaint) and,
judging by the counts afterwards (exam 246: 8 in the ZPA vs. 74 in Plexams), stores
**nothing** of that chunk (DRF list-serializer behaviour). `uploadStudentRegChunk`
([plexams/zpa_post_chunk.go]) therefore resends the chunk without the rejected
registrations and falls back to single posts if that is refused too. Check after
the next upload that "im ZPA gespeichert" matches the ZPA's counts.

**Which ZPA exam (2026-12-03):** the upload no longer sends the Primuss ancode as
is. `regRouter` ([plexams/zpa_post_ancodes.go]) maps (program of the Sammelliste,
Primuss ancode) to the ZPA exam it is connected to — `GetZPAExams` with the manual
mappings merged (added / switched off with 0); a shared link goes to the exam we
plan. Unconnected registrations are **not sent** (user decision) and stored as
rejections with `NotConnected`/`ListProgram` → kind `NOT_CONNECTED` on
/zpa/rejections, described from Primuss only (the Primuss number may be an unrelated
ZPA exam). The delete set before the upload includes the moved and unconnected
Primuss ancodes, so stale applications (362 holding 434's students) disappear.
Anlass: IF/WD/WT 362 → Hafner 434, Praxis-LV 161/162/267/268 → 429–432.

**Deleting before the upload (2026-12-03):** the `delete_applications` call failed
silently (error only logged): after re-mapping, 362 kept 6 stale applications in the
ZPA. Most likely the ZPA refuses the whole list for one unknown ancode (161 etc.),
as it does for uploads — unverified. `deleteOldApplications` now sends only ancodes
of ZPA exams, falls back to one request per exam, and the upload log says whether
deleting worked (a WARN line names the exams that kept old applications).
