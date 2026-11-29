-- name: CreateSavedSearch :one
INSERT INTO saved_searches (
    user_id,
    name,
    source,
    query_was,
    query_wo,
    radius_km,
    include_temp_agency,
    sync_interval_minutes,
    enabled,
    next_sync_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at;

-- name: GetSavedSearchByID :one
SELECT id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at
FROM saved_searches
WHERE id = $1 AND user_id = $2;

-- name: ListSavedSearchesByUser :many
SELECT id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at
FROM saved_searches
WHERE user_id = $1
ORDER BY created_at DESC, id DESC;

-- name: UpdateSavedSearch :one
UPDATE saved_searches
SET name = $3,
    query_was = $4,
    query_wo = $5,
    radius_km = $6,
    include_temp_agency = $7,
    sync_interval_minutes = $8,
    enabled = $9,
    next_sync_at = CASE
        WHEN NOT $9::boolean THEN NULL
        WHEN last_synced_at IS NOT NULL THEN last_synced_at + make_interval(mins => $8::integer)
        ELSE COALESCE(next_sync_at, NOW())
    END,
    updated_at = NOW()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at;

-- name: ToggleSavedSearchEnabled :one
UPDATE saved_searches
SET enabled = NOT enabled,
    next_sync_at = CASE
        WHEN NOT enabled THEN NOW()
        ELSE NULL
    END,
    updated_at = NOW()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at;

-- name: DeleteSavedSearch :execrows
DELETE FROM saved_searches
WHERE id = $1 AND user_id = $2;

-- name: ClaimDueSavedSearches :many
WITH due AS (
    SELECT id
    FROM saved_searches
    WHERE enabled = true
      AND (next_sync_at IS NULL OR next_sync_at <= sqlc.arg(now)::timestamptz)
    ORDER BY next_sync_at ASC NULLS FIRST, id ASC
    LIMIT sqlc.arg(batch_limit)::integer
    FOR UPDATE SKIP LOCKED
)
UPDATE saved_searches s
SET next_sync_at = sqlc.arg(lease_until)::timestamptz,
    updated_at = NOW()
FROM due
WHERE s.id = due.id
RETURNING s.id, s.user_id, s.name, s.source, s.query_was, s.query_wo, s.radius_km, s.include_temp_agency, s.sync_interval_minutes, s.enabled, s.last_synced_at, s.next_sync_at, s.last_error, s.created_at, s.updated_at;

-- name: RecordSavedSearchSyncResult :one
UPDATE saved_searches
SET last_synced_at = COALESCE(sqlc.narg(last_synced_at)::timestamptz, last_synced_at),
    next_sync_at = CASE
        WHEN enabled THEN sqlc.arg(next_sync_at)::timestamptz
        ELSE NULL
    END,
    last_error = sqlc.narg(last_error)::text,
    updated_at = NOW()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, name, source, query_was, query_wo, radius_km, include_temp_agency, sync_interval_minutes, enabled, last_synced_at, next_sync_at, last_error, created_at, updated_at;
