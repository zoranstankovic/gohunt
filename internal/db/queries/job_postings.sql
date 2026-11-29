-- name: ImportJobPosting :one
INSERT INTO job_postings (
    user_id,
    company_id,
    source,
    external_id,
    title,
    location,
    description,
    external_url,
    triage_status,
    published_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'new', $9)
ON CONFLICT (user_id, source, external_id) WHERE external_id IS NOT NULL DO NOTHING
RETURNING id, user_id, company_id, source, external_id, title, location, description, external_url, triage_status, published_at, imported_at, created_at, updated_at;

-- name: CreateManualJobPosting :one
INSERT INTO job_postings (
    user_id,
    company_id,
    source,
    external_id,
    title,
    location,
    description,
    external_url,
    triage_status,
    published_at
)
VALUES ($1, $2, 'manual', NULL, $3, $4, $5, $6, 'new', $7)
RETURNING id, user_id, company_id, source, external_id, title, location, description, external_url, triage_status, published_at, imported_at, created_at, updated_at;

-- name: GetJobPostingByID :one
SELECT
    sqlc.embed(jp),
    c.name AS company_name
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.id = $1 AND jp.user_id = $2;

-- name: GetJobPostingByExternalID :one
SELECT
    sqlc.embed(jp),
    c.name AS company_name
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = $1 AND jp.source = $2 AND jp.external_id = $3;

-- name: ListJobPostingsByUser :many
SELECT
    sqlc.embed(jp),
    c.name AS company_name
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = $1
ORDER BY jp.imported_at DESC, jp.id DESC;

-- name: ListJobPostingsByCompany :many
SELECT
    sqlc.embed(jp),
    c.name AS company_name
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = $1 AND jp.company_id = $2
ORDER BY jp.imported_at DESC, jp.id DESC;

-- name: ListImportedExternalIDs :many
SELECT external_id, id
FROM job_postings
WHERE user_id = $1
  AND source = $2
  AND external_id = ANY(sqlc.arg(external_ids)::text[]);

-- name: ListJobPostingsFiltered :many
SELECT
    sqlc.embed(jp),
    c.name AS company_name
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = sqlc.arg(user_id)
  AND jp.triage_status = sqlc.arg(triage_status)
  AND (sqlc.narg(company_id)::uuid IS NULL OR jp.company_id = sqlc.narg(company_id)::uuid)
  AND (
      sqlc.narg(query)::text IS NULL
      OR jp.title ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR c.name ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR COALESCE(jp.location, '') ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR jp.description ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
  )
ORDER BY jp.imported_at DESC, jp.id DESC
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: CountJobPostingsByTriageStatus :one
SELECT
    COUNT(*) FILTER (WHERE jp.triage_status = 'new')::bigint AS new_count,
    COUNT(*) FILTER (WHERE jp.triage_status = 'saved')::bigint AS saved_count,
    COUNT(*) FILTER (WHERE jp.triage_status = 'dismissed')::bigint AS dismissed_count
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = sqlc.arg(user_id)
  AND (sqlc.narg(company_id)::uuid IS NULL OR jp.company_id = sqlc.narg(company_id)::uuid)
  AND (
      sqlc.narg(query)::text IS NULL
      OR jp.title ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR c.name ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR COALESCE(jp.location, '') ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
      OR jp.description ILIKE '%' || sqlc.narg(query)::text || '%' ESCAPE '\'
  );

-- name: UpdateJobPostingTriageStatus :one
UPDATE job_postings jp
SET triage_status = sqlc.arg(triage_status),
    updated_at = NOW()
FROM companies c
WHERE jp.id = sqlc.arg(id)
  AND jp.user_id = sqlc.arg(user_id)
  AND c.id = jp.company_id
  AND c.user_id = jp.user_id
RETURNING sqlc.embed(jp), c.name AS company_name;
