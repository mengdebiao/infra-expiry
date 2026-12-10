-- +goose Up
ALTER TABLE domains ADD COLUMN expiry_source TEXT CHECK(expiry_source IN('manual','renewal','detected'));
ALTER TABLE domains ADD COLUMN renewal_price TEXT;
ALTER TABLE domains ADD COLUMN currency TEXT NOT NULL DEFAULT 'CNY' CHECK(length(currency)=3 AND currency=upper(currency));
UPDATE domains SET expiry_source=CASE WHEN expiry_mode='automatic' AND detected_expires_on IS NOT NULL THEN 'detected' WHEN expires_on IS NOT NULL THEN 'manual' WHEN detected_expires_on IS NOT NULL THEN 'detected' END,expires_on=CASE WHEN expiry_mode='automatic' THEN COALESCE(detected_expires_on,expires_on) ELSE COALESCE(expires_on,detected_expires_on) END;
ALTER TABLE domains DROP COLUMN expiry_mode;
ALTER TABLE server_renewals RENAME TO legacy_server_renewals;
CREATE TABLE server_renewals(id INTEGER PRIMARY KEY AUTOINCREMENT,server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,previous_expires_on TEXT,expires_on TEXT NOT NULL,renewed_on TEXT,price TEXT,currency TEXT NOT NULL CHECK(length(currency)=3 AND currency=upper(currency)),notes TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
INSERT INTO server_renewals(id,server_id,previous_expires_on,expires_on,price,currency,created_at,updated_at) SELECT id,server_id,previous_expires_on,expires_on,price,currency,created_at,created_at FROM legacy_server_renewals;
DROP TABLE legacy_server_renewals;
CREATE TABLE domain_renewals(id INTEGER PRIMARY KEY AUTOINCREMENT,domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,previous_expires_on TEXT,expires_on TEXT NOT NULL,renewed_on TEXT,price TEXT,currency TEXT NOT NULL CHECK(length(currency)=3 AND currency=upper(currency)),notes TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE TABLE renewal_requests(request_key TEXT PRIMARY KEY,domain_id INTEGER REFERENCES domains(id) ON DELETE CASCADE,server_id INTEGER REFERENCES servers(id) ON DELETE CASCADE,request_hash TEXT NOT NULL,response_json TEXT NOT NULL CHECK(json_valid(response_json)),CHECK((domain_id IS NULL)!=(server_id IS NULL)));
CREATE INDEX domain_renewals_asset ON domain_renewals(domain_id,created_at DESC);
CREATE INDEX server_renewals_asset ON server_renewals(server_id,created_at DESC);
-- +goose Down
-- Restoration must use the preserved pre-upgrade backup; downgrade loses new history.
CREATE TEMP TABLE renewal_lifecycle_down_guard(id INTEGER);
-- +goose StatementBegin
CREATE TEMP TRIGGER renewal_lifecycle_reject_down BEFORE INSERT ON renewal_lifecycle_down_guard
BEGIN
    SELECT RAISE(ABORT, 'schema3 downgrade is unsupported: restore the pre-upgrade backup');
END;
-- +goose StatementEnd
INSERT INTO renewal_lifecycle_down_guard VALUES(1);
