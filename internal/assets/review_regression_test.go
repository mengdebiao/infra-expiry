package assets

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func assetFixture(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	cfg := platform.Config{DataDir: t.TempDir()}
	db, closeDB, e := platform.Open(context.Background(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { closeDB() })
	loc, _ := time.LoadLocation("Asia/Shanghai")
	return New(db, loc), db
}
func seedCheck(t *testing.T, db *sql.DB, table string, id int64) {
	t.Helper()
	dates := "detected_registered_on='2020-01-01',detected_expires_on='2099-01-01T15:59:59.000000000Z'"
	if table == "ssl_monitors" {
		dates = "detected_not_before='2020-01-01T00:00:00Z',detected_not_after='2099-01-01T00:00:00Z'"
	}
	_, e := db.Exec("UPDATE "+table+" SET "+dates+",last_checked_at='2026-12-09T00:00:00Z',last_check_status='succeeded',last_check_error=NULL WHERE id=?", id)
	if e != nil {
		t.Fatal(e)
	}
}
func TestTargetChangeInvalidatesDetectionAndPreservesManualValues(t *testing.T) {
	for _, tc := range []struct {
		name, table                string
		initial, changed           map[string]any
		manualField, detectedField string
	}{
		{"domain", "domains", map[string]any{"name": "old.example.com", "expires_on": "2030-01-01T15:59:59.000000000Z"}, map[string]any{"name": "different.org"}, "expires_on", "detected_expires_on"},
		{"ssl host", "ssl_monitors", map[string]any{"host": "old.example.com", "not_after": "2030-01-01T00:00:00Z"}, map[string]any{"host": "new.example.com"}, "not_after", "detected_not_after"},
		{"ssl port", "ssl_monitors", map[string]any{"host": "old.example.com", "not_after": "2030-01-01T00:00:00Z"}, map[string]any{"port": 587}, "not_after", "detected_not_after"},
		{"ssl protocol", "ssl_monitors", map[string]any{"host": "old.example.com", "not_after": "2030-01-01T00:00:00Z"}, map[string]any{"protocol": "smtp_starttls"}, "not_after", "detected_not_after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := assetFixture(t)
			v, e := s.Save(context.Background(), tc.table, 0, tc.initial)
			if e != nil {
				t.Fatal(e)
			}
			id := v["id"].(int64)
			seedCheck(t, db, tc.table, id)
			changed, e := s.Save(context.Background(), tc.table, id, tc.changed)
			if e != nil {
				t.Fatal(e)
			}
			if changed["status"] != "unknown" || changed[tc.detectedField] != nil || changed["last_check_status"] != nil || changed["last_checked_at"] != nil || changed["last_check_error"] != nil {
				t.Fatalf("new target retained old check: %v", changed)
			}
			if tc.table == "domains" && changed[tc.manualField] != nil {
				t.Fatal("renamed domain retained expiry")
			}
			if tc.table != "domains" && changed[tc.manualField] != tc.initial[tc.manualField] {
				t.Fatalf("manual date overwritten: %v", changed)
			}
			seedCheck(t, db, tc.table, id)
			manualInput := map[string]any{"expiry_mode": "manual"}
			if tc.table == "domains" {
				manualInput = map[string]any{"expires_on": tc.initial[tc.manualField]}
			}
			manual, e := s.Save(context.Background(), tc.table, id, manualInput)
			if e != nil {
				t.Fatal(e)
			}
			if manual["status"] != "normal" || manual[tc.detectedField] == nil {
				t.Fatal(manual)
			}
			manualTarget := map[string]any{"name": "manual-target.net"}
			if tc.table == "ssl_monitors" {
				manualTarget = map[string]any{"host": "manual-target.example.com"}
			}
			manual, e = s.Save(context.Background(), tc.table, id, manualTarget)
			if e != nil {
				t.Fatal(e)
			}
			if tc.table == "domains" {
				if manual["status"] != "unknown" || manual[tc.manualField] != nil {
					t.Fatal(manual)
				}
				return
			}
			if manual["status"] != "normal" || manual[tc.detectedField] != nil || manual[tc.manualField] != tc.initial[tc.manualField] {
				t.Fatalf("manual target invalidation lost independent date: %v", manual)
			}
		})
	}
}
func TestEquivalentTargetAndNotesPreserveDetection(t *testing.T) {
	s, db := assetFixture(t)
	v, e := s.Save(context.Background(), "domains", 0, map[string]any{"name": "example.com"})
	if e != nil {
		t.Fatal(e)
	}
	id := v["id"].(int64)
	seedCheck(t, db, "domains", id)
	v, e = s.Save(context.Background(), "domains", id, map[string]any{"name": "https://WWW.Example.COM/path", "notes": "edited"})
	if e != nil {
		t.Fatal(e)
	}
	if v["detected_expires_on"] != "2099-01-01T15:59:59.000000000Z" || v["last_check_status"] != "succeeded" {
		t.Fatal(v)
	}
}

// The wrapper keeps SQLite and its transactions real. It only gates a boundary
// after SQLite releases a snapshot, so a concurrent preference write is certain.
type snapshotGate struct {
	mode         string
	armed, used  atomic.Bool
	hit, changed chan struct{}
}
type gatedDriver struct {
	inner driver.Driver
	gate  *snapshotGate
}

func (d *gatedDriver) Open(name string) (driver.Conn, error) {
	c, e := d.inner.Open(name)
	if e != nil {
		return nil, e
	}
	return &gatedConn{Conn: c, gate: d.gate}, nil
}

type gatedConn struct {
	driver.Conn
	gate *snapshotGate
}

func (c *gatedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, e := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if e != nil {
		return nil, e
	}
	return &gatedTx{Tx: tx, gate: c.gate, readOnly: opts.ReadOnly}, nil
}
func (c *gatedConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, e := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if e != nil {
		return nil, e
	}
	gate := c.gate
	match := gate.mode == "count" && strings.Contains(q, "SELECT _status,count(*) FROM filtered") || gate.mode == "read" && (strings.Contains(q, "SELECT * FROM domains WHERE id=") || strings.Contains(q, "SELECT * FROM filtered WHERE id="))
	if match {
		return &gatedRows{Rows: rows, gate: gate}, nil
	}
	return rows, nil
}
func (c *gatedConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

type gatedTx struct {
	driver.Tx
	gate     *snapshotGate
	readOnly bool
}

func (tx *gatedTx) Commit() error {
	e := tx.Tx.Commit()
	if e == nil && tx.readOnly && tx.gate.mode == "commit" {
		tx.gate.pause()
	}
	return e
}

type gatedRows struct {
	driver.Rows
	gate *snapshotGate
}

func (r *gatedRows) Close() error {
	e := r.Rows.Close()
	if e == nil {
		r.gate.pause()
	}
	return e
}
func (g *snapshotGate) pause() {
	if g.armed.Load() && g.used.CompareAndSwap(false, true) {
		close(g.hit)
		<-g.changed
	}
}

var driverSequence atomic.Uint64

func gatedFixture(t *testing.T, mode string) (*Service, *sql.DB, *snapshotGate) {
	t.Helper()
	dir := t.TempDir()
	_, dbClose, e := platform.Open(context.Background(), platform.Config{DataDir: dir})
	if e != nil {
		t.Fatal(e)
	}
	dbClose()
	gate := &snapshotGate{mode: mode, hit: make(chan struct{}), changed: make(chan struct{})}
	name := fmt.Sprintf("assets_review_%d", driverSequence.Add(1))
	native, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	inner := native.Driver()
	native.Close()
	sql.Register(name, &gatedDriver{inner: inner, gate: gate})
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "app.sqlite")}
	q := url.Values{"_txlock": []string{"immediate"}, "_pragma": []string{"foreign_keys(1)", "journal_mode(WAL)", "busy_timeout(5000)"}}
	u.RawQuery = q.Encode()
	db, e := sql.Open(name, u.String())
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(4)
	t.Cleanup(func() { db.Close() })
	loc, _ := time.LoadLocation("Asia/Shanghai")
	return New(db, loc), db, gate
}
func flipPreference(t *testing.T, db *sql.DB, gate *snapshotGate) func() {
	t.Helper()
	done := make(chan error, 1)
	gate.armed.Store(true)
	go func() {
		select {
		case <-gate.hit:
		case <-time.After(5 * time.Second):
			close(gate.changed)
			done <- fmt.Errorf("snapshot gate not reached")
			return
		}
		_, e := db.Exec("UPDATE preferences SET default_remind_days=0 WHERE id=1")
		close(gate.changed)
		done <- e
	}()
	return func() {
		t.Helper()
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
}
func TestListPreservesFilterSnapshotDuringPreferenceChange(t *testing.T) {
	s, db, gate := gatedFixture(t, "commit")
	ctx := context.Background()
	expiry := testExpiryDay(time.Now().In(s.loc).AddDate(0, 0, 10))
	for n := 0; n < 100; n++ {
		if _, e := s.Save(ctx, "domains", 0, map[string]any{"name": fmt.Sprintf("asset%d.com", n), "expires_on": expiry}); e != nil {
			t.Fatal(e)
		}
	}
	wait := flipPreference(t, db, gate)
	list, e := s.list(ctx, "domains", listOptions{page: 1, size: 100, status: "expiring", sort: "id", order: "asc"}, 0)
	wait()
	if e != nil {
		t.Fatal(e)
	}
	if list.Total != 100 || len(list.List) != 100 {
		t.Fatal(list)
	}
	for _, v := range list.List {
		if v["status"] != "expiring" || v["effective_remind_days"] != int64(30) {
			t.Fatalf("filtered result switched snapshot: %v", v)
		}
	}
}
func TestReadUsesOneSnapshotForAssetAndPreferences(t *testing.T) {
	s, db, gate := gatedFixture(t, "read")
	expiry := testExpiryDay(time.Now().In(s.loc).AddDate(0, 0, 10))
	v, e := s.Save(context.Background(), "domains", 0, map[string]any{"name": "read.com", "expires_on": expiry})
	if e != nil {
		t.Fatal(e)
	}
	wait := flipPreference(t, db, gate)
	v, e = s.Read(context.Background(), "domains", v["id"].(int64))
	wait()
	if e != nil {
		t.Fatal(e)
	}
	if v["status"] != "expiring" || v["effective_remind_days"] != int64(30) {
		t.Fatalf("read switched preference snapshot: %v", v)
	}
}
func TestDashboardCountAndAttentionUseOneSnapshot(t *testing.T) {
	s, db, gate := gatedFixture(t, "count")
	expiry := testExpiryDay(time.Now().In(s.loc).AddDate(0, 0, 10))
	if _, e := s.Save(context.Background(), "domains", 0, map[string]any{"name": "attention.com", "expires_on": expiry}); e != nil {
		t.Fatal(e)
	}
	wait := flipPreference(t, db, gate)
	dashboard, e := s.Dashboard(context.Background())
	wait()
	if e != nil {
		t.Fatal(e)
	}
	counts := dashboard["domains"].(map[string]int64)
	attention := dashboard["attention"].([]map[string]any)
	if counts["expiring"] != 1 || len(attention) != 1 || attention[0]["status"] != "expiring" {
		t.Fatalf("count and attention switched snapshot: %v", dashboard)
	}
}
func TestHTTPPatchTargetClearsPreviouslyDetectedExpiry(t *testing.T) {
	s, db := assetFixture(t)
	v, e := s.Save(context.Background(), "domains", 0, map[string]any{"name": "old.example.com", "expires_on": "2030-01-01T15:59:59.000000000Z"})
	if e != nil {
		t.Fatal(e)
	}
	id := v["id"].(int64)
	seedCheck(t, db, "domains", id)
	router := chi.NewRouter()
	api := humachi.New(router, huma.DefaultConfig("Test", "test"))
	Register(api, db, s.loc)
	request := httptest.NewRequest("PATCH", fmt.Sprintf("/api/v1/domains/%d", id), strings.NewReader(`{"name":"new.org"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("PATCH %d %s", response.Code, response.Body.String())
	}
	var body struct {
		Data map[string]any `json:"data"`
	}
	if e = json.Unmarshal(response.Body.Bytes(), &body); e != nil {
		t.Fatal(e)
	}
	if body.Data["status"] != "unknown" || body.Data["detected_expires_on"] != nil || body.Data["last_check_status"] != nil || body.Data["expires_on"] != nil {
		t.Fatalf("HTTP patch retained prior target check: %s", response.Body.String())
	}
}

// Build current-format test inputs for a business calendar day.
func testExpiryDay(at time.Time) string {
	return time.Date(at.Year(), at.Month(), at.Day(), 23, 59, 59, 0, at.Location()).UTC().Format("2006-01-02T15:04:05.000000000Z")
}
