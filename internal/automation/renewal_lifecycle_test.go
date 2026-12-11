package automation

import (
	"context"
	"errors"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"sync/atomic"
	"testing"
	"time"
)

func TestDomainDetectionLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		current, detected    *string
		fail                 bool
		want, source, verify any
	}{{"establish", nil, datePtr("2031-01-01T15:59:59.000000000Z"), false, "2031-01-01T15:59:59.000000000Z", "detected", "matched"}, {"matched", datePtr("2030-01-01T15:59:59.000000000Z"), datePtr("2030-01-01T15:59:59.000000000Z"), false, "2030-01-01T15:59:59.000000000Z", "manual", "matched"}, {"later", datePtr("2030-01-01T15:59:59.000000000Z"), datePtr("2031-01-01T15:59:59.000000000Z"), false, "2031-01-01T15:59:59.000000000Z", "detected", "matched"}, {"earlier", datePtr("2030-01-01T15:59:59.000000000Z"), datePtr("2029-01-01T15:59:59.000000000Z"), false, "2030-01-01T15:59:59.000000000Z", "manual", "conflict"}, {"failed", datePtr("2030-01-01T15:59:59.000000000Z"), nil, true, "2030-01-01T15:59:59.000000000Z", "manual", "pending"}, {"unknown result", nil, nil, false, nil, nil, "unknown"}, {"no new date", datePtr("2030-01-01T15:59:59.000000000Z"), nil, false, "2030-01-01T15:59:59.000000000Z", "manual", "pending"}} {
		t.Run(tc.name, func(t *testing.T) {
			db, cfg := fixture(t)
			loc, _ := time.LoadLocation("Asia/Shanghai")
			a := assets.New(db, loc)
			body := map[string]any{"name": "lifecycle.example"}
			if tc.current != nil {
				body["expires_on"] = *tc.current
			}
			row, e := a.Save(context.Background(), "domains", 0, body)
			if e != nil {
				t.Fatal(e)
			}
			id := row["id"].(int64)
			s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
				if tc.fail {
					return DomainResult{}, errors.New("fixture failure")
				}
				return DomainResult{ExpiresOn: tc.detected}, nil
			}})
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			if _, e = s.EnqueueChecks(context.Background(), "domain.check", []int64{id}); e != nil {
				t.Fatal(e)
			}
			if e = s.runOne(context.Background()); e != nil {
				t.Fatal(e)
			}
			row, e = a.Read(context.Background(), "domains", id)
			if e != nil || row["expires_on"] != tc.want || row["effective_expires_on"] != tc.want || row["expiry_source"] != tc.source || row["expiry_verification"] != tc.verify {
				t.Fatalf("%v %v", row, e)
			}
			var n int
			db.QueryRow("SELECT count(*) FROM domain_renewals").Scan(&n)
			if n != 0 {
				t.Fatal("detection produced payment")
			}
		})
	}
}
func datePtr(s string) *string { return &s }
func TestDomainReminderUsesCurrentDateAndInvalidatesOldDelivery(t *testing.T) {
	db, cfg := fixture(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	a := assets.New(db, loc)
	before := testExpiryDay(time.Now().In(loc).AddDate(0, 0, 2))
	after := testExpiryDay(time.Now().In(loc).AddDate(1, 0, 0))
	row, e := a.Save(ctx, "domains", 0, map[string]any{"name": "reminder.example", "expires_on": before})
	if e != nil {
		t.Fatal(e)
	}
	id := row["id"].(int64)
	var sends atomic.Int32
	s, e := newService(db, cfg, dependencies{send: func(context.Context, string, string, string, string) error { sends.Add(1); return nil }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-reminder-fixture"}); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	db.Exec("UPDATE domains SET detected_expires_on=? WHERE id=?", before, id)
	if _, e = a.CorrectExpiry(ctx, "domains", id, map[string]any{"expires_on": after, "expected_expires_on": before, "source": "manual"}); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	var n int
	db.QueryRow("SELECT count(*) FROM notification_deliveries").Scan(&n)
	if sends.Load() != 0 || n != 1 {
		t.Fatalf("old current expiry sent=%d deliveries=%d", sends.Load(), n)
	}
}
