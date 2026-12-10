-- Allowed aids (Hilfsmittel) per exam, delivered by the ZPA since 2026-12:
-- the selected catalogue entries as json ([{id, short_name, name}]) and the
-- examer's own free text. Both are only read back with the exam, never queried.

-- +goose Up

alter table exam
    add column exam_means       jsonb not null default '[]'::jsonb,
    add column extra_exam_means text  not null default '';

-- +goose Down

alter table exam
    drop column exam_means,
    drop column extra_exam_means;
