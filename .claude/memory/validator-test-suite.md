---
name: validator-test-suite
description: Every validator has database-backed tests since 2026-12-10; fixtures, how to run them, the bugs they found and the open product questions
metadata:
  type: project
---

Since 2026-12-10 all validators run in tests against a real PostgreSQL (before: none did,
which is how the excluded-day bug of [[constraint-days-noon]] survived). Run with
`PLEXAMS_TEST_PG_URI=postgres://plexams@127.0.0.1:5433/plexams?sslmode=disable
PLEXAMS_TEST_PG_REQUIRED=1 go test ./plexams/` — without the vars they skip silently.

Fixtures (package plexams, test files): `validate_fixture_test.go` (constraints,
conflicts, semester times: `newValFixture`, `wantLevels`, `wantFinding`),
`validate_rooms_fixture_test.go` (`newRoomFixture`, `wantClean` allows infos, `useBerlin`
— the ONE shared variant, it hands out a single *time.Location because time-keyed maps
compare the pointer), `invigilation_fixture_test.go` (`wantNoFindings` = nothing at all),
`validate_db_fixture_test.go` (`newVFix`, real `PrepareStudentRegs`, `expectFindings`;
ZPA validators against an `httptest` fake ZPA). ValidateConstraints/Conflicts skip unless
`condExamScheduleGenerated` is set. Write new cases into these files, do not add a fifth
fixture; four were written in parallel and had to be de-duplicated.

Cases every new validator test should try: day stored at noon / local midnight / midnight
UTC / 23:00 UTC the day before; off-grid start times (10:30, 13:30); exam period across the
DST switch (end of March); exactly at a limit vs one minute beyond; exams of other
faculties; missing data.

Bugs the suite found (all fixed, one commit each): constraints of off-grid exams never
checked; fixed time ignored the year; invigilation excluded days matched without year;
server crash (nil Constraints) when an examiner invigilates during own exam; own exams of
invigilators never found since PG (json key `main_examer_id`); break check compared only
neighbouring duties (invigilations and rooms); stale pre-planned invigilation blocked the
whole check; crash on a room request off the grid; NTA own room shared / NTA sitting with
others not reported; PrepareStudentRegs crash for a program without planned exam; a
hand-added registration dropped the student's NTA; ZPA checks expected data of
do-not-publish exams; ZPA invigilator check crashed (unplanned exam, empty room);
`shorterName` cut a byte, not a letter (Ö, Ü).

Decided by Oliver 2026-12-10: fixed day validated in ValidateConstraints; EXaHM/SEB booking
must cover Vorlauf + real duration + Nachlauf, longest NTA extension must fit the Nachlauf
with 5 min to spare (error otherwise); repeat-only "too close" conflicts are info.

Changed 2026-12-11 (Michael): the NTA rule is NOT a schedule error -- extending the whole
exam's Nachlauf for one NTA student makes no sense, and the NTA room is only known in the
room plan. ValidateConstraints now gives an info; ValidateRoomsNeedRequest checks each
EXaHM/SEB room against `exahmRoomWindow` (Vorlauf + exam + Nachlauf, and for a room with
NTA duration > base also until its extended end + 5 min). Ordinary (non-EXaHM) rooms keep
the old per-room check with the room's NTA duration.

Still open (pinned as `// CURRENT BEHAVIOUR, questionable`): off-grid exams in the
invigilation slots/generator and ValidateRoomsPerSlot/Blocked; ValidateRoomsNeedRequest
ignores the 15-min buffers; sameSlot/follower pointing at a deselected exam; exam unknown
to the ZPA only logged; exam on a forbidden day not reported; registrations of a program
without a Primuss list vanish; duplicate "two duties at once" findings. `runValidation`
(graph/validation_run.go) has no `recover` — a validator panic takes the server down.
