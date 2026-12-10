package automation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func systemSnapshot(t *testing.T, s *Service) map[string]any {
	t.Helper()
	d, e := s.Diagnostics(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(d["status"])
	if e != nil {
		t.Fatal(e)
	}
	var status map[string]any
	if e = json.Unmarshal(raw, &status); e != nil {
		t.Fatal(e)
	}
	if status == nil {
		t.Fatal("diagnostics do not expose a current system status")
	}
	return status
}

func healthyService(t *testing.T, dep dependencies) *Service {
	t.Helper()
	db, cfg := fixture(t)
	s, e := newService(db, cfg, dep)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	s.running = true
	if e = s.runOne(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e = s.scheduleOnce(context.Background(), time.Now()); e != nil {
		t.Fatal(e)
	}
	for i := range s.workerObservations {
		s.workerObservations[i].LastSuccess = time.Now()
	}
	return s
}

func TestSystemStatusHealthyWorkerCannotMaskUnresponsiveWorker(t *testing.T) {
	s := healthyService(t, dependencies{})
	now := time.Now()
	s.mu.Lock()
	s.startedAt = now.Add(-time.Hour)
	s.workerObservations[0].LastSuccess = now.Add(-2 * time.Minute)
	s.workerObservations[1].LastSuccess = now
	s.mu.Unlock()
	if c := component(t, systemSnapshot(t, s), "worker"); c["state"] != "warning" {
		t.Fatal("healthy worker masked stalled peer", c)
	}
	s.observeWorker(0, nil, time.Now())
	if c := component(t, systemSnapshot(t, s), "worker"); c["state"] != "healthy" || c["recovered_at"] == nil {
		t.Fatal("stalled worker recovery has no evidence", c)
	}
}
func component(t *testing.T, status map[string]any, code string) map[string]any {
	t.Helper()
	for _, raw := range status["components"].([]any) {
		c := raw.(map[string]any)
		if c["code"] == code {
			return c
		}
	}
	t.Fatal("missing component", code)
	return nil
}
func TestSystemStatusErrorRecoversWithoutClearingHistory(t *testing.T) {
	s := healthyService(t, dependencies{})
	ctx := context.Background()
	if systemSnapshot(t, s)["state"] != "healthy" {
		t.Fatal("successful cycles with disabled notifications should be healthy")
	}
	if _, e := s.db.Exec("ALTER TABLE jobs RENAME TO unavailable_jobs"); e != nil {
		t.Fatal(e)
	}
	if e := s.runOne(ctx); e == nil {
		t.Fatal("database failure not reproduced")
	}
	if _, e := s.db.Exec("ALTER TABLE unavailable_jobs RENAME TO jobs"); e != nil {
		t.Fatal(e)
	}
	failed := systemSnapshot(t, s)
	if component(t, failed, "worker")["state"] != "warning" {
		t.Fatal(failed)
	}
	if e := s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	recovered := systemSnapshot(t, s)
	c := component(t, recovered, "worker")
	if recovered["state"] != "healthy" || c["recovered_at"] == nil || c["last_error_at"] == nil || c["since"] != nil {
		t.Fatal("recovered worker remained unhealthy", recovered)
	}
	d, _ := s.Diagnostics(ctx)
	if d["worker_errors"] != uint64(1) {
		t.Fatal("recovery erased error history", d)
	}
}
func TestSystemStatusSchedulerRecoveryAndMissingHeartbeat(t *testing.T) {
	s := healthyService(t, dependencies{})
	ctx := context.Background()
	if _, e := s.db.Exec("ALTER TABLE preferences RENAME TO unavailable_preferences"); e != nil {
		t.Fatal(e)
	}
	if e := s.scheduleOnce(ctx, time.Now()); e == nil {
		t.Fatal("scheduler database error not reproduced")
	}
	if _, e := s.db.Exec("ALTER TABLE unavailable_preferences RENAME TO preferences"); e != nil {
		t.Fatal(e)
	}
	if component(t, systemSnapshot(t, s), "scheduler")["state"] != "warning" {
		t.Fatal("scheduler failure missing")
	}
	if e := s.scheduleOnce(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "scheduler"); c["state"] != "healthy" || c["recovered_at"] == nil {
		t.Fatal(c)
	}
	s.mu.Lock()
	s.schedulerObservation.LastSuccess = time.Now().Add(-2 * time.Minute)
	s.mu.Unlock()
	if component(t, systemSnapshot(t, s), "scheduler")["state"] != "warning" {
		t.Fatal("started flag masked missing heartbeat")
	}
	if e := s.scheduleOnce(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "scheduler"); c["state"] != "healthy" || c["recovered_at"] == nil {
		t.Fatal("scheduler stall recovery missing", c)
	}
}
func TestSystemStatusNormalQueueRetryAndProgressDoNotAlarm(t *testing.T) {
	s := healthyService(t, dependencies{})
	ctx := context.Background()
	now := time.Now()
	for i := 0; i < 20; i++ {
		if _, e := s.db.Exec("INSERT INTO jobs(kind,available_ns,created_at,updated_at) VALUES('domain.check',?,?,?)", now.Add(-time.Hour).UnixNano(), stamp(now.Add(-time.Hour)), stamp(now)); e != nil {
			t.Fatal(e)
		}
	}
	s.mu.Lock()
	s.lastProgress = now
	s.mu.Unlock()
	if systemSnapshot(t, s)["state"] != "healthy" {
		t.Fatal("ongoing batch treated as stuck")
	}
	if _, e := s.db.Exec("UPDATE jobs SET available_ns=?", now.Add(time.Minute).UnixNano()); e != nil {
		t.Fatal(e)
	}
	s.mu.Lock()
	s.startedAt = now.Add(-time.Hour)
	s.lastProgress = now.Add(-time.Hour)
	s.mu.Unlock()
	d, e := s.Diagnostics(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if d["ready"] != 0 || d["retry_waiting"] != 20 || systemSnapshot(t, s)["state"] != "healthy" {
		t.Fatal("retry wait treated as stuck", d)
	}
	if _, e = s.db.Exec("UPDATE jobs SET available_ns=?", now.Add(-time.Hour).UnixNano()); e != nil {
		t.Fatal(e)
	}
	if component(t, systemSnapshot(t, s), "worker")["state"] != "warning" {
		t.Fatal("eligible idle queue not reported")
	}
	if e := s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "worker"); c["state"] != "healthy" || c["recovered_at"] == nil {
		t.Fatal("queue stall recovery missing", c)
	}
}
func TestBarkStatusFailureRecoveryAndConfigRevision(t *testing.T) {
	fail := true
	s := healthyService(t, dependencies{send: func(context.Context, string, string, string, string) error {
		if fail {
			return errors.New("private endpoint detail")
		}
		return nil
	}})
	ctx := context.Background()
	if _, e := s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "secret-device-key"}); e != nil {
		t.Fatal(e)
	}
	if component(t, systemSnapshot(t, s), "bark")["state"] != "unknown" {
		t.Fatal("untested configuration reported healthy")
	}
	jobs, e := s.EnqueueTest(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if component(t, systemSnapshot(t, s), "bark")["state"] != "warning" {
		t.Fatal("failed actual send not reported")
	}
	fail = false
	var delivery int64
	if e = s.db.QueryRow("SELECT delivery_id FROM jobs WHERE id=?", jobs[0].ID).Scan(&delivery); e != nil {
		t.Fatal(e)
	}
	if _, e = s.RetryDelivery(ctx, delivery); e != nil {
		t.Fatal(e)
	}
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	c := component(t, systemSnapshot(t, s), "bark")
	if c["state"] != "healthy" || c["recovered_at"] == nil || c["last_error_at"] == nil {
		t.Fatal(c)
	}
	if _, e = s.ConfigureNotifications(ctx, map[string]any{"bark_device_key": "new-key"}); e != nil {
		t.Fatal(e)
	}
	if component(t, systemSnapshot(t, s), "bark")["state"] != "unknown" {
		t.Fatal("new config inherited old successful result")
	}
	if _, e = s.ConfigureNotifications(ctx, map[string]any{"enabled": false}); e != nil {
		t.Fatal(e)
	}
	if c = component(t, systemSnapshot(t, s), "bark"); c["state"] != "disabled" || systemSnapshot(t, s)["state"] != "healthy" {
		t.Fatal("disabled channel treated as failure", c)
	}
}
func TestBarkStatusLateOldConfigurationResultCannotOverwriteNewConfig(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s := healthyService(t, dependencies{send: func(context.Context, string, string, string, string) error {
		close(started)
		<-release
		return errors.New("old config failed")
	}})
	ctx := context.Background()
	if _, e := s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "old-key"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.EnqueueTest(ctx); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- s.runOne(ctx) }()
	<-started
	_, e := s.ConfigureNotifications(ctx, map[string]any{"bark_device_key": "new-key"})
	close(release)
	if e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "bark"); c["state"] != "unknown" || c["last_error_at"] != nil {
		t.Fatal("stale result corrupted current config", c)
	}
}

func TestBarkStatusUserCancellationIsUncertainRatherThanChannelFailure(t *testing.T) {
	started := make(chan struct{})
	s := healthyService(t, dependencies{send: func(ctx context.Context, _ string, _ string, _ string, _ string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}})
	ctx := context.Background()
	if _, e := s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-key"}); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.EnqueueTest(ctx)
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- s.runOne(ctx) }()
	<-started
	if e = s.Cancel(ctx, jobs[0].ID); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "bark"); c["state"] != "unknown" || c["last_error_at"] != nil {
		t.Fatal("intentional cancellation falsely blamed Bark", c)
	}
}

func TestBarkStatusConfirmedRejectionSurvivesConcurrentCancellation(t *testing.T) {
	var s *Service
	var jobID int64
	s = healthyService(t, dependencies{send: func(context.Context, string, string, string, string) error {
		if e := s.Cancel(context.Background(), jobID); e != nil {
			t.Error(e)
		}
		return errors.New("Bark rejected notification")
	}})
	ctx := context.Background()
	if _, e := s.ConfigureNotifications(ctx, map[string]any{"enabled": true, "bark_device_key": "isolated-key"}); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.EnqueueTest(ctx)
	if e != nil {
		t.Fatal(e)
	}
	jobID = jobs[0].ID
	if e = s.runOne(ctx); e != nil {
		t.Fatal(e)
	}
	if c := component(t, systemSnapshot(t, s), "bark"); c["state"] != "warning" {
		t.Fatal("confirmed rejection lost in cancel race", c)
	}
}

func TestSystemStatusDoesNotAssumeStartedServiceIsHealthy(t *testing.T) {
	db, cfg := fixture(t)
	s, e := newService(db, cfg, dependencies{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.running = true
	status := systemSnapshot(t, s)
	if status["state"] != "unknown" {
		t.Fatal("unobserved scheduler/worker reported healthy", status)
	}
}
