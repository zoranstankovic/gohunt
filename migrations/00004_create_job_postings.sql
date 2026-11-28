-- +goose Up
-- +goose StatementBegin
CREATE TABLE job_postings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    company_id UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    external_id TEXT,
    title TEXT NOT NULL,
    location TEXT,
    description TEXT NOT NULL DEFAULT '',
    external_url TEXT,
    triage_status TEXT NOT NULL DEFAULT 'new' CHECK (triage_status IN ('new', 'saved', 'dismissed')),
    published_at TIMESTAMPTZ,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_job_postings_user_source_external_id
    ON job_postings (user_id, source, external_id)
    WHERE external_id IS NOT NULL;

CREATE INDEX idx_job_postings_user_company
    ON job_postings (user_id, company_id);

CREATE INDEX idx_job_postings_user_imported_at
    ON job_postings (user_id, imported_at DESC, id DESC);

CREATE INDEX idx_companies_user_external_employer_hash
    ON companies (user_id, external_employer_hash)
    WHERE external_employer_hash IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_companies_user_external_employer_hash;
DROP TABLE IF EXISTS job_postings;
-- +goose StatementEnd
