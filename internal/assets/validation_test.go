package assets

import (
	"database/sql"
	"testing"
)

func TestSSLAcceptsIPv6AndDomainRequiresRegistrableRoot(t *testing.T) {
	host, port, e := normalizeHost("2001:db8::1")
	if e != nil || host != "2001:db8::1" || port != 0 {
		t.Fatalf("IPv6 host %q/%d: %v", host, port, e)
	}
	for _, input := range []string{"127.0.0.1", "localhost", "https://user:secret@example.com"} {
		if _, e := normalizeDomain(input); e == nil {
			t.Fatalf("accepted domain %q", input)
		}
	}
	name, e := normalizeDomain("https://WWW.Example.COM/path?q=1")
	if e != nil || name != "example.com" {
		t.Fatalf("root %s %v", name, e)
	}
}
func TestSQLTimestampCivilDateAndNanosecondOrder(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var date string
	if e = db.QueryRow("SELECT infra_expiry_civil_date(?,?)", "2030-07-01T00:30:00Z", "America/New_York").Scan(&date); e != nil || date != "2030-06-30" {
		t.Fatalf("civil date %s %v", date, e)
	}
	var expired int64
	if e = db.QueryRow("SELECT infra_expiry_instant_expired(?,?)", "2030-01-01T00:00:00.000000001Z", "2030-01-01T00:00:00.000000002Z").Scan(&expired); e != nil || expired != 1 {
		t.Fatalf("exact comparison %d %v", expired, e)
	}
	var earlier string
	if e = db.QueryRow("SELECT value FROM(SELECT ? value UNION ALL SELECT ?)ORDER BY infra_expiry_instant_order(value) LIMIT 1", "2030-01-01T00:00:00.1Z", "2030-01-01T00:00:00Z").Scan(&earlier); e != nil || earlier != "2030-01-01T00:00:00Z" {
		t.Fatalf("timestamp order %s %v", earlier, e)
	}
}
