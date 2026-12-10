-- +goose Up
CREATE TABLE jobs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 kind TEXT NOT NULL CHECK(kind IN('domain.check','ssl.check','notification.test','notification.reminder')),
 resource_type TEXT NOT NULL DEFAULT '', resource_id INTEGER, resource_version TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN('pending','running','succeeded','failed','cancelled')),
 attempt INTEGER NOT NULL DEFAULT 0, available_ns INTEGER NOT NULL, lease_token TEXT, lease_until_ns INTEGER,
 delivery_id INTEGER, error_code TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE INDEX jobs_queue ON jobs(state,available_ns,id);
CREATE UNIQUE INDEX jobs_unfinished_target ON jobs(kind,resource_type,resource_id,resource_version) WHERE state IN('pending','running') AND resource_id IS NOT NULL AND kind IN('domain.check','ssl.check');
CREATE TABLE notification_config(id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN(0,1)), bark_server TEXT NOT NULL DEFAULT 'https://api.day.app', encrypted_key TEXT NOT NULL DEFAULT '', last_reminder_day TEXT NOT NULL DEFAULT '');
INSERT INTO notification_config(id) VALUES(1);
CREATE TABLE notification_deliveries(
 id INTEGER PRIMARY KEY AUTOINCREMENT, resource_type TEXT NOT NULL DEFAULT '', resource_id INTEGER,
 expiry_version TEXT NOT NULL DEFAULT '', business_day TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN('pending','running','succeeded','failed','cancelled')),
 attempt INTEGER NOT NULL DEFAULT 0, error_code TEXT, job_id INTEGER REFERENCES jobs(id),
 title TEXT NOT NULL, body TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX notification_daily_asset ON notification_deliveries(resource_type,resource_id,expiry_version,business_day) WHERE resource_id IS NOT NULL;
CREATE INDEX notification_delivery_state ON notification_deliveries(state,id);
-- +goose Down
DROP TABLE notification_deliveries;
DROP TABLE notification_config;
DROP TABLE jobs;
