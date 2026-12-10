-- name: ListPinnedPrograms :many
select program from program_pin
where semester_id = $1
order by program;

-- name: PinProgram :exec
insert into program_pin (semester_id, program)
values ($1, $2)
on conflict do nothing;

-- name: UnpinProgram :exec
delete from program_pin
where semester_id = $1 and program = $2;
