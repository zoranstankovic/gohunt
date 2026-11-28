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
    jp.id,
    jp.user_id,
    jp.company_id,
    c.name AS company_name,
    jp.source,
    jp.external_id,
    jp.title,
    jp.location,
    jp.description,
    jp.external_url,
    jp.triage_status,
    jp.published_at,
    jp.imported_at,
    jp.created_at,
    jp.updated_at
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.id = $1 AND jp.user_id = $2;

-- name: GetJobPostingByExternalID :one
SELECT
    jp.id,
    jp.user_id,
    jp.company_id,
    c.name AS company_name,
    jp.source,
    jp.external_id,
    jp.title,
    jp.location,
    jp.description,
    jp.external_url,
    jp.triage_status,
    jp.published_at,
    jp.imported_at,
    jp.created_at,
    jp.updated_at
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = $1 AND jp.source = $2 AND jp.external_id = $3;

-- name: ListJobPostingsByUser :many
SELECT
    jp.id,
    jp.user_id,
    jp.company_id,
    c.name AS company_name,
    jp.source,
    jp.external_id,
    jp.title,
    jp.location,
    jp.description,
    jp.external_url,
    jp.triage_status,
    jp.published_at,
    jp.imported_at,
    jp.created_at,
    jp.updated_at
FROM job_postings jp
JOIN companies c ON c.id = jp.company_id AND c.user_id = jp.user_id
WHERE jp.user_id = $1
ORDER BY jp.imported_at DESC, jp.id DESC;

-- name: ListJobPostingsByCompany :many
SELECT
    jp.id,
    jp.user_id,
    jp.company_id,
    c.name AS company_name,
    jp.source,
    jp.external_id,
    jp.title,
    jp.location,
    jp.description,
    jp.external_url,
    jp.triage_status,
    jp.published_at,
    jp.imported_at,
    jp.created_at,
    jp.updated_at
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
