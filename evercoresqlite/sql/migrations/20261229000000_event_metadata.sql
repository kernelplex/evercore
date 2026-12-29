-- +goose Up
ALTER TABLE events ADD COLUMN metadata TEXT NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE events DROP COLUMN metadata;
