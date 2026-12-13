-- The plan as it was uploaded to the ZPA, one row per upload plus its exams, so the
-- planners can see what changed since (e.g. since the preliminary plan) and agree on it
-- with the planners of the other faculties. The ZPA mirror on the exam (zpa_date,
-- zpa_starttime) cannot serve as that base: the next upload overwrites it.
--
-- scope: exams | exams-rooms | exams-rooms-invigilators for an upload; zpa for a base
-- read back from the ZPA (an upload made before uploads were recorded).

-- +goose Up

create table zpa_plan_upload (
    id          bigint generated always as identity primary key,
    semester_id text not null references semester(id) on delete cascade,
    uploaded_at timestamptz not null default now(),
    user_email  text,
    scope       text not null,

    unique (semester_id, id)
);

create index zpa_plan_upload_recent_idx on zpa_plan_upload (semester_id, uploaded_at desc);

create table zpa_plan_upload_exam (
    semester_id text not null,
    upload_id   bigint not null,
    -- the ZPA ancode, as uploaded
    ancode      integer not null,
    starttime   timestamptz not null,
    -- room names as uploaded; empty when the upload carried no rooms
    rooms       text[] not null default '{}',

    primary key (upload_id, ancode),
    foreign key (semester_id, upload_id) references zpa_plan_upload(semester_id, id) on delete cascade
);

-- +goose Down

drop table zpa_plan_upload_exam;
drop table zpa_plan_upload;
