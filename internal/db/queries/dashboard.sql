-- name: CountDashboardApplicationsByStage :many
SELECT
    stage,
    COUNT(*)::bigint AS count
FROM applications
WHERE user_id = $1
GROUP BY stage;

-- name: CountDashboardNewJobPostings :one
SELECT COUNT(*)::bigint AS count
FROM job_postings
WHERE user_id = $1
  AND triage_status = 'new';

-- name: ListDashboardUpcomingFollowUps :many
SELECT
    a.id,
    c.name AS company_name,
    a.role_title,
    a.stage,
    a.next_step_at
FROM applications a
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = sqlc.arg(user_id)
  AND a.next_step_at IS NOT NULL
  AND a.next_step_at >= sqlc.arg(from_time)
  AND a.stage NOT IN ('rejected', 'withdrawn', 'ghosted')
ORDER BY a.next_step_at ASC, a.id ASC
LIMIT sqlc.arg(row_limit);

-- name: ListDashboardRecentStatusHistory :many
SELECT
    h.id,
    h.application_id,
    c.name AS company_name,
    a.role_title,
    h.from_stage,
    h.to_stage,
    h.note,
    h.changed_at
FROM application_status_history h
JOIN applications a ON a.id = h.application_id
JOIN companies c ON c.id = a.company_id AND c.user_id = a.user_id
WHERE a.user_id = sqlc.arg(user_id)
ORDER BY h.changed_at DESC, h.id DESC
LIMIT sqlc.arg(row_limit);
