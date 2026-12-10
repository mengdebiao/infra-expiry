-- +goose Up
ALTER TABLE domains ADD COLUMN provider TEXT NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN management_url TEXT NOT NULL DEFAULT '';
ALTER TABLE servers ADD COLUMN management_url TEXT NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN management_status TEXT NOT NULL DEFAULT 'active' CHECK(management_status IN ('active','retiring','archived'));
ALTER TABLE servers ADD COLUMN management_status TEXT NOT NULL DEFAULT 'active' CHECK(management_status IN ('active','retiring','archived'));
-- +goose Down
-- Preserve management intent and metadata by restoring the pre-upgrade backup.
CREATE TEMP TABLE asset_management_down_guard(id INTEGER);
-- +goose StatementBegin
CREATE TEMP TRIGGER asset_management_reject_down BEFORE INSERT ON asset_management_down_guard
BEGIN
    SELECT RAISE(ABORT, 'schema4 downgrade is unsupported: restore the pre-upgrade backup');
END;
-- +goose StatementEnd
INSERT INTO asset_management_down_guard VALUES(1);
