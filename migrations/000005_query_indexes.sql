-- +goose Up
CREATE INDEX domains_expiry_id ON domains(expires_on,id);
CREATE INDEX servers_expiry_id ON servers(expires_on,id);
-- +goose Down
DROP INDEX servers_expiry_id;
DROP INDEX domains_expiry_id;
