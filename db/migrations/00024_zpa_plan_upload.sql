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

-- The plan already uploaded before uploads were recorded (the preliminary plan of
-- 2026-WS) is taken from the ZPA mirror on the exam, which the nightly import keeps up
-- to date -- once per semester that has times in the ZPA, as a base of scope zpa, dated
-- to the last logged plan upload. Done here, so the base exists before anyone uploads
-- again and the mirror moves on.
insert into zpa_plan_upload (semester_id, uploaded_at, scope)
select e.semester_id,
       coalesce((select max(s.logged_at) from sync_log s
                 where s.semester_id = e.semester_id and s.operation like 'zpa-upload-plan-%'), now()),
       'zpa'
from exam e
where e.source = 'zpa' and e.zpa_date ~ '^\d{4}-\d{2}-\d{2}$' and e.zpa_starttime ~ '^\d{2}:\d{2}'
group by e.semester_id;

insert into zpa_plan_upload_exam (semester_id, upload_id, ancode, starttime)
select e.semester_id, u.id, e.ancode,
       (e.zpa_date || ' ' || e.zpa_starttime)::timestamp at time zone 'Europe/Berlin'
from exam e
join zpa_plan_upload u on u.semester_id = e.semester_id and u.scope = 'zpa'
where e.source = 'zpa' and e.zpa_date ~ '^\d{4}-\d{2}-\d{2}$' and e.zpa_starttime ~ '^\d{2}:\d{2}';

-- +goose Down

drop table zpa_plan_upload_exam;
drop table zpa_plan_upload;
