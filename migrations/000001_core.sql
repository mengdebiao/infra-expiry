-- +goose Up
CREATE TABLE operator(id INTEGER PRIMARY KEY CHECK(id=1),username TEXT NOT NULL UNIQUE,password_hash TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE TABLE sessions(token_hash TEXT PRIMARY KEY CHECK(length(token_hash)=64),expires_at TEXT NOT NULL,created_at TEXT NOT NULL);
CREATE INDEX sessions_expiry ON sessions(expires_at);
CREATE TABLE groups(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 120),notes TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE TABLE domains(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL UNIQUE,group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL,registered_on TEXT,expires_on TEXT,expiry_mode TEXT NOT NULL DEFAULT 'automatic' CHECK(expiry_mode IN('manual','automatic')),tags TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(tags)),notes TEXT NOT NULL DEFAULT '',auto_check INTEGER NOT NULL DEFAULT 1 CHECK(auto_check IN(0,1)),reminder_enabled INTEGER NOT NULL DEFAULT 1 CHECK(reminder_enabled IN(0,1)),remind_days INTEGER CHECK(remind_days BETWEEN 0 AND 3650),detected_registered_on TEXT,detected_expires_on TEXT,last_checked_at TEXT,last_check_status TEXT,last_check_error TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE INDEX domains_group ON domains(group_id);
CREATE TABLE ssl_monitors(id INTEGER PRIMARY KEY AUTOINCREMENT,host TEXT NOT NULL,port INTEGER NOT NULL DEFAULT 443 CHECK(port BETWEEN 1 AND 65535),protocol TEXT NOT NULL DEFAULT 'tls' CHECK(protocol IN('tls','smtp_starttls')),alias TEXT NOT NULL DEFAULT '',group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL,not_before TEXT,not_after TEXT,expiry_mode TEXT NOT NULL DEFAULT 'automatic' CHECK(expiry_mode IN('manual','automatic')),auto_check INTEGER NOT NULL DEFAULT 1 CHECK(auto_check IN(0,1)),reminder_enabled INTEGER NOT NULL DEFAULT 1 CHECK(reminder_enabled IN(0,1)),remind_days INTEGER CHECK(remind_days BETWEEN 0 AND 3650),detected_not_before TEXT,detected_not_after TEXT,last_checked_at TEXT,last_check_status TEXT,last_check_error TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,UNIQUE(host,port,protocol));
CREATE INDEX ssl_group ON ssl_monitors(group_id);
CREATE TABLE servers(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL,provider TEXT NOT NULL DEFAULT '',provider_resource_id TEXT NOT NULL DEFAULT '',ip TEXT NOT NULL DEFAULT '',region TEXT NOT NULL DEFAULT '',configuration TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(configuration)),group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL,purchased_on TEXT,expires_on TEXT,renewal_price TEXT,currency TEXT NOT NULL DEFAULT 'CNY' CHECK(length(currency)=3 AND currency=upper(currency)),reminder_enabled INTEGER NOT NULL DEFAULT 1 CHECK(reminder_enabled IN(0,1)),remind_days INTEGER CHECK(remind_days BETWEEN 0 AND 3650),notes TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE INDEX servers_group ON servers(group_id);
CREATE TABLE server_renewals(id INTEGER PRIMARY KEY AUTOINCREMENT,server_id INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,previous_expires_on TEXT,expires_on TEXT NOT NULL,price TEXT NOT NULL,currency TEXT NOT NULL CHECK(length(currency)=3 AND currency=upper(currency)),created_at TEXT NOT NULL);
CREATE TABLE events(id INTEGER PRIMARY KEY AUTOINCREMENT,category TEXT NOT NULL,action TEXT NOT NULL,resource_type TEXT NOT NULL,resource_id INTEGER,message TEXT NOT NULL,outcome TEXT NOT NULL,created_at TEXT NOT NULL);
CREATE INDEX events_created ON events(created_at DESC,id DESC);
CREATE INDEX events_category_outcome ON events(category,outcome);
CREATE TABLE preferences(id INTEGER PRIMARY KEY CHECK(id=1),default_remind_days INTEGER NOT NULL DEFAULT 30 CHECK(default_remind_days BETWEEN 0 AND 3650),check_interval_hours INTEGER NOT NULL DEFAULT 24 CHECK(check_interval_hours BETWEEN 1 AND 720),reminder_time TEXT NOT NULL DEFAULT '09:00');
INSERT INTO preferences(id) VALUES(1);
-- +goose Down
DROP TABLE preferences;
DROP TABLE events;
DROP TABLE server_renewals;
DROP TABLE servers;
DROP TABLE ssl_monitors;
DROP TABLE domains;
DROP TABLE groups;
DROP TABLE sessions;
DROP TABLE operator;
