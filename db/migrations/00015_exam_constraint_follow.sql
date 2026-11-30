-- Two planner constraints for exams the registration data does not carry.
--
-- plan_without_regs: the exam schedule generator skips our own exams with no
-- registrations; this keeps such an exam in the generation.
--
-- same_time_and_room_as: the exam "follows" another exam of this semester. It is
-- never scheduled by itself; its time and its rooms are copied from that exam.
-- The motivating case: a second ZPA exam (reversed examiner order) that was
-- forgotten, has no Primuss registrations and must sit together with the first.
-- Deleting the followed exam only clears the link, never the follower's row.

-- +goose Up

alter table exam_constraint add column plan_without_regs boolean not null default false;
alter table exam_constraint add column same_time_and_room_as int;
alter table exam_constraint add constraint exam_constraint_follow_fk
    foreign key (semester_id, same_time_and_room_as) references exam(semester_id, ancode)
    on delete set null (same_time_and_room_as);
alter table exam_constraint add constraint exam_constraint_follow_not_self
    check (same_time_and_room_as is null or same_time_and_room_as <> ancode);

-- +goose Down

alter table exam_constraint drop constraint exam_constraint_follow_not_self;
alter table exam_constraint drop constraint exam_constraint_follow_fk;
alter table exam_constraint drop column same_time_and_room_as;
alter table exam_constraint drop column plan_without_regs;
