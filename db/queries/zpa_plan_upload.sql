-- name: InsertZPAPlanUpload :one
insert into zpa_plan_upload (semester_id, user_email, scope)
values ($1, $2, $3)
returning *;

-- name: InsertZPAPlanUploadExam :exec
insert into zpa_plan_upload_exam (semester_id, upload_id, ancode, starttime, rooms)
values ($1, $2, $3, $4, $5);

-- name: ListZPAPlanUploads :many
select u.*, (select count(*) from zpa_plan_upload_exam e where e.upload_id = u.id)::int as exams
from zpa_plan_upload u
where u.semester_id = $1
order by u.uploaded_at desc, u.id desc;

-- name: ListZPAPlanUploadExams :many
select ancode, starttime, rooms from zpa_plan_upload_exam
where semester_id = $1 and upload_id = $2
order by ancode;
