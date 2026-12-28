---
name: room-requests
description: "How building-management room requests work in plexams.go (generate/apply/email workflow + conventions)"
metadata:
  node_type: memory
  type: project
  originSessionId: 6285039b-3933-4bb1-a8f3-24a7355c4a1d
---

Building-management room requests (Gebäudemanagement) in plexams.go, decided with Oliver 2026-06-21:

- Request rooms split by **how** they are requested: `Room.requestWith` enum NONE/ANNY/MANAGEMENT.
  ANNY = T-building rooms (Anny website); MANAGEMENT = via Gebäudemanagement (these go through the
  request-email flow). `needsRequest` is derived (requestWith != NONE).
- `Room.requestPriority`: lower = preferred when generating. Convention this semester:
  R1.006 + R1.046 = priority 1, R1.049 = priority 2 (R1.049 only added when 1 doesn't cover).
- Requests live in per-semester DB collection `room_requests` (key room/day/slot), NOT in yaml
  anymore. Migrated once from `roomConstraints.<room>.reservations` via migrateRoomRequestsFromConfig
  (this semester: 48 imported, 34 approved). `booked`/Anny in yaml is ignored.
- **Workflow**: generate once (read-only `roomRequestsPreview`) → eyeball in GUI → apply once
  (`applyRoomRequestsPreview`, replace-all, NO merge; refuses to overwrite existing unless force) →
  approve/deactivate per request → send email. Never re-generate within a running semester. Extra
  rooms via `addRoomRequest`; extend a request for NTA via `updateRoomRequestTime`.
- **Time window (since 2026-12-23, decided with Oliver):** from = start − 15 min (or a larger
  `preExamMinutes`); until = the latest of slot end − 15 min (slot = fixed 150 min,
  `roomRequestSlotLength`, or the next start on the same day if earlier), start + base duration
  + Nachlauf, start + longest NTA duration + Nachlauf. Only NTAs WITHOUT `needsRoomAlone` count —
  very long extensions get a room of their own. `roomRequestWindow` in `plexams/room_request_window.go`;
  `exceedsSlot` flags windows reaching into the next slot. Before: ±15 min around the base duration.
- **Recompute** (`roomRequestTimeChanges` / `applyRoomRequestTimeChanges`): applies the rule to
  already-applied requests without regenerating. Matches the preview by room+starttime, else the
  slot's widest window. Windows only GROW (manual extensions survive).
- **A growing window resets `approved`** — enforced in SQL (`SetRoomRequestWindow`), so manual
  `updateRoomRequestTime` follows the same rule.
- **Validation (since 2026-12-28, Michael):** `ValidateRoomsNeedRequest` used to demand that a request
  ends strictly AFTER the exam; one ending at the same minute was reported as "no request". Equal times
  now cover it, and a request that is really too short is reported with its times.
- **Change mails:** `room_request.sent_from/sent_until/sent_active` = what the building management was
  last told (NULL = never). First mail (`sendEmailRoomRequests`, gated by `roomRequestsSent`) and the
  repeatable follow-up `sendEmailRoomRequestChanges` (template `roomRequestChangesEmail.md.tmpl`:
  Zusätzlich benötigt / Geänderte Zeiten (bisher …) / Nicht mehr benötigt) both record it after a real
  send. Migration 00027 backfilled it for semesters with `roomRequestsSent` set. `force`-regenerating
  the requests discards the sent state too.
- Email goes to `semesterConfig.emails.roomManagement` (dry run → testmail).

See [[emails-over-graphql]], [[gui-and-cli-sync]], [[cli-to-gui-migration]].
