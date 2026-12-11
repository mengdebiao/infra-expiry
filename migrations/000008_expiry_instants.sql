-- +goose Up
-- Dates become the business day's editable default deadline. Instants retain
-- their exact value. Canonical UTC with fixed fractional precision is sortable.
UPDATE domains SET
    expires_on=infra_expiry_upgrade_instant(expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context)),
    detected_expires_on=infra_expiry_upgrade_instant(detected_expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context));
UPDATE servers SET expires_on=infra_expiry_upgrade_instant(expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context));
UPDATE domain_renewals SET
    expires_on=infra_expiry_upgrade_instant(expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context)),
    previous_expires_on=infra_expiry_upgrade_instant(previous_expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context));
UPDATE server_renewals SET
    expires_on=infra_expiry_upgrade_instant(expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context)),
    previous_expires_on=infra_expiry_upgrade_instant(previous_expires_on,(SELECT timezone FROM temp.infra_expiry_migration_context));
-- Keep queued reminders and daily deduplication aligned with the new values.
UPDATE notification_deliveries SET expiry_version=infra_expiry_upgrade_instant(expiry_version,(SELECT timezone FROM temp.infra_expiry_migration_context))
    WHERE resource_type IN('domains','servers') AND expiry_version IS NOT NULL;
UPDATE jobs SET resource_version=infra_expiry_upgrade_instant(resource_version,(SELECT timezone FROM temp.infra_expiry_migration_context))
    WHERE kind='notification.reminder' AND resource_type IN('domains','servers') AND resource_version IS NOT NULL;
-- renewal_requests is an immutable receipt of the original successful request.
-- +goose Down
CREATE TEMP TABLE expiry_instants_down_guard(id INTEGER);
-- +goose StatementBegin
CREATE TEMP TRIGGER expiry_instants_reject_down BEFORE INSERT ON expiry_instants_down_guard
BEGIN
    SELECT RAISE(ABORT, 'schema8 downgrade is unsupported: restore the pre-upgrade backup');
END;
-- +goose StatementEnd
INSERT INTO expiry_instants_down_guard VALUES(1);
