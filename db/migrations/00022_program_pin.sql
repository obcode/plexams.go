-- Joint study programs (MUC.DAI, MUC.HEALTH ...) whose exam times are agreed with the
-- other faculties' planners and must stay put: "Terminplan generieren" keeps every exam
-- that students of a held program write where it is. Kept apart from the per-exam lock,
-- so releasing a program never releases an exam locked by hand.

-- +goose Up

create table program_pin (
    semester_id text not null references semester(id) on delete cascade,
    program     text not null,
    pinned_at   timestamptz not null default now(),

    primary key (semester_id, program)
);

-- +goose Down

drop table program_pin;
