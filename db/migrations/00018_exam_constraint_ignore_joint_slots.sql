-- A planner constraint that lifts the joint-program reservation for one exam.
--
-- The exam schedule generator restricts every exam a joint-program student
-- (MUC.DAI, MUC.HEALTH) is registered for to that program's reserved times.
-- For a large exam with only a handful of such students the planner may decide,
-- after checking their other exams by hand, to plan it at any time instead.
-- ignore_joint_slots lifts only that restriction; the students' conflicts with
-- their other exams still count.

-- +goose Up

alter table exam_constraint add column ignore_joint_slots boolean not null default false;

-- +goose Down

alter table exam_constraint drop column ignore_joint_slots;
