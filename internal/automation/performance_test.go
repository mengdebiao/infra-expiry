package automation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"modernc.org/sqlite"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func seedChecks(t *testing.T, db *sql.DB, domains, ssl int) {
	t.Helper()
	now := stamp(time.Now())
	loc, e := time.LoadLocation("Asia/Shanghai")
	if e != nil {
		t.Fatal(e)
	}
	today := time.Now().In(loc).Format("2006-01-02")
	for i := 0; i < domains; i++ {
		if _, e := db.Exec("INSERT INTO domains(name,expires_on,auto_check,created_at,updated_at) VALUES(?,?,1,?,?)", fmt.Sprintf("pending-%d.example", i), today, now, now); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < ssl; i++ {
		if _, e := db.Exec("INSERT INTO ssl_monitors(host,auto_check,created_at,updated_at) VALUES(?,1,?,?)", fmt.Sprintf("ssl-%d.example", i), now, now); e != nil {
			t.Fatal(e)
		}
	}
}

func TestPeriodicUsesRemainingQueueCapacity(t *testing.T) {
	db, cfg := fixture(t)
	seedChecks(t, db, 100, 0)
	ctx := context.Background()
	for i := 0; i < 30; i++ {
		if _, e := db.Exec("INSERT INTO jobs(kind,available_ns,created_at,updated_at) VALUES('notification.test',?,?,?)", time.Now().UnixNano(), stamp(time.Now()), stamp(time.Now())); e != nil {
			t.Fatal(e)
		}
	}
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.queuePeriodic(ctx, time.Now(), 24)
	var n int
	db.QueryRow("SELECT count(*) FROM jobs WHERE kind='domain.check'").Scan(&n)
	if n != 70 {
		t.Fatalf("unused queue capacity: queued %d checks, want70", n)
	}
}

func TestPeriodicMakesProgressForBothCheckKinds(t *testing.T) {
	db, cfg := fixture(t)
	seedChecks(t, db, 100, 1)
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.queuePeriodic(context.Background(), time.Now(), 24)
	var n, total int
	db.QueryRow("SELECT count(*) FROM jobs WHERE kind='ssl.check'").Scan(&n)
	db.QueryRow("SELECT count(*) FROM jobs").Scan(&total)
	if n != 1 || total != 100 {
		t.Fatalf("unfair or underfilled queue: ssl=%d total=%d", n, total)
	}
}

func TestPeriodicRotatesWithOneQueueSlot(t *testing.T) {
	db, cfg := fixture(t)
	cfg.JobsMaxPending = 1
	seedChecks(t, db, 2, 2)
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.queuePeriodic(context.Background(), time.Now(), 24)
	var first, last string
	db.QueryRow("SELECT kind FROM jobs ORDER BY id LIMIT 1").Scan(&first)
	if _, e = db.Exec("UPDATE jobs SET state='succeeded'"); e != nil {
		t.Fatal(e)
	}
	s.queuePeriodic(context.Background(), time.Now(), 24)
	db.QueryRow("SELECT kind FROM jobs ORDER BY id DESC LIMIT 1").Scan(&last)
	if first == "" || first == last {
		t.Fatalf("single-slot starvation: first=%q next=%q", first, last)
	}
}

type countedDriver struct {
	rows *atomic.Int64
	base sqlite.Driver
}

func (d *countedDriver) Open(name string) (driver.Conn, error) {
	c, e := d.base.Open(name)
	if e != nil {
		return nil, e
	}
	return &countedConn{Conn: c, rows: d.rows}, nil
}

type countedConn struct {
	driver.Conn
	rows *atomic.Int64
}

func (c *countedConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	r, e := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if e != nil {
		return nil, e
	}
	return &countedRows{Rows: r, n: c.rows}, nil
}
func (c *countedConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
}

type countedRows struct {
	driver.Rows
	n *atomic.Int64
}

func (r *countedRows) Next(v []driver.Value) error {
	e := r.Rows.Next(v)
	if e != io.EOF && e == nil {
		r.n.Add(1)
	}
	return e
}

var countedSequence atomic.Int64

// Catches accidentally scanning every asset again while validating one delivery.
func TestReminderValidationReadsOnlyItsTarget(t *testing.T) {
	db, cfg := fixture(t)
	seedChecks(t, db, 500, 0)
	var rows atomic.Int64
	name := fmt.Sprintf("counted-reminder-%d", countedSequence.Add(1))
	sql.Register(name, &countedDriver{rows: &rows})
	counted, e := sql.Open(name, "file:"+filepath.Join(cfg.DataDir, "app.sqlite")+"?_txlock=immediate")
	if e != nil {
		t.Fatal(e)
	}
	defer counted.Close()
	counted.SetMaxOpenConns(1)
	s, e := newService(counted, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	rows.Store(0)
	id := int64(1)
	loc, _ := cfg.BusinessLocation()
	expiry := time.Now().In(loc).Format("2006-01-02")
	valid, e := s.reminderStillValid(context.Background(), "domains", &id, expiry)
	if e != nil || !valid {
		t.Fatalf("valid reminder rejected: %v %v", valid, e)
	}
	if n := rows.Load(); n > 3 {
		t.Fatalf("one delivery read %d rows, expected bounded point lookup", n)
	}
}
