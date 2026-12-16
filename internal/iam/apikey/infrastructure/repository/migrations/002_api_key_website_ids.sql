-- +goose Up
ALTER TABLE iam_api_keys
    ADD COLUMN IF NOT EXISTS website_ids UUID[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE iam_api_keys
    DROP COLUMN IF EXISTS website_ids;
