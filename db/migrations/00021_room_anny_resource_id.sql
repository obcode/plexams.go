-- The Anny resource a room is booked as. The bookings API names the resource only
-- as an id (in booking_group_identifier); the room name appeared only in the note of
-- bookings migrated from anny.co. A room booked solely in the new Anny (T3.021) was
-- therefore never recognised. With the id on the room the import maps every booking.
--
-- The ids of the T-building rooms are known; the update is a no-op on a database
-- without them.

-- +goose Up

alter table room add column anny_resource_id text;

create unique index room_anny_resource_id_key on room (anny_resource_id)
    where anny_resource_id is not null;

update room set anny_resource_id = v.id
from (values
    ('T3.015', '107641'),
    ('T3.016', '107644'),
    ('T3.017', '109360'),
    ('T3.021', '109361'),
    ('T3.023', '109370')
) as v(name, id)
where room.name = v.name;

-- +goose Down

drop index room_anny_resource_id_key;
alter table room drop column anny_resource_id;
