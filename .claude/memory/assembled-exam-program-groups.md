---
name: assembled-exam-program-groups
description: How an assembled exam treats students listed in several Sammellisten or enrolled in a program without its own list (dedupe, extra group withoutPrimussList, mails); decided 2026-12-02
metadata:
  type: project
---

A Primuss Sammelliste belongs to a program, but the students on it are not
necessarily enrolled in it (column `Stg` = `studentreg.student_program` =
`StudentReg.Program`). Found on 2026-12-02 through the ZPA upload (exam 246).

**Assembled exams** (`PrepareAssembledExams`, plexams/assembledExams.go):
1. `dedupeAcrossPrograms`: a student in several lists of one exam stays in the
   list of the program of enrolment, otherwise the first; taken out of the others
   with the NTA; reported in `AssembledExam.duplicateRegs`.
2. `moveToEnrolmentPrograms`: a student whose `Stg` is a program of the master
   data, differs in its letters from the list (DC vs DC-M is the same) and has no
   list of its own at the exam is moved into an extra group
   (`EnhancedPrimussExam.withoutPrimussList`, exam.ancode = ZPA ancode). Example:
   Master IN student repeating a Bachelor module via the WD list. Other faculties'
   programs (RS) stay where they came from.
3. `studentRegsCount` and the NTAs count each student once.
Consumers iterating `PrimussExams` by program (ICS, CSV, draft PDF, program list,
LBA mail) therefore include the extra group, on purpose.

**Registration mail to the examiner** (`examForMail`): the same move, but for
every program incl. other faculties (RS), on a copy; the templates mark such a
section. A template overridden in the GUI lacks that hint but still lists the
section.

**ZPA upload** sends the student's own program and each (ancode, mtknr) once —
see [[program-code-degree-suffix]] and [[zpa-upload-via-gui]].

User decisions (2026-12-02): only master-data programs get a group; same
letters are not moved; ICS per program may include them.
