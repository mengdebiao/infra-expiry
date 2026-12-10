-- +goose Up
ALTER TABLE notification_config ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE notification_config ADD COLUMN last_delivery_ns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_config ADD COLUMN last_delivery_state TEXT CHECK(last_delivery_state IN('succeeded','failed'));
ALTER TABLE notification_config ADD COLUMN last_success_ns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_config ADD COLUMN last_failure_ns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_config ADD COLUMN failure_since_ns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_config ADD COLUMN recovered_ns INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE notification_config DROP COLUMN recovered_ns;
ALTER TABLE notification_config DROP COLUMN failure_since_ns;
ALTER TABLE notification_config DROP COLUMN last_failure_ns;
ALTER TABLE notification_config DROP COLUMN last_success_ns;
ALTER TABLE notification_config DROP COLUMN last_delivery_state;
ALTER TABLE notification_config DROP COLUMN last_delivery_ns;
ALTER TABLE notification_config DROP COLUMN revision;
