package assets

import (
	"context"
	"encoding/json"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func managementHTTP(t *testing.T, s *Service) func(string, string, map[string]any, int) map[string]any {
	t.Helper()
	r := chi.NewRouter()
	Register(humachi.New(r, huma.DefaultConfig("test", "1")), s.db, s.loc)
	return func(method, path string, body map[string]any, want int) map[string]any {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		var out map[string]any
		if e = json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
}

// Catches retirement erasing switches, wrong transition boundaries and missing transactional events.
func TestManagementTransitionsHTTP(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, db := assetFixture(t)
			ctx := context.Background()
			call := managementHTTP(t, s)
			future := time.Now().In(s.loc).AddDate(0, 0, 2).Format("2006-01-02")
			row, e := s.Save(ctx, table, 0, map[string]any{"name": "transitions.example", "expires_on": future})
			if e != nil {
				t.Fatal(e)
			}
			path := "/api/v1/" + table + "/" + itoa(row["id"].(int64)) + "/management"
			call("POST", path, map[string]any{"action": "bad"}, 400)
			call("POST", path, map[string]any{"action": "retire", "extra": true}, 400)
			call("POST", "/api/v1/"+table+"/999999/management", map[string]any{"action": "archive"}, 404)
			retired := call("POST", path, map[string]any{"action": "retire"}, 200)["data"].(map[string]any)
			if retired["management_status"] != "retiring" || retired["reminder_enabled"] != true {
				t.Fatal(retired)
			}
			call("POST", path, map[string]any{"action": "retire"}, 200)
			var events int
			if e = db.QueryRow("SELECT count(*) FROM events WHERE action='retire'").Scan(&events); e != nil || events != 1 {
				t.Fatal(events, e)
			}
			archived := call("POST", path, map[string]any{"action": "archive"}, 200)["data"].(map[string]any)
			if archived["management_status"] != "archived" {
				t.Fatal(archived)
			}
			call("POST", path, map[string]any{"action": "retire"}, 409)
			restored := call("POST", path, map[string]any{"action": "restore"}, 200)["data"].(map[string]any)
			if restored["management_status"] != "active" || restored["expires_on"] != future || restored["reminder_enabled"] != true {
				t.Fatal(restored)
			}
		})
	}
}

// Catches <= instead of <, missing default filters and metadata accidentally restoring derived archives.
func TestManagementDerivedArchiveAndEditingHTTP(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, db := assetFixture(t)
			ctx := context.Background()
			call := managementHTTP(t, s)
			today := time.Now().In(s.loc).Format("2006-01-02")
			past := time.Now().In(s.loc).AddDate(0, 0, -1).Format("2006-01-02")
			future := time.Now().In(s.loc).AddDate(0, 0, 5).Format("2006-01-02")
			var id int64
			for i, date := range []any{past, today, nil} {
				row, e := s.Save(ctx, table, 0, map[string]any{"name": []string{"past.example", "today.example", "unknown.example"}[i], "expires_on": date})
				if e != nil {
					t.Fatal(e)
				}
				rid := row["id"].(int64)
				if i == 0 {
					id = rid
				}
				got := call("POST", "/api/v1/"+table+"/"+itoa(rid)+"/management", map[string]any{"action": "retire"}, 200)["data"].(map[string]any)
				want := "retiring"
				if i == 0 {
					want = "archived"
				}
				if got["management_status"] != want {
					t.Fatal(got)
				}
			}
			// A real persisted intent from a day before midnight, without a timer writing state.
			if _, e := db.Exec("UPDATE "+table+" SET management_status='retiring' WHERE id=?", id); e != nil {
				t.Fatal(e)
			}
			row, e := s.Read(ctx, table, id)
			if e != nil || row["management_status"] != "archived" {
				t.Fatal(row, e)
			}
			list := call("GET", "/api/v1/"+table, nil, 200)["data"].(map[string]any)
			if list["total"] != float64(2) {
				t.Fatal(list)
			}
			all := call("GET", "/api/v1/"+table+"?management_status=all", nil, 200)["data"].(map[string]any)
			if all["total"] != float64(3) {
				t.Fatal(all)
			}
			archived := call("GET", "/api/v1/"+table+"?management_status=archived", nil, 200)["data"].(map[string]any)
			if archived["total"] != float64(1) {
				t.Fatal(archived)
			}
			dash, e := s.Dashboard(ctx)
			if e != nil || dash[table].(map[string]int64)["total"] != 2 {
				t.Fatal(dash, e)
			}
			path := "/api/v1/" + table + "/" + itoa(id)
			call("PATCH", path, map[string]any{"notes": "archived metadata", "renewal_price": "9.90"}, 200)
			var stored string
			if e = db.QueryRow("SELECT management_status FROM "+table+" WHERE id=?", id).Scan(&stored); e != nil || stored != "archived" {
				t.Fatal(stored, e)
			}
			for _, value := range []any{nil, future} {
				call("PATCH", path, map[string]any{"expires_on": value}, 409)
			}
			if table == "domains" {
				call("PATCH", path, map[string]any{"name": "changed.example"}, 409)
			} else {
				call("PATCH", path, map[string]any{"name": "changed server"}, 200)
			}
			call("POST", path+"/expiry-correction", map[string]any{"expires_on": future, "expected_expires_on": past, "source": "manual"}, 409)
			call("PATCH", path, map[string]any{"management_status": "active"}, 422)
			restored := call("POST", path+"/management", map[string]any{"action": "restore"}, 200)["data"].(map[string]any)
			if restored["expires_on"] != past {
				t.Fatal(restored)
			}
			call("POST", path+"/management", map[string]any{"action": "retire"}, 200)
			// For a genuinely retiring (future) asset, manual expiry edits can advance retirement.
			call("POST", path+"/management", map[string]any{"action": "restore"}, 200)
			call("PATCH", path, map[string]any{"expires_on": future}, 200)
			call("POST", path+"/management", map[string]any{"action": "retire"}, 200)
			edited := call("PATCH", path, map[string]any{"expires_on": past}, 200)["data"].(map[string]any)
			if edited["management_status"] != "archived" {
				t.Fatal(edited)
			}
		})
	}
	s, _ := assetFixture(t)
	call := managementHTTP(t, s)
	for _, table := range []string{"groups", "ssl-monitors", "events"} {
		call("GET", "/api/v1/"+table+"?management_status=all", nil, 422)
	}
}

// Catches cache gates that run too late, and history operations incorrectly sharing current-renewal gates.
func TestManagementRenewalCacheAndHistoryHTTP(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, db := assetFixture(t)
			ctx := context.Background()
			call := managementHTTP(t, s)
			future := time.Now().In(s.loc).AddDate(1, 0, 0).Format("2006-01-02")
			next := time.Now().In(s.loc).AddDate(2, 0, 0).Format("2006-01-02")
			row, e := s.Save(ctx, table, 0, map[string]any{"name": "cache.example", "expires_on": future})
			if e != nil {
				t.Fatal(e)
			}
			id := row["id"].(int64)
			path := "/api/v1/" + table + "/" + itoa(id)
			body := map[string]any{"request_key": "11111111-1111-4111-8111-111111111111", "mode": "record", "renewed_on": time.Now().In(s.loc).Format("2006-01-02"), "previous_expires_on": future, "expires_on": next, "price": "0", "currency": "CNY"}
			first := call("POST", path+"/renewals", body, 201)["data"].(map[string]any)
			call("POST", path+"/management", map[string]any{"action": "retire"}, 200)
			if replay := call("POST", path+"/renewals", body, 201)["data"]; !reflect.DeepEqual(replay, first) {
				t.Fatal("cached response changed")
			}
			body["request_key"] = "22222222-2222-4222-8222-222222222222"
			call("POST", path+"/renewals", body, 409)
			call("POST", path+"/management", map[string]any{"action": "archive"}, 200)
			call("POST", path+"/renewals", body, 409)
			body["mode"] = "history"
			hist := call("POST", path+"/renewals", body, 201)["data"].(map[string]any)
			hpath := path + "/renewals/" + itoa(int64(hist["id"].(float64)))
			call("PATCH", hpath, map[string]any{"notes": "corrected history"}, 200)
			call("DELETE", hpath, nil, 200)
			call("GET", path+"/renewals?management_status=all", nil, 422)
			var n int
			db.QueryRow("SELECT count(*) FROM " + table[:len(table)-1] + "_renewals").Scan(&n)
			if n != 1 {
				t.Fatal(n)
			}
			got, e := s.Read(ctx, table, id)
			if e != nil || got["management_status"] != "archived" || got["expires_on"] != next {
				t.Fatal(got, e)
			}
		})
	}
}
