-- +goose Up
-- +goose StatementBegin
CREATE INDEX idx_job_postings_user_triage_imported_at
    ON job_postings (user_id, triage_status, imported_at DESC, id DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_job_postings_user_triage_imported_at;
-- +goose StatementEnd
