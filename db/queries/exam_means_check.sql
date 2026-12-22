-- What a planner did about a deviation between the aids and the EXaHM/SEB marking.

-- name: ListExamMeansChecks :many
select * from exam_means_check
where semester_id = $1
order by ancode;

-- name: AcceptExamMeansCheck :exec
insert into exam_means_check (semester_id, ancode, accepted_note, accepted_by, accepted_at, accepted_fingerprint)
values ($1, $2, $3, $4, now(), $5)
on conflict (semester_id, ancode) do update set
    accepted_note        = excluded.accepted_note,
    accepted_by          = excluded.accepted_by,
    accepted_at          = excluded.accepted_at,
    accepted_fingerprint = excluded.accepted_fingerprint;

-- name: ClearExamMeansCheckAcceptance :execrows
update exam_means_check set
    accepted_note = null, accepted_by = null, accepted_at = null, accepted_fingerprint = null
where semester_id = $1 and ancode = $2 and accepted_at is not null;

-- name: RecordExamMeansInquiry :exec
insert into exam_means_check (semester_id, ancode, inquiry_sent_at, inquiry_sent_by)
values ($1, $2, now(), $3)
on conflict (semester_id, ancode) do update set
    inquiry_sent_at = excluded.inquiry_sent_at,
    inquiry_sent_by = excluded.inquiry_sent_by;
