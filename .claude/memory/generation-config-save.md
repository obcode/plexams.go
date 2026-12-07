---
name: generation-config-save
description: "setGenerationConfig dropped the eight room-planning fields; since PostgreSQL the config saved that way could not be read again (empty enum). Fixed 2026-12-07 with a completeness test and repair migration 00019"
metadata:
  node_type: memory
  type: project
---

Found 2026-12-07 while adding `tbauBorrowSeats`: the first "Parameter speichern" on a
database without a stored config made `generationConfig` fail with
`" is not a valid RoomHeatConstraintMode"`.

**Cause.** The resolver built `model.GenerationConfig` from the input field by field and
never listed the `room*` fields (heat mode, six weights, baseline hour) -- since the day
they were added. Every save, from any page, stored them as zero and `roomHeatMode: ""`.
Under MongoDB that only meant the room weights never stuck (reading backfills a zero
`RoomUnplaced` from the defaults). In PostgreSQL the config is a jsonb blob decoded with
`json.Unmarshal`, and gqlgen's generated enum `UnmarshalJSON` rejects `""` -- so the whole
config became unreadable, and with it every page and run that loads it.

**Fix.**
- `graph/generation_config_input.go`: `generationConfigFromInput`, outside the resolver
  file so `TestGenerationConfigFromInputCopiesEveryField` can check by reflection that
  every input field arrives. A new field in `GenerationConfigInput` that is not copied
  fails that test.
- `Plexams.SetGenerationConfig` runs `fillRoomWeightDefaults` before storing: never store
  what cannot be read back.
- Migration `00019_generation_config_heat_mode.sql` sets an empty stored `roomHeatMode` to
  `AUTO` (a data repair in goose is fine here: the table is global, not per semester, and
  the statement is idempotent).

**How to apply.** A new generation setting needs: the field in both GraphQL types, one
line in `generationConfigFromInput`, and -- if a stored 0 must differ from "missing" -- a
nullable type with a default in `fillExamWeightDefaults` and a keep-the-stored-value branch
in `SetGenerationConfig` (see `tbauReductionPercent`, `tbauBorrowSeats`). The db round-trip
test fills enums with valid values, so it never saw this.
