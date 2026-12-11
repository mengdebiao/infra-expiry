package assets

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestRenewalLifecycleHTTP(t *testing.T) {
	s, db := assetFixture(t)
	ctx := context.Background()
	v, e := s.Save(ctx, "servers", 0, map[string]any{"name": "renew-server", "expires_on": "2030-01-01T15:59:59.000000000Z", "renewal_price": "39.90", "currency": "USD"})
	if e != nil {
		t.Fatal(e)
	}
	r := chi.NewRouter()
	Register(humachi.New(r, huma.DefaultConfig("test", "1")), db, s.loc)
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	id := v["id"].(int64)
	path := fmtPath(id)
	body := `{"request_key":"11111111-1111-4111-8111-111111111111","mode":"record","renewed_on":"2026-01-01","previous_expires_on":null,"expires_on":"2030-12-31T15:59:59.000000000Z","price":"0","currency":"CNY","notes":""}`
	first := call("POST", path, body, 201)
	call("POST", path, body, 201)
	got, e := s.Read(ctx, "servers", id)
	if e != nil || got["expires_on"] != "2030-12-31T15:59:59.000000000Z" || got["renewal_price"] != "39.90" || got["currency"] != "USD" {
		t.Fatalf("reference changed: %#v %v", got, e)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM server_renewals").Scan(&count)
	if count != 1 {
		t.Fatalf("duplicates %d", count)
	}
	rid := int64(first["data"].(map[string]any)["id"].(float64))
	call("DELETE", path+"/"+itoa(rid), "", 200)
	call("POST", path, body, 201)
	db.QueryRow("SELECT count(*) FROM server_renewals").Scan(&count)
	if count != 0 {
		t.Fatal("retry resurrected deleted history")
	}
	call("POST", path, strings.Replace(body, `"price":"0"`, `"price":"1"`, 1), 409)
}

func itoa(n int64) string    { return strconv.FormatInt(n, 10) }
func fmtPath(n int64) string { return "/api/v1/servers/" + itoa(n) + "/renewals" }

func TestRenewalDatesRespectKnownAssetStartHTTP(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		for _, field := range []string{"renewed_on", "previous_expires_on", "expires_on"} {
			t.Run(table+"/"+field, func(t *testing.T) {
				s, db := assetFixture(t)
				ctx := context.Background()
				start := "purchased_on"
				if table == "domains" {
					start = "registered_on"
				}
				asset, err := s.Save(ctx, table, 0, map[string]any{"name": "start-date.example", start: "2025-01-01", "expires_on": "2030-01-01T15:59:59.000000000Z"})
				if err != nil {
					t.Fatal(err)
				}
				id := asset["id"].(int64)
				r := chi.NewRouter()
				Register(humachi.New(r, huma.DefaultConfig("test", "1")), db, s.loc)
				path := "/api/v1/" + table + "/" + itoa(id) + "/renewals"
				call := func(method, path string, body map[string]any, want int) map[string]any {
					t.Helper()
					raw, err := json.Marshal(body)
					if err != nil {
						t.Fatal(err)
					}
					w := httptest.NewRecorder()
					req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
					req.Header.Set("Content-Type", "application/json")
					r.ServeHTTP(w, req)
					if w.Code != want {
						t.Errorf("%s %s with %s: got %d, want %d: %s", method, path, field, w.Code, want, w.Body.String())
					}
					var out map[string]any
					if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
						t.Fatal(err)
					}
					return out
				}
				body := map[string]any{"request_key": "12121212-1212-4212-8212-121212121212", "mode": "history", "renewed_on": "2026-01-01", "previous_expires_on": nil, "expires_on": "2029-01-01T15:59:59.000000000Z", "price": nil, "currency": "CNY"}
				body[field] = "2024-01-01"
				if field != "renewed_on" {
					body[field] = "2024-01-01T15:59:59.000000000Z"
				}
				call("POST", path, body, 422)
				var requests int
				if err := db.QueryRow("SELECT count(*) FROM renewal_requests").Scan(&requests); err != nil {
					t.Fatal(err)
				}
				if requests != 0 {
					t.Errorf("rejected create persisted %d requests", requests)
				}
				// All optional dates may equal the start; use a fresh key to also exercise PATCH on RED.
				body["request_key"] = "13131313-1313-4313-8313-131313131313"
				body["renewed_on"] = "2025-01-01"
				body["previous_expires_on"] = "2025-01-01T15:59:59.000000000Z"
				body["expires_on"] = "2029-01-01T15:59:59.000000000Z"
				created := call("POST", path, body, 201)["data"].(map[string]any)
				rid := int64(created["id"].(float64))
				before, err := get(ctx, db, table[:len(table)-1]+"_renewals", rid)
				if err != nil {
					t.Fatal(err)
				}
				patch := map[string]any{field: "2024-01-01"}
				if field != "renewed_on" {
					patch[field] = "2024-01-01T15:59:59.000000000Z"
				}
				if field == "expires_on" {
					patch["previous_expires_on"] = nil // Isolate the asset start rule from extension validation.
				}
				call("PATCH", path+"/"+itoa(rid), patch, 422)
				after, err := get(ctx, db, table[:len(table)-1]+"_renewals", rid)
				if err != nil || !reflect.DeepEqual(before, after) {
					t.Errorf("rejected history edit changed persisted row: before=%v after=%v err=%v", before, after, err)
				}
				// Migrated unknown payment dates, unknown previous dates and unknown prices stay legal.
				call("PATCH", path+"/"+itoa(rid), map[string]any{"renewed_on": nil, "previous_expires_on": nil, "price": nil}, 200)
				current, err := s.Read(ctx, table, id)
				if err != nil || current["expires_on"] != "2030-01-01T15:59:59.000000000Z" {
					t.Fatalf("history changed current expiry: %v %v", current, err)
				}
			})
		}
	}
}

func TestRenewalDatesAllowUnknownAssetStart(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			s, _ := assetFixture(t)
			ctx := context.Background()
			asset, err := s.Save(ctx, table, 0, map[string]any{"name": "unknown-start.example"})
			if err != nil {
				t.Fatal(err)
			}
			id := asset["id"].(int64)
			history, err := s.CreateRenewal(ctx, table, id, map[string]any{"request_key": "14141414-1414-4414-8414-141414141414", "mode": "record", "renewed_on": "2024-01-01", "previous_expires_on": "2024-01-01T15:59:59.000000000Z", "expires_on": "2024-02-01T15:59:59.000000000Z", "currency": "CNY"})
			if err != nil {
				t.Fatal("unknown start rejected valid dates", err)
			}
			if _, err := s.ChangeRenewal(ctx, table, id, history["id"].(int64), map[string]any{"renewed_on": "2023-01-01", "previous_expires_on": "2023-01-01T15:59:59.000000000Z"}, false); err != nil {
				t.Fatal("unknown start rejected history edit", err)
			}
		})
	}
}

func TestDomainHistoryAndCorrections(t *testing.T) {
	s, db := assetFixture(t)
	ctx := context.Background()
	a, e := s.Save(ctx, "domains", 0, map[string]any{"name": "renewals.example", "expires_on": "2030-01-01T15:59:59.000000000Z", "registered_on": "2020-01-01"})
	if e != nil {
		t.Fatal(e)
	}
	id := a["id"].(int64)
	body := map[string]any{"request_key": "33333333-3333-4333-8333-333333333333", "mode": "history", "renewed_on": "2025-01-01", "previous_expires_on": nil, "expires_on": "2029-01-01T15:59:59.000000000Z", "price": nil, "currency": "CNY"}
	h, e := s.CreateRenewal(ctx, "domains", id, body)
	if e != nil {
		t.Fatal(e)
	}
	rid := h["id"].(int64)
	if h["price"] != nil {
		t.Fatal(h)
	}
	if _, e = s.ChangeRenewal(ctx, "domains", id, rid, map[string]any{"expires_on": "2028-01-01T15:59:59.000000000Z"}, false); e != nil {
		t.Fatal(e)
	}
	v, _ := s.Read(ctx, "domains", id)
	if v["expires_on"] != "2030-01-01T15:59:59.000000000Z" {
		t.Fatal(v)
	}
	other, _ := s.Save(ctx, "domains", 0, map[string]any{"name": "other.example"})
	if _, e = s.ChangeRenewal(ctx, "domains", other["id"].(int64), rid, nil, true); e == nil {
		t.Fatal("cross asset delete allowed")
	}
	db.Exec("UPDATE domains SET detected_expires_on='2028-01-01T15:59:59.000000000Z',last_check_status='succeeded' WHERE id=?", id)
	v, _ = s.Read(ctx, "domains", id)
	if v["expiry_verification"] != "conflict" {
		t.Fatal(v)
	}
	if _, e = s.CorrectExpiry(ctx, "domains", id, map[string]any{"expires_on": "2028-01-01T15:59:59.000000000Z", "expected_expires_on": "2029-01-01T15:59:59.000000000Z", "source": "detected"}); e == nil {
		t.Fatal("stale expected accepted")
	}
	v, e = s.CorrectExpiry(ctx, "domains", id, map[string]any{"expires_on": "2028-01-01T15:59:59.000000000Z", "expected_expires_on": "2030-01-01T15:59:59.000000000Z", "source": "detected"})
	if e != nil || v["expiry_verification"] != "matched" || v["expiry_source"] != "detected" {
		t.Fatalf("%v %v", v, e)
	}
	for k, x := range map[string]any{"renewed_on": "9999-01-01", "price": "-1", "expires_on": "2019-01-01T15:59:59.000000000Z", "unexpected": true} {
		b := map[string]any{}
		for key, value := range body {
			b[key] = value
		}
		b["request_key"] = "44444444-4444-4444-8444-444444444444"
		b[k] = x
		if _, e = s.CreateRenewal(ctx, "domains", id, b); e == nil {
			t.Fatalf("invalid %s accepted", k)
		}
	}
	body["request_key"] = "55555555-5555-4555-8555-555555555555"
	body["mode"] = "record"
	body["expires_on"] = "2035-01-01T15:59:59.000000000Z"
	db.Exec("CREATE TRIGGER fail_renew BEFORE INSERT ON events WHEN NEW.action='renewal_create' BEGIN SELECT RAISE(ABORT,'test failure'); END")
	if _, e = s.CreateRenewal(ctx, "domains", id, body); e == nil {
		t.Fatal("trigger did not rollback")
	}
	v, _ = s.Read(ctx, "domains", id)
	var n int
	db.QueryRow("SELECT count(*) FROM domain_renewals").Scan(&n)
	if v["expires_on"] != "2028-01-01T15:59:59.000000000Z" || n != 1 {
		t.Fatal("partial transaction", v, n)
	}
}
func TestLegacyUnknownPaymentDateEditable(t *testing.T) {
	s, db := assetFixture(t)
	ctx := context.Background()
	a, e := s.Save(ctx, "servers", 0, map[string]any{"name": "legacy"})
	if e != nil {
		t.Fatal(e)
	}
	id := a["id"].(int64)
	r, e := db.Exec("INSERT INTO server_renewals(server_id,expires_on,price,currency,created_at,updated_at) VALUES(?,'2030-01-01T15:59:59.000000000Z',NULL,'CNY','old','old')", id)
	if e != nil {
		t.Fatal(e)
	}
	rid, _ := r.LastInsertId()
	h, e := s.ChangeRenewal(ctx, "servers", id, rid, map[string]any{"notes": "legacy correction"}, false)
	if e != nil || h["renewed_on"] != nil {
		t.Fatalf("legacy unknown payment date: %v %v", h, e)
	}
}
func TestConcurrentRenewalIdempotency(t *testing.T) {
	s, db := assetFixture(t)
	ctx := context.Background()
	a, e := s.Save(ctx, "servers", 0, map[string]any{"name": "parallel", "expires_on": "2030-01-01T15:59:59.000000000Z"})
	if e != nil {
		t.Fatal(e)
	}
	id := a["id"].(int64)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			_, e := s.CreateRenewal(ctx, "servers", id, map[string]any{"request_key": "88888888-8888-4888-8888-888888888888", "mode": "record", "renewed_on": "2026-01-01", "expires_on": "2030-01-01T15:59:59.000000000Z", "price": nil, "currency": "CNY"})
			errs <- e
		}()
	}
	for i := 0; i < 8; i++ {
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
	}
	var n int
	db.QueryRow("SELECT count(*) FROM server_renewals").Scan(&n)
	if n != 1 {
		t.Fatal(n)
	}
}

func TestCachedRenewalReplayIgnoresChangedAssetStart(t *testing.T) {
	for _, table := range []string{"domains", "servers"} {
		t.Run(table, func(t *testing.T) {
			startField := "purchased_on"
			if table == "domains" {
				startField = "registered_on"
			}
			historyTable, _ := renewalTable(table)
			s, db := assetFixture(t)
			ctx := context.Background()
			asset, e := s.Save(ctx, table, 0, map[string]any{"name": "cached-start.example", startField: "2020-01-01", "expires_on": "2035-01-01T15:59:59.000000000Z"})
			if e != nil {
				t.Fatal(e)
			}
			id := asset["id"].(int64)
			body := map[string]any{"request_key": "99999999-9999-4999-8999-999999999999", "mode": "history", "renewed_on": "2026-01-01", "previous_expires_on": "2025-01-01T15:59:59.000000000Z", "expires_on": "2029-01-01T15:59:59.000000000Z", "price": "0", "currency": "CNY"}
			first, e := s.CreateRenewal(ctx, table, id, body)
			if e != nil {
				t.Fatal(e)
			}
			rid := first["id"].(int64)
			if _, e = s.Save(ctx, table, id, map[string]any{startField: "2030-01-01"}); e != nil {
				t.Fatal(e)
			}
			if _, e = s.ChangeRenewal(ctx, table, id, rid, nil, true); e != nil {
				t.Fatal(e)
			}
			var before int
			db.QueryRow("SELECT count(*) FROM events").Scan(&before)
			body["price"] = "0.00" // equivalent normalized request still returns the first result
			replay, e := s.CreateRenewal(ctx, table, id, body)
			if e != nil {
				t.Fatal("cached replay rejected by changed asset start", e)
			}
			a, _ := json.Marshal(first)
			b, _ := json.Marshal(replay)
			if string(a) != string(b) {
				t.Fatalf("cached response changed: %s %s", a, b)
			}
			var history, after int
			db.QueryRow("SELECT count(*) FROM " + historyTable).Scan(&history)
			db.QueryRow("SELECT count(*) FROM events").Scan(&after)
			if history != 0 || after != before {
				t.Fatal("replay wrote history/event", history, before, after)
			}
			current, _ := s.Read(ctx, table, id)
			if current["expires_on"] != "2035-01-01T15:59:59.000000000Z" {
				t.Fatal(current)
			}
			body["expires_on"] = "2028-01-01T15:59:59.000000000Z"
			_, e = s.CreateRenewal(ctx, table, id, body)
			var status interface{ GetStatus() int }
			if !errors.As(e, &status) || status.GetStatus() != 409 {
				t.Fatalf("different payload must be409, got %v", e)
			}
		})
	}
}

func TestExpiryCorrectionEventPreservesReasonAndDates(t *testing.T) {
	s, db := assetFixture(t)
	ctx := context.Background()
	asset, e := s.Save(ctx, "domains", 0, map[string]any{"name": "correction.example", "expires_on": "2030-01-01T15:59:59.000000000Z", "notes": "长期资产备注"})
	if e != nil {
		t.Fatal(e)
	}
	id := asset["id"].(int64)
	_, e = s.CorrectExpiry(ctx, "domains", id, map[string]any{"expires_on": "2029-01-01T15:59:59.000000000Z", "expected_expires_on": "2030-01-01T15:59:59.000000000Z", "source": "manual", "notes": "依据注册商账单修正"})
	if e != nil {
		t.Fatal(e)
	}
	var message string
	if e = db.QueryRow("SELECT message FROM events WHERE action='expiry_correction' AND resource_id=?", id).Scan(&message); e != nil {
		t.Fatal(e)
	}
	for _, part := range []string{"2030-01-01", "2029-01-01", "依据注册商账单修正"} {
		if !strings.Contains(message, part) {
			t.Fatalf("correction event omitted %q: %s", part, message)
		}
	}
	row, _ := s.Read(ctx, "domains", id)
	var n int
	db.QueryRow("SELECT count(*) FROM domain_renewals").Scan(&n)
	if row["notes"] != "长期资产备注" || n != 0 {
		t.Fatal("correction replaced asset notes or wrote payment history", row, n)
	}
}
