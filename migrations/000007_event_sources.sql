-- +goose Up
ALTER TABLE events ADD COLUMN source TEXT CHECK(source IN('request','system'));
ALTER TABLE events ADD COLUMN client_ip TEXT;

-- +goose Down
ALTER TABLE events DROP COLUMN client_ip;
ALTER TABLE events DROP COLUMN source;
