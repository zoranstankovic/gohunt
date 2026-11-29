-- +goose Up
-- +goose StatementBegin
CREATE TABLE saved_searches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT 'arbeitsagentur',
    query_was TEXT NOT NULL DEFAULT '',
    query_wo TEXT NOT NULL DEFAULT '',
    radius_km INTEGER CHECK (radius_km IS NULL OR radius_km > 0),
    include_temp_agency BOOLEAN NOT NULL DEFAULT true,
    sync_interval_minutes INTEGER NOT NULL DEFAULT 360 CHECK (sync_interval_minutes > 0),
    enabled BOOLEAN NOT NULL DEFAULT true,
    last_synced_at TIMESTAMPTZ,
    next_sync_at TIMESTAMPTZ,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_saved_searches_user_created_at
    ON saved_searches (user_id, created_at DESC, id DESC);

CREATE INDEX idx_saved_searches_due
    ON saved_searches (next_sync_at)
    WHERE enabled = true;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_saved_searches_due;
DROP INDEX IF EXISTS idx_saved_searches_user_created_at;
DROP TABLE IF EXISTS saved_searches;
-- +goose StatementEnd
