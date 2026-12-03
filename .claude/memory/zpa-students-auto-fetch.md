---
name: zpa-students-auto-fetch
description: Generating the assembled exams fetches missing ZPA student records (e-mail addresses) itself; the manual import is only a full refresh
metadata:
  type: project
---

Until 2026-12-03 the ZPA student records (`zpa_student`, above all the e-mail address
shown in registration mails/CSV/MD) were only filled by the manual "Studierende aus dem
ZPA laden" (`importStudentsFromZPA`, `GetStudentsFromZPA`). In the PostgreSQL era nobody
ran it, the table stayed empty, and the registration mails marked every student
"nicht im ZPA".

Now `PrepareAssembledExams` first calls `FetchMissingZPAStudents`: only mtknrs without a
stored record are asked (8 parallel `get_student_info` requests), found ones are upserted
(`db.UpsertZPAStudents`), the rest is left alone. A first run asks every registered
student once (~1500 in 2026-WS); later runs only new registrations plus the students of
other faculties, whom the ZPA does not know. A ZPA failure is logged at warn level and
the generation continues with what is stored.

**Why:** the e-mail addresses must not depend on a manual step nobody remembers.

**How to apply:** do not move the fetch out of the generation without another automatic
trigger. Records already stored are not refreshed here; that is what the manual import
(full replace) is for.
