-- The report of the last EXaHM/SEB phase run (dry or written) of a semester. Until
-- now it only lived in the browser tab that started the run and was gone when the
-- tab was closed. One row per semester; the next run replaces it.
--
-- jsonb, because it is a snapshot of what a run reported and nothing queries
-- into it: the plan itself stays in plan_entry and pre_planned_room. The
-- conflict lists of the report are not part of the snapshot -- they name
-- students and are recomputed from the plan wherever they are shown.

-- +goose Up

create table exam_rooms_phase_run (
    semester_id    text        primary key references semester(id) on delete cascade,
    finished_at    timestamptz not null,
    -- display name of whoever started the run; empty when unknown.
    started_by     text        not null default '',
    report         jsonb       not null,
    format_version int         not null default 1
);

-- +goose Down

drop table exam_rooms_phase_run;
