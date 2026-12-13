-- Manual changes to exam times, with the time before and after, so the Terminplan
-- page can show the latest changes and undo one. The mutation log only keeps the
-- call arguments -- the new time, never the old one -- so it cannot undo anything.
--
-- An undo is a change of its own (undoes_id points at the change it reverts), and the
-- reverted change is marked undone. Undoing an undo is therefore a redo.

-- +goose Up

create table exam_time_change (
    id            bigint generated always as identity primary key,
    semester_id   text not null references semester(id) on delete cascade,
    changed_at    timestamptz not null default now(),
    user_email    text,
    -- setExamTime | fixExamTime | undo
    operation     text not null,
    ancode        integer not null,
    old_starttime timestamptz,
    old_locked    boolean not null default false,
    new_starttime timestamptz,
    new_locked    boolean not null default false,
    undoes_id     bigint,
    undone_at     timestamptz,
    undone_by     text,

    unique (semester_id, id),
    foreign key (semester_id, undoes_id) references exam_time_change(semester_id, id)
        on delete set null (undoes_id)
);

create index exam_time_change_recent_idx on exam_time_change (semester_id, changed_at desc);

-- +goose Down

drop table exam_time_change;
