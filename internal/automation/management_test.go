package automation

import (
	"context"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func managementAction(t *testing.T, a *assets.Service, s *Service, id int64, action string) {
	t.Helper()
	r := chi.NewRouter()
	assets.Register(humachi.New(r, huma.DefaultConfig("test", "1")), s.db, s.loc)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/domains/"+strconv.FormatInt(id, 10)+"/management", strings.NewReader(`{"action":"`+action+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("management action: %d %s", w.Code, w.Body.String())
	}
}

// Catches queue and send-time state gates sharing only the stored reminder preference.
func TestManagementRetirementStopsQueuedReminderAndPreservesSSL(t *testing.T) {
	db, cfg := fixture(t)
	ctx := context.Background()
	loc, _ := cfg.BusinessLocation()
	a := assets.New(db, loc)
	today := testExpiryDay(time.Now().In(loc))
	row, e := a.Save(ctx, "domains", 0, map[string]any{"name": "queued.example", "expires_on": today})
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
	if _, e = s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-management-fixture"}); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	managementAction(t, a, s, id, "retire")
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if sends.Load() != 0 {
		t.Fatal("retired reminder sent")
	}
	if _, e = a.Save(ctx, "ssl_monitors", 0, map[string]any{"host": "ssl.example", "expiry_mode": "manual", "not_after": time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}); e != nil {
		t.Fatal(e)
	}
	if e = s.queueReminders(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if sends.Load() != 1 {
		t.Fatal("SSL reminder affected")
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM notification_deliveries WHERE resource_type='domains'").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}

// Catches retiring observations extending the registered date, or automatic/manual checks admitting archived assets.
func TestManagementRetiringObservationAndArchiveQueues(t *testing.T) {
	db, cfg := fixture(t)
	ctx := context.Background()
	loc, _ := cfg.BusinessLocation()
	a := assets.New(db, loc)
	future := testExpiryDay(time.Now().In(loc).AddDate(0, 0, 2))
	later := testExpiryDay(time.Now().In(loc).AddDate(1, 0, 0))
	row, e := a.Save(ctx, "domains", 0, map[string]any{"name": "observation.example", "expires_on": future})
	if e != nil {
		t.Fatal(e)
	}
	id := row["id"].(int64)
	var calls atomic.Int32
	s, e := newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
		calls.Add(1)
		return DomainResult{ExpiresOn: &later}, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	managementAction(t, a, s, id, "retire")
	if _, e = s.EnqueueChecks(ctx, "domain.check", []int64{id}); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	got, e := a.Read(ctx, "domains", id)
	if e != nil || got["expires_on"] != future || got["detected_expires_on"] != later || got["last_check_status"] != "succeeded" {
		t.Fatal(got, e)
	}
	managementAction(t, a, s, id, "archive")
	active, e := a.Save(ctx, "domains", 0, map[string]any{"name": "active.example"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnqueueChecks(ctx, "domain.check", []int64{active["id"].(int64), id}); e == nil {
		t.Fatal("batch admitted archive")
	}
	s.queuePeriodic(ctx, time.Now(), 1)
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 2 {
		t.Fatal("periodic check admitted archive or skipped active", calls.Load())
	}
}

// Crosses the real deadline without changing updated_at, at execution or finish.
func TestManagementDeadlineGatesExecutionAndCompletion(t *testing.T) {
	for _, stage := range []string{"execution", "completion"} {
		t.Run(stage, func(t *testing.T) {
			db, cfg := fixture(t)
			ctx := context.Background()
			loc, _ := cfg.BusinessLocation()
			a := assets.New(db, loc)
			today := testExpiryDay(time.Now().In(loc))
			expired := time.Now().Add(-time.Second).UTC().Format("2006-01-02T15:04:05.000000000Z")
			later := testExpiryDay(time.Now().In(loc).AddDate(1, 0, 0))
			row, e := a.Save(ctx, "domains", 0, map[string]any{"name": "midnight.example", "expires_on": today})
			if e != nil {
				t.Fatal(e)
			}
			id := row["id"].(int64)
			var calls int
			var s *Service
			s, e = newService(db, cfg, dependencies{domain: func(context.Context, string) (DomainResult, error) {
				calls++
				if _, err := db.Exec("UPDATE domains SET expires_on=? WHERE id=?", expired, id); err != nil {
					t.Fatal(err)
				}
				return DomainResult{ExpiresOn: &later}, nil
			}})
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			managementAction(t, a, s, id, "retire")
			jobs, e := s.EnqueueChecks(ctx, "domain.check", []int64{id})
			if e != nil {
				t.Fatal(e)
			}
			if stage == "execution" {
				if _, err := db.Exec("UPDATE domains SET expires_on=? WHERE id=?", expired, id); err != nil {
					t.Fatal(err)
				}
			}
			if e = s.runOne(ctx); e != nil {
				t.Fatal(e)
			}
			wantCalls := 0
			if stage == "completion" {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatal(calls)
			}
			got, e := a.Read(ctx, "domains", id)
			if e != nil || got["detected_expires_on"] != nil || got["expires_on"] != expired || got["last_check_status"] != nil {
				t.Fatal(got, e)
			}
			job, e := s.GetJob(ctx, jobs[0].ID)
			if e != nil || job.State != "cancelled" {
				t.Fatal(job, e)
			}
		})
	}
}
