-- +goose Up
-- +goose StatementBegin
CREATE TABLE applications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    job_posting_id UUID REFERENCES job_postings(id) ON DELETE SET NULL,
    role_title TEXT NOT NULL,
    stage TEXT NOT NULL DEFAULT 'wishlist' CHECK (
        stage IN ('wishlist', 'applied', 'interviewing', 'offer', 'rejected', 'withdrawn', 'ghosted')
    ),
    applied_at TIMESTAMPTZ,
    next_step_at TIMESTAMPTZ,
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_applications_user_job_posting
    ON applications (user_id, job_posting_id)
    WHERE job_posting_id IS NOT NULL;

CREATE INDEX idx_applications_user_stage_updated_at
    ON applications (user_id, stage, updated_at DESC, id DESC);

CREATE INDEX idx_applications_user_company
    ON applications (user_id, company_id, updated_at DESC, id DESC);

CREATE TABLE application_status_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id UUID NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    from_stage TEXT CHECK (
        from_stage IS NULL OR from_stage IN ('wishlist', 'applied', 'interviewing', 'offer', 'rejected', 'withdrawn', 'ghosted')
    ),
    to_stage TEXT NOT NULL CHECK (
        to_stage IN ('wishlist', 'applied', 'interviewing', 'offer', 'rejected', 'withdrawn', 'ghosted')
    ),
    note TEXT NOT NULL DEFAULT '',
    changed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX idx_application_status_history_app_changed_at
    ON application_status_history (application_id, changed_at ASC, id ASC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS application_status_history;
DROP TABLE IF EXISTS applications;
-- +goose StatementEnd
