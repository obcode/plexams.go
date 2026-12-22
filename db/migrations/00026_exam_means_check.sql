-- The comparison of the aids (Hilfsmittel) an examer entered in the ZPA with our
-- EXaHM/SEB marking is computed on every read (plexams/exam_means_check.go). What is
-- stored here is only what a planner did about a deviation: accepted it as fitting
-- (with a note, valid as long as aids and marking stay the same -- the fingerprint),
-- or asked the examer by mail.

-- +goose Up

create table exam_means_check (
    semester_id          text not null,
    ancode               integer not null,
    accepted_note        text,
    accepted_by          text,
    accepted_at          timestamptz,
    accepted_fingerprint text,
    inquiry_sent_at      timestamptz,
    inquiry_sent_by      text,

    primary key (semester_id, ancode),
    foreign key (semester_id, ancode) references exam(semester_id, ancode) on delete cascade
);

-- +goose Down

drop table exam_means_check;
