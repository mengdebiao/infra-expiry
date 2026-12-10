package assets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Catches invalid or unsafe navigation URLs reaching persistence, and any backend URL fetch.
func TestProviderURLsAndPresetHTTP(t *testing.T) {
	s, _ := assetFixture(t)
	call := managementHTTP(t, s)
	ctx := context.Background()
	presets := call("GET", "/api/v1/provider-presets", nil, 200)["data"].(map[string]any)
	for _, table := range []string{"domains", "servers"} {
		entries := presets[table].([]any)
		if len(entries) == 0 {
			t.Fatal("empty presets")
		}
		var preset map[string]any
		for _, raw := range entries {
			entry := raw.(map[string]any)
			if entry["url"] != "" {
				preset = entry
				break
			}
		}
		if preset == nil {
			t.Fatal("no verified preset")
		}
		for _, url := range []string{"javascript:alert(1)", "data:text/html,x", "/relative", "//example.com", "https://user:password@example.com", "https:///missing-host", "https://example.com/\ncontrol", "https://example.com/\x7f", strings.Repeat("x", 2049)} {
			if _, e := s.Save(ctx, table, 0, map[string]any{"name": "unsafe.example", "management_url": url}); e == nil {
				t.Fatalf("accepted unsafe URL %q", url)
			}
		}
		row, e := s.Save(ctx, table, 0, map[string]any{"name": "provider.example", "provider": preset["name"]})
		if e != nil || row["effective_management_url"] != preset["url"] || row["management_url"] != "" {
			t.Fatal(row, e)
		}
		filtered := call("GET", "/api/v1/"+table+"?provider="+strings.ReplaceAll(preset["name"].(string), " ", "%20"), nil, 200)["data"].(map[string]any)
		if filtered["total"] != float64(1) {
			t.Fatal(filtered)
		}
		var fetched atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { fetched.Add(1) }))
		defer server.Close()
		row, e = s.Save(ctx, table, row["id"].(int64), map[string]any{"management_url": server.URL + "/manage"})
		if e != nil || row["effective_management_url"] != server.URL+"/manage" || fetched.Load() != 0 {
			t.Fatal(row, e)
		}
		row, e = s.Save(ctx, table, row["id"].(int64), map[string]any{"provider": "custom name", "management_url": ""})
		if e != nil || row["effective_management_url"] != "" {
			t.Fatal(row, e)
		}
		row, e = s.Save(ctx, table, row["id"].(int64), map[string]any{"provider": "", "management_url": "https://example.com/manage"})
		if e != nil || row["effective_management_url"] != "https://example.com/manage" {
			t.Fatal(row, e)
		}
	}
	if _, e := s.Save(ctx, "ssl_monitors", 0, map[string]any{"host": "example.com", "provider": "custom"}); e == nil {
		t.Fatal("SSL accepted provider")
	}
}
