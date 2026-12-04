-- +goose Up
ALTER TABLE bookmarks_bookmark ADD COLUMN is_favorite boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE bookmarks_bookmark DROP COLUMN is_favorite;