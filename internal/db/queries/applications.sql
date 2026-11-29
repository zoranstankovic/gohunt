-- name: CreateApplication :one
INSERT INTO applications (
    user_id,
    company_id,
    job_posting_id,
    role_title,
    stage,
    applied_at,
    next_step_at,
    notes
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id, user_id, company_id, job_posting_id, role_title, stage, applied_at, next_step_at, notes, created_at, updated_at;

-- name: InsertApplicationStatusHistory :one
INSERT INTO application_status_history (
    application_id,
    from_stage,
    to_stage,
    note
)
VALUES ($1, $2, $3, $4)
RETURNING id, application_id, from_stage, to_stage, note, changed_at;

-- name: PromoteJobPostingTriageIfNew :exec
UPDATE job_postings
SET triage_status = 'saved',
    updated_at = NOW()
WHERE id = $1
  AND user_id = $2
  AND triage_status = 'new';

-- name: GetApplicationByID :one
SELECT
    sqlc.embed(a),
    c.name AS company_name,
    jp.title AS job_posting_title,
    jp.location AS job_posting_location,
    jp.description AS job_posting_description,
    jp.external_url AS job_posting_external_url,
    jp.source AS job_posting_source,
    jp.published_at AS job_posting_published_at
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
LEFT JOIN job_postings jp ON jp.id = a.job_posting_id AND jp.user_id = a.user_id
WHERE a.id = $1 AND a.user_id = $2;

-- name: GetApplicationByIDForUpdate :one
SELECT id, user_id, company_id, job_posting_id, role_title, stage, applied_at, next_step_at, notes, created_at, updated_at
FROM applications
WHERE id = $1 AND user_id = $2
FOR UPDATE;

-- name: GetApplicationByJobPostingID :one
SELECT
    sqlc.embed(a),
    c.name AS company_name
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = $1 AND a.job_posting_id = $2;

-- name: ListApplicationsFiltered :many
SELECT
    sqlc.embed(a),
    c.name AS company_name
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = sqlc.arg(user_id)
  AND (sqlc.narg(stage)::text IS NULL OR a.stage = sqlc.narg(stage)::text)
  AND (
      sqlc.narg(query)::text IS NULL
      OR a.role_title ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR c.name ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR a.notes ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
  )
ORDER BY a.updated_at DESC, a.id DESC;

-- name: CountApplicationsByStage :one
SELECT
    COUNT(*)::bigint AS total_count,
    COUNT(*) FILTER (WHERE a.stage = 'wishlist')::bigint AS wishlist_count,
    COUNT(*) FILTER (WHERE a.stage = 'applied')::bigint AS applied_count,
    COUNT(*) FILTER (WHERE a.stage = 'interviewing')::bigint AS interviewing_count,
    COUNT(*) FILTER (WHERE a.stage = 'offer')::bigint AS offer_count,
    COUNT(*) FILTER (WHERE a.stage = 'rejected')::bigint AS rejected_count,
    COUNT(*) FILTER (WHERE a.stage = 'withdrawn')::bigint AS withdrawn_count,
    COUNT(*) FILTER (WHERE a.stage = 'ghosted')::bigint AS ghosted_count
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = sqlc.arg(user_id)
  AND (
      sqlc.narg(query)::text IS NULL
      OR a.role_title ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR c.name ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR a.notes ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
  );

-- name: ListApplicationsByCompany :many
SELECT
    sqlc.embed(a),
    c.name AS company_name
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = $1 AND a.company_id = $2
ORDER BY a.updated_at DESC, a.id DESC;

-- name: UpdateApplicationStage :one
UPDATE applications a
SET stage = sqlc.arg(stage),
    updated_at = NOW()
FROM companies c
WHERE a.id = sqlc.arg(id)
  AND a.user_id = sqlc.arg(user_id)
  AND c.id = a.company_id
  AND c.user_id = a.user_id
RETURNING sqlc.embed(a), c.name AS company_name;

-- name: UpdateApplicationDetails :one
UPDATE applications a
SET applied_at = sqlc.narg(applied_at),
    next_step_at = sqlc.narg(next_step_at),
    notes = sqlc.arg(notes),
    updated_at = NOW()
FROM companies c
WHERE a.id = sqlc.arg(id)
  AND a.user_id = sqlc.arg(user_id)
  AND c.id = a.company_id
  AND c.user_id = a.user_id
RETURNING sqlc.embed(a), c.name AS company_name;

-- name: ListApplicationStatusHistory :many
SELECT
    h.id,
    h.application_id,
    h.from_stage,
    h.to_stage,
    h.note,
    h.changed_at
FROM application_status_history h
JOIN applications a ON a.id = h.application_id
WHERE h.application_id = $1 AND a.user_id = $2
ORDER BY h.changed_at ASC, h.id ASC;
