-- name: CreateCompany :one
INSERT INTO companies (
    user_id,
    name,
    normalized_name,
    external_employer_hash,
    ats_name,
    careers_url,
    website_url,
    notes
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at;

-- name: GetCompanyByID :one
SELECT id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at
FROM companies
WHERE id = $1 AND user_id = $2;

-- name: GetCompanyByExternalEmployerHash :one
SELECT id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at
FROM companies
WHERE user_id = $1 AND external_employer_hash = $2
ORDER BY created_at ASC, id ASC
LIMIT 1;

-- name: GetCompanyByNormalizedName :one
SELECT id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at
FROM companies
WHERE user_id = $1 AND normalized_name = $2;

-- name: SetCompanyExternalEmployerHash :one
UPDATE companies
SET external_employer_hash = $3,
    updated_at = NOW()
WHERE id = $1 AND user_id = $2 AND external_employer_hash IS NULL
RETURNING id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at;

-- name: ListCompaniesByUser :many
SELECT id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at
FROM companies
WHERE user_id = $1
ORDER BY normalized_name ASC, id ASC;

-- name: SearchCompaniesByUser :many
SELECT id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at
FROM companies
WHERE user_id = $1
  AND (
      name ILIKE '%' || sqlc.arg(query)::text || '%' ESCAPE '\'
      OR COALESCE(ats_name, '') ILIKE '%' || sqlc.arg(query)::text || '%' ESCAPE '\'
  )
ORDER BY normalized_name ASC, id ASC;

-- name: UpdateCompany :one
UPDATE companies
SET name = $3,
    normalized_name = $4,
    ats_name = $5,
    careers_url = $6,
    website_url = $7,
    notes = $8,
    updated_at = NOW()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, name, normalized_name, external_employer_hash, ats_name, careers_url, website_url, notes, created_at, updated_at;

-- name: DeleteCompany :execrows
DELETE FROM companies
WHERE id = $1 AND user_id = $2;
