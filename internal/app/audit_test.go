package app

import (
	"testing"
)

func TestOperationEventsRecordRequestIP(t *testing.T) {
	c := setup(t)
	c.login("a-secure-password-123")
	c.request("POST", "/api/v1/groups", map[string]any{"name": "Audit fixture"}, 201)
	c.request("PATCH", "/api/v1/settings/preferences", map[string]any{"default_remind_days": 14}, 200)
	rows := data(c.request("GET", "/api/v1/events", nil, 200))["list"].([]any)
	if len(rows) < 3 {
		t.Fatal("missing operation events", rows)
	}
	for _, value := range rows {
		row := value.(map[string]any)
		if row["source"] != "request" || row["client_ip"] != "127.0.0.1" {
			t.Fatalf("operation event lost request source: %v", row)
		}
	}
}
