---
name: anny-resource-id
description: Anny bookings are mapped to rooms via Room.annyResourceId (migration 00021); the note "Ressource: T 3.0xx" is only a fallback. T3.021 = resource 109361 was invisible before (2026-12-10).
metadata:
  type: project
---

The Anny bookings API returns the resource only as an id inside
`meta.booking_group_identifier` (`resource:109361-service:…`). The room name used to come
**only** from the note `Ressource: T 3.015`, which exists solely on bookings migrated from
anny.co. T3.021 (resource 109361) never had such a booking, so all its bookings were stored
with `room = ''` and ignored by the room planning: an EXaHM NTA could not get T3.021 even when
it was booked (found by Michael, 390 Softwareentwicklung II, 18.01.2027).

**Fix (2026-12-10):** `Room.annyResourceId` (column `room.anny_resource_id`, unique when set,
GraphQL on `Room` and `RoomInput`, editable in the room form). Migration 00021 fills in
T3.015=107641, T3.016=107644, T3.017=109360, T3.021=109361, T3.023=109370. `anny.assignRooms`:
master-data id wins, note is the fallback, a note-derived name is carried over to the other
bookings of the same resource. Unmapped resources are printed as a hint in the import output.
Existing stored bookings are only remapped by the next Anny import (nightly sync or the
button).

A new T-building room in Anny needs its resource id entered on the room — the import hint
names the id.

Companion solver change: soft constraint `nta-alone-small` + construction `chooseAloneRoom`
(the old best-fit picked the LARGEST empty room for an NTA-alone seat). Order for an EXaHM
NTA: T3.021 → empty booked T-room → own fallback R1.011. See [[roomplan-solver]].
