-- The report of the last EXaHM/SEB phase run. One row per semester; a new run
-- replaces it.

-- name: GetExamRoomsPhaseRun :one
select finished_at, started_by, report, format_version
from exam_rooms_phase_run
where semester_id = $1;

-- name: UpsertExamRoomsPhaseRun :exec
insert into exam_rooms_phase_run (semester_id, finished_at, started_by, report, format_version)
values ($1, $2, $3, $4, $5)
on conflict (semester_id) do update set
    finished_at    = excluded.finished_at,
    started_by     = excluded.started_by,
    report         = excluded.report,
    format_version = excluded.format_version;
