package assets

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mengdebiao/infra-expiry/internal/platform"
)

// Catches converting by a fixed offset, truncating fractions, or using UTC dates.
func TestSQLCivilDateZoneBoundaries(t *testing.T) {
	_, db := assetFixture(t)
	for _, tc := range []struct{ instant, zone, want string }{
		{"2026-12-09T15:59:59.999999999Z", "Asia/Shanghai", "2026-12-09"},
		{"2026-12-09T16:00:00.000000001Z", "Asia/Shanghai", "2026-12-10"},
		{"2026-12-10T00:00:00.000000001+08:00", "Asia/Shanghai", "2026-12-10"},
		{"2030-07-01T03:59:59.999999999Z", "America/New_York", "2030-06-30"},
		{"2030-07-01T04:00:00Z", "America/New_York", "2030-07-01"},
		{"2026-11-02T04:59:59.999999999Z", "America/New_York", "2026-11-01"},
		{"2026-11-02T05:00:00Z", "America/New_York", "2026-11-02"},
		{"2026-03-08T06:59:59Z", "America/New_York", "2026-03-08"},
		{"2026-03-08T07:00:00Z", "America/New_York", "2026-03-08"},
		{"2026-12-10T00:00:00Z", "Asia/Kathmandu", "2026-12-10"},
		{"2026-12-10T12:00:00Z", "Pacific/Kiritimati", "2026-12-11"},
	} {
		t.Run(tc.zone+"/"+tc.instant, func(t *testing.T) {
			var got string
			if err := db.QueryRow("SELECT infra_expiry_civil_date(?,?)", tc.instant, tc.zone).Scan(&got); err != nil || got != tc.want {
				t.Fatalf("civil date = %q, want %q: %v", got, tc.want, err)
			}
		})
	}
	var nullable sql.NullString
	if err := db.QueryRow("SELECT infra_expiry_civil_date(NULL,?)", "invalid/zone").Scan(&nullable); err != nil || nullable.Valid {
		t.Fatalf("null expiry = %#v: %v", nullable, err)
	}
	for _, args := range [][]any{{"invalid", "UTC"}, {"2026-12-10T00:00:00Z", "invalid/zone"}, {int64(1), "UTC"}, {"2026-12-10T00:00:00Z", nil}} {
		if err := db.QueryRow("SELECT infra_expiry_civil_date(?,?)", args...).Scan(&nullable); err == nil {
			t.Fatalf("accepted invalid arguments: %v", args)
		}
	}
}

// Catches reducing an instant to its date, lexical offset comparisons and losing nanoseconds.
func TestSQLSSLExpiryPreservesInstantAndCivilDaySemantics(t *testing.T) {
	_, db := assetFixture(t)
	for _, tc := range []struct {
		name, zone, at string
		expiry         any
		remaining      any
		status         string
	}{
		{"spring DST has 23 hours", "America/New_York", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z", int64(1), "expiring"},
		{"fall DST has 25 hours", "America/New_York", "2026-11-01T04:00:00Z", "2026-11-02T05:00:00Z", int64(1), "expiring"},
		{"future by one nanosecond", "Asia/Shanghai", "2026-12-09T16:00:00Z", "2026-12-10T00:00:00.000000001+08:00", int64(0), "due_today"},
		{"equal instant with offset", "Asia/Shanghai", "2026-12-09T16:00:00Z", "2026-12-10T00:00:00+08:00", int64(0), "expired"},
		{"past by one nanosecond", "Asia/Shanghai", "2026-12-09T16:00:00Z", "2026-12-09T23:59:59.999999999+08:00", int64(-1), "expired"},
		{"unknown", "UTC", "2026-12-10T00:00:00Z", nil, nil, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			at, err := time.Parse(time.RFC3339Nano, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"manual", "automatic"} {
				if _, err = db.Exec("DELETE FROM ssl_monitors"); err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("INSERT INTO ssl_monitors(host,expiry_mode,not_after,detected_not_after,created_at,updated_at) VALUES('time.example',?,?,?,?,?)", mode, tc.expiry, tc.expiry, tc.at, tc.at); err != nil {
					t.Fatal(err)
				}
				s := New(db, loc)
				var remaining, expiry any
				var status string
				if err = db.QueryRow(s.expiryCTE("ssl_monitors")+"SELECT _expiry,_remaining,_status FROM filtered", s.expiryArgsAt("ssl_monitors", at)...).Scan(&expiry, &remaining, &status); err != nil {
					t.Fatal(err)
				}
				if expiry != tc.expiry || remaining != tc.remaining || status != tc.status {
					t.Fatalf("%s: expiry=%v, remaining=%v, status=%s; want %v/%v/%s", mode, expiry, remaining, status, tc.expiry, tc.remaining, tc.status)
				}
			}
		})
	}
	var ordered string
	if err := db.QueryRow("SELECT infra_expiry_instant_order(?)", "2026-12-10T00:00:00.123456789+08:00").Scan(&ordered); err != nil || ordered != "2026-12-09T16:00:00.123456789Z" {
		t.Fatalf("instant sort value = %q: %v", ordered, err)
	}
}

// Catches shared timezone state leaking between simultaneously used connections.
func TestSQLCivilDateConcurrentZones(t *testing.T) {
	_, db := assetFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			zone, want := "Asia/Shanghai", "2026-12-10"
			if i%2 == 0 {
				zone, want = "America/New_York", "2026-12-09"
			}
			for j := 0; j < 20; j++ {
				var got string
				if err := db.QueryRow("SELECT infra_expiry_civil_date(?,?)", "2026-12-09T16:00:00Z", zone).Scan(&got); err != nil || got != want {
					t.Errorf("zone %s = %q, want %q: %v", zone, got, want, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

// Catches loading and allocating a new IANA timezone for every stored timestamp.
func TestSQLCivilDateReusesZoneData(t *testing.T) {
	_, db := assetFixture(t)
	if _, err := db.Exec("CREATE TABLE civil_dates(value TEXT); WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1000) INSERT INTO civil_dates SELECT '2026-12-09T16:00:00.123456789Z' FROM n"); err != nil {
		t.Fatal(err)
	}
	allocations := testing.AllocsPerRun(3, func() {
		var length int
		if err := db.QueryRow("SELECT sum(length(infra_expiry_civil_date(value,?))) FROM civil_dates", "Asia/Shanghai").Scan(&length); err != nil || length != 10000 {
			t.Fatalf("converted date lengths = %d: %v", length, err)
		}
	})
	// SQL dispatch and date formatting allocate; rereading zone data adds tens
	// of allocations per row. Keep a generous budget for the normal SQL path.
	if allocations > 10000 {
		t.Fatalf("1000 civil dates allocated %.0f objects; timezone data should be reused", allocations)
	}
}

// Catches retaining invalid names, growing without a limit, or rejecting valid
// zones after the retention limit is reached.
func TestCivilLocationCacheBoundsRetentionWithoutRestrictingZones(t *testing.T) {
	var cache civilLocationCache
	first, err := cache.load("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	second, err := cache.load("Asia/Shanghai")
	if err != nil || first != second {
		t.Fatalf("validated location was reloaded: %v", err)
	}
	for _, zone := range []string{"invalid/zone", "../UTC", "/UTC"} {
		if _, err = cache.load(zone); err == nil {
			t.Fatalf("accepted invalid zone %q", zone)
		}
	}
	if len(cache.locations) != 1 {
		t.Fatalf("invalid names retained: %d locations", len(cache.locations))
	}
	zones := []string{
		"Africa/Abidjan", "Africa/Cairo", "Africa/Johannesburg", "Africa/Lagos", "Africa/Nairobi",
		"Europe/Amsterdam", "Europe/Berlin", "Europe/London", "Europe/Madrid", "Europe/Moscow", "Europe/Paris", "Europe/Rome", "Europe/Stockholm", "Europe/Zurich",
		"Asia/Dubai", "Asia/Hong_Kong", "Asia/Kathmandu", "Asia/Kolkata", "Asia/Seoul", "Asia/Singapore", "Asia/Tokyo",
		"America/Chicago", "America/Denver", "America/Los_Angeles", "America/Mexico_City", "America/New_York", "America/Sao_Paulo", "America/Toronto",
		"Pacific/Auckland", "Pacific/Guam", "Pacific/Honolulu", "Pacific/Kiritimati",
		"Australia/Perth", "Australia/Sydney",
	}
	for _, zone := range zones {
		loc, err := cache.load(zone)
		if err != nil || loc.String() != zone {
			t.Fatalf("valid zone %q unavailable: %v", zone, err)
		}
	}
	if len(cache.locations) > maxCivilLocations {
		t.Fatalf("retention exceeded its bound: %d locations", len(cache.locations))
	}
	loc, err := cache.load("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	if got := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC).In(loc).Format("2006-01-02"); got != "2026-12-10" {
		t.Fatalf("uncached valid zone converted to %s", got)
	}
}

func benchmarkAssetDB(b *testing.B) (*Service, *sql.DB) {
	b.Helper()
	db, closeDB, err := platform.Open(context.Background(), platform.Config{DataDir: b.TempDir()})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { closeDB() })
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		b.Fatal(err)
	}
	return New(db, loc), db
}

func BenchmarkSSLStatus20000(b *testing.B) {
	s, db := benchmarkAssetDB(b)
	if _, err := db.Exec("WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<20000) INSERT INTO ssl_monitors(host,not_after,expiry_mode,created_at,updated_at) SELECT 'ssl-'||i||'.example','2030-01-01T00:00:00.123456789Z','manual','2026-12-10T00:00:00Z','2026-12-10T00:00:00Z' FROM n"); err != nil {
		b.Fatal(err)
	}
	query := s.expiryCTE("ssl_monitors") + "SELECT _status,count(*) FROM filtered GROUP BY _status"
	args := s.expiryArgsAt("ssl_monitors", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := db.Query(query, args...)
		if err != nil {
			b.Fatal(err)
		}
		for rows.Next() {
			var status string
			var count int64
			if err = rows.Scan(&status, &count); err != nil {
				b.Fatal(err)
			}
			if status != "normal" || count != 20000 {
				b.Fatalf("status=%s count=%d", status, count)
			}
		}
		if err = rows.Err(); err != nil {
			b.Fatal(err)
		}
		rows.Close()
	}
}

func BenchmarkCommonExpirySort20000(b *testing.B) {
	for _, table := range []string{"domains", "servers"} {
		b.Run(table, func(b *testing.B) {
			s, db := benchmarkAssetDB(b)
			seedSortAssets(b, db, table, 20000)
			query := s.expiryCTE(table) + "SELECT * FROM filtered WHERE _management_status!='archived' ORDER BY _expiry ASC,id ASC LIMIT 20"
			args := s.expiryArgsAt(table, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				rows, err := db.Query(query, args...)
				if err != nil {
					b.Fatal(err)
				}
				count := 0
				for rows.Next() {
					if _, err = scanRow(rows); err != nil {
						b.Fatal(err)
					}
					count++
				}
				if err = rows.Err(); err != nil || count != 20 {
					b.Fatalf("rows=%d: %v", count, err)
				}
				rows.Close()
			}
		})
	}
}

func seedSortAssets(t testing.TB, db *sql.DB, table string, count int) {
	t.Helper()
	query := fmt.Sprintf("WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<%d) INSERT INTO %s(name,expires_on,created_at,updated_at) SELECT 'asset-'||i||'.example',CASE WHEN i%%10=0 THEN NULL ELSE date('2030-01-01','+'||(i%%365)||' days')||'T15:59:59.000000000Z' END,'2026-12-10T00:00:00Z','2026-12-10T00:00:00Z' FROM n", count, table)
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}
