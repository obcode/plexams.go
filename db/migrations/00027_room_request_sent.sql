-- What the building management was last told about a room request, so that after
-- the first room-request mail follow-up mails can list only the differences: new
-- requests, changed time ranges (old -> new) and cancelled ones.
--
-- All three columns are NULL for a request the building management has never heard
-- of. sent_active = false means the request was cancelled in an earlier mail.

-- +goose Up

alter table room_request
    add column sent_from   timestamptz,
    add column sent_until  timestamptz,
    add column sent_active boolean,
    add constraint room_request_sent_complete check (
        (sent_from is null) = (sent_until is null)
        and (sent_from is null) = (sent_active is null)
    );

-- Where the room-request mail has already gone out, it listed every active request
-- with its current time range. Inactive ones were not in it.
update room_request rr
set sent_from = rr.valid_from, sent_until = rr.valid_until, sent_active = true
where rr.active
  and exists (
      select 1 from planning_state ps
      where ps.semester_id = rr.semester_id and ps.condition_key = 'roomRequestsSent'
  );

-- +goose Down

alter table room_request
    drop constraint room_request_sent_complete,
    drop column sent_active,
    drop column sent_until,
    drop column sent_from;
