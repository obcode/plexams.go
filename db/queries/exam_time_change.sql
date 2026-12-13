-- name: InsertExamTimeChange :one
insert into exam_time_change (
    semester_id, user_email, operation, ancode,
    old_starttime, old_locked, new_starttime, new_locked, undoes_id
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
returning *;

-- name: ListExamTimeChanges :many
select * from exam_time_change
where semester_id = @semester_id
order by changed_at desc, id desc
limit nullif(@max_rows::int, 0);

-- name: GetExamTimeChange :one
select * from exam_time_change
where semester_id = $1 and id = $2;

-- Claims a change for an undo: only one undo wins, a second one finds no row.
-- name: MarkExamTimeChangeUndone :one
update exam_time_change
set undone_at = now(), undone_by = $3
where semester_id = $1 and id = $2 and undone_at is null
returning *;

-- name: ClearExamTimeChangeUndone :exec
update exam_time_change
set undone_at = null, undone_by = null
where semester_id = $1 and id = $2;
