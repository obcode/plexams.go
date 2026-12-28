-- People who have to invigilate this exam, in any of its rooms (e.g. a professor of the
-- same field for a lecturer's exam). Unlike pre_planned_invigilation, which pins a person
-- to a room and a start time, this belongs to the exam and follows it when it moves.
--
-- An array like exclude_days: always read and written together with the row. The ids are
-- ZPA teacher ids, without a foreign key as in pre_planned_invigilation: the teachers are
-- source data and get replaced on every import.

-- +goose Up

alter table exam_constraint add column required_invigilators int[] not null default '{}';

-- +goose Down

alter table exam_constraint drop column required_invigilators;
