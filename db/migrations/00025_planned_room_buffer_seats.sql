-- The free-seat buffer an exam asked for ("Platz-Puffer", additional_seats) is seated by
-- the room generator as placeholder seats. They take real seats in a room, but had no
-- trace in the plan: the students table only holds real students. buffer_seats keeps how
-- many of an exam's placeholder seats ended up in this room, so the planners can see the
-- buffer in the room plan and the occupancy adds up.

-- +goose Up

alter table planned_room
    add column buffer_seats int not null default 0 check (buffer_seats >= 0);

-- the view was created with pr.*, which PostgreSQL expands once; recreate it so it
-- carries the new column.
drop view planned_room_v;
create view planned_room_v as
    select pr.*, pe.starttime
    from planned_room pr
    join plan_entry pe using (semester_id, ancode);

-- +goose Down

drop view planned_room_v;
alter table planned_room drop column buffer_seats;
create view planned_room_v as
    select pr.*, pe.starttime
    from planned_room pr
    join plan_entry pe using (semester_id, ancode);
