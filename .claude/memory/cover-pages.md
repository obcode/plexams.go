---
name: cover-pages
description: Deckblätter (Niederschrift) are generated in plexams since 2026-12-09 (gofpdf, Liberation Sans, HM logo); exam means (Hilfsmittel) still missing until the ZPA delivers them
metadata:
  type: project
---

The cover pages ("Niederschrift über die schriftliche Prüfung", one page per exam and
room, one PDF per examer) used to be made outside plexams with Python+LaTeX from
`/download/planned-rooms.json` plus a crawl of the ZPA web pages. Since 2026-12-09 plexams
generates them itself:

- Layout: `plexams/pdfgen/cover_page.go`, plain gofpdf (maroto v1 has no framed box or
  absolute positions). Font Liberation Sans 2.x via `github.com/go-fonts/liberation`
  (SIL OFL; the Debian TTFs in the container are the old GPL 1.07 version, don't embed
  those). Logo `pdfgen/assets/hm-logo.png` was extracted from an old LaTeX cover page
  (2000×545 RGBA); hm.edu offers no logo download.
- Data: `plexams/cover_pages.go` `examRooms()` merges planned_room rows per exam and room;
  the planned-rooms JSON export uses the same helper. Reserve rooms get their own page
  with that room's invigilator (they hold planned students; only unpublished in the ZPA).
  The slot's reserve invigilator never appears on a cover page.
- Download `GET /download/pdf/cover-pages` (ZIP, `deckblatt-<examerID>.pdf`) and
  `?examer=<id>`. Mail: upload overrides, else generated, else `coverPages.dir`.

**Open:** "Zugelassene Hilfsmittel" stays empty. The ZPA team was asked (2026-12) to add
the exam means to `GET /api/exams` (free text, structured if available). Examers may only
change them at the start of the semester, so the regular ZPA exam import is enough, no
live fetch. When the field arrives: add it to `model.ZPAExam`, store it in `exam`, set
`CoverPage.ExamMeans`.
