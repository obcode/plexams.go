-- The EXaHM/SEB phase now proposes which exam sits in which T-building room and
-- stores that proposal where room planning already looks: pre_planned_room. The
-- flag tells the proposal apart from what the planner pinned by hand, so a new
-- run can replace its own rows without touching the hand-entered ones.

-- +goose Up

alter table pre_planned_room add column generated boolean not null default false;

-- +goose Down

alter table pre_planned_room drop column generated;
