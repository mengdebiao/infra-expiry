package automation

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"github.com/mengdebiao/infra-expiry/internal/outbound"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net"
	"sync"
	"time"
)

type PublicJob struct {
	ID           int64   `json:"id"`
	Kind         string  `json:"kind"`
	ResourceType string  `json:"resource_type"`
	ResourceID   *int64  `json:"resource_id"`
	State        string  `json:"state"`
	Attempt      int     `json:"attempt"`
	AvailableAt  string  `json:"available_at"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
	ErrorCode    *string `json:"error_code"`
}
type dependencies struct {
	domain func(context.Context, string) (DomainResult, error)
	ssl    func(context.Context, string, int, string) (SSLResult, error)
	send   func(context.Context, string, string, string, string) error
}
type Service struct {
	db                                      *sql.DB
	cfg                                     platform.Config
	loc                                     *time.Location
	detector                                *Detector
	dep                                     dependencies
	cipher                                  cipher.AEAD
	ctx                                     context.Context
	cancel                                  context.CancelFunc
	wg                                      sync.WaitGroup
	mu                                      sync.Mutex
	active                                  map[int64]context.CancelFunc
	running                                 bool
	nextCheck                               time.Time
	startedAt                               time.Time
	schedulerObservation, workerObservation stageObservation
	workerObservations                      []stageObservation
	lastProgress                            time.Time
	periodicTurn                            int
	workerErrors, schedulerErrors           uint64
	lastRuntimeError                        string
	executionAttempts                       uint64
	executionTotalMS, executionMaxMS        float64
	outcomes                                map[string]uint64
	once                                    sync.Once
}

func New(db *sql.DB, c platform.Config) (*Service, error) { return newService(db, c, dependencies{}) }
func newService(db *sql.DB, c platform.Config, dep dependencies) (*Service, error) {
	if c.JobsWorkers == 0 {
		c.JobsWorkers = 2
	}
	if c.JobsMaxPending == 0 {
		c.JobsMaxPending = 100
	}
	loc, e := c.BusinessLocation()
	if e != nil {
		return nil, e
	}
	d, e := newDetector(c)
	if e != nil {
		return nil, e
	}
	a, e := keyCipher(c.DataDir)
	if e != nil {
		d.Close()
		return nil, e
	}
	if dep.domain == nil {
		dep.domain = d.Domain
	}
	if dep.ssl == nil {
		dep.ssl = d.SSL
	}
	if dep.send == nil {
		dep.send = d.sendBark
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: db, cfg: c, loc: loc, detector: d, dep: dep, cipher: a, ctx: ctx, cancel: cancel, active: map[int64]context.CancelFunc{}, workerObservations: make([]stageObservation, c.JobsWorkers), startedAt: time.Now(), nextCheck: time.Now().Add(time.Minute)}, nil
}
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getJob(ctx context.Context, q queryer, id int64) (PublicJob, error) {
	var j PublicJob
	var rid sql.NullInt64
	var code sql.NullString
	var ns int64
	e := q.QueryRowContext(ctx, "SELECT id,kind,resource_type,resource_id,state,attempt,available_ns,created_at,updated_at,error_code FROM jobs WHERE id=?", id).Scan(&j.ID, &j.Kind, &j.ResourceType, &rid, &j.State, &j.Attempt, &ns, &j.CreatedAt, &j.UpdatedAt, &code)
	if e == sql.ErrNoRows {
		return j, huma.Error404NotFound("job not found")
	}
	if rid.Valid {
		v := rid.Int64
		j.ResourceID = &v
	}
	if code.Valid {
		v := code.String
		j.ErrorCode = &v
	}
	j.AvailableAt = stamp(time.Unix(0, ns))
	return j, e
}
func (s *Service) domainManagement(ctx context.Context, q queryer, id any, at time.Time) (string, error) {
	var state string
	e := q.QueryRowContext(ctx, "SELECT "+assetmanagement.SQL("management_status", "expires_on", "?")+" FROM domains WHERE id=?", at.In(s.loc).Format("2006-01-02"), id).Scan(&state)
	return state, e
}
func (s *Service) GetJob(ctx context.Context, id int64) (PublicJob, error) {
	return getJob(ctx, s.db, id)
}
func event(ctx context.Context, tx *sql.Tx, category, action, typ string, id any, message, outcome string) error {
	return audit.Write(ctx, tx, category, action, typ, id, message, outcome)
}
func (s *Service) capacity(ctx context.Context, tx *sql.Tx, add int) error {
	var count int
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN('pending','running')").Scan(&count); e != nil {
		return e
	}
	if count+add > s.cfg.JobsMaxPending {
		return huma.Error429TooManyRequests("task queue is full")
	}
	return nil
}
func insertJob(ctx context.Context, tx *sql.Tx, kind, typ string, id any, version string, delivery *int64) (int64, error) {
	now := time.Now()
	res, e := tx.ExecContext(ctx, "INSERT INTO jobs(kind,resource_type,resource_id,resource_version,available_ns,delivery_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)", kind, typ, id, version, now.UnixNano(), delivery, stamp(now), stamp(now))
	if e != nil {
		return 0, e
	}
	return res.LastInsertId()
}
func tableFor(kind string) string {
	switch kind {
	case "domain.check":
		return "domains"
	case "ssl.check":
		return "ssl_monitors"
	}
	return ""
}
func (s *Service) EnqueueChecks(ctx context.Context, kind string, ids []int64) ([]PublicJob, error) {
	table := tableFor(kind)
	if table == "" || len(ids) < 1 || len(ids) > 100 {
		return nil, huma.Error400BadRequest("invalid check batch")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	type target struct {
		id      int64
		version string
		job     int64
	}
	items := []target{}
	seen := map[int64]bool{}
	add := 0
	for _, id := range ids {
		if id < 1 || seen[id] {
			return nil, huma.Error400BadRequest("ids must be unique positive integers")
		}
		seen[id] = true
		t := target{id: id}
		if e = tx.QueryRowContext(ctx, "SELECT updated_at FROM "+table+" WHERE id=?", id).Scan(&t.version); e == sql.ErrNoRows {
			return nil, huma.Error404NotFound("check target not found")
		}
		if e != nil {
			return nil, e
		}
		if table == "domains" {
			state, err := s.domainManagement(ctx, tx, id, time.Now())
			if err != nil {
				return nil, err
			}
			if state == assetmanagement.Archived {
				return nil, huma.Error409Conflict("Restore management before checking an archived domain")
			}
		}
		e = tx.QueryRowContext(ctx, "SELECT id FROM jobs WHERE kind=? AND resource_id=? AND resource_version=? AND state IN('pending','running')", kind, id, t.version).Scan(&t.job)
		if e == sql.ErrNoRows {
			add++
		} else if e != nil {
			return nil, e
		}
		items = append(items, t)
	}
	if e = s.capacity(ctx, tx, add); e != nil {
		return nil, e
	}
	jobs := []PublicJob{}
	for _, t := range items {
		if t.job == 0 {
			t.job, e = insertJob(ctx, tx, kind, table, t.id, t.version, nil)
			if e != nil {
				return nil, e
			}
		}
		j, e := getJob(ctx, tx, t.job)
		if e != nil {
			return nil, e
		}
		jobs = append(jobs, j)
	}
	if e = event(ctx, tx, "check", "enqueue", table, nil, "Asset checks queued", "succeeded"); e != nil {
		return nil, e
	}
	return jobs, tx.Commit()
}
func (s *Service) Cancel(ctx context.Context, id int64) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	j, e := getJob(ctx, tx, id)
	if e != nil {
		return e
	}
	if j.State != "pending" && j.State != "running" {
		return huma.Error409Conflict("job has already finished")
	}
	code := "CANCELLED"
	if j.State == "running" && (j.Kind == "notification.test" || j.Kind == "notification.reminder") {
		code = "DELIVERY_UNCERTAIN"
	}
	if _, e = tx.ExecContext(ctx, "UPDATE jobs SET state='cancelled',lease_token=NULL,lease_until_ns=NULL,error_code=?,updated_at=? WHERE id=?", code, stamp(time.Now()), id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET state='cancelled',error_code=?,updated_at=? WHERE job_id=?", code, stamp(time.Now()), id); e != nil {
		return e
	}
	if e = event(ctx, tx, "task", "cancel", j.ResourceType, j.ResourceID, "Task cancelled", "cancelled"); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	s.mu.Lock()
	if cancel := s.active[id]; cancel != nil {
		cancel()
	}
	s.mu.Unlock()
	return nil
}

type claimed struct {
	observation *deliveryObservation
	PublicJob
	version, token string
	delivery       sql.NullInt64
}

func (s *Service) recover(ctx context.Context, all bool) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	clause := "lease_until_ns<?"
	args := []any{time.Now().UnixNano()}
	if all {
		clause = "1=1"
		args = nil
	}
	now := stamp(time.Now())
	if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET state='failed',error_code='DELIVERY_UNCERTAIN',updated_at=? WHERE job_id IN(SELECT id FROM jobs WHERE state='running' AND "+clause+" AND kind LIKE 'notification.%')", append([]any{now}, args...)...); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE jobs SET state='failed',lease_token=NULL,lease_until_ns=NULL,error_code='DELIVERY_UNCERTAIN',updated_at=? WHERE state='running' AND "+clause+" AND kind LIKE 'notification.%'", append([]any{now}, args...)...); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE jobs SET state=CASE WHEN attempt>=3 THEN 'failed' ELSE 'pending' END,available_ns=?,lease_token=NULL,lease_until_ns=NULL,error_code='LEASE_EXPIRED',updated_at=? WHERE state='running' AND "+clause, append([]any{time.Now().UnixNano(), now}, args...)...); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Service) claim(ctx context.Context) (claimed, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return claimed{}, e
	}
	defer tx.Rollback()
	var id int64
	if e = tx.QueryRowContext(ctx, "SELECT id FROM jobs WHERE state='pending' AND available_ns<=? ORDER BY available_ns,id LIMIT 1", time.Now().UnixNano()).Scan(&id); e != nil {
		return claimed{}, e
	}
	random := make([]byte, 24)
	if _, e = rand.Read(random); e != nil {
		return claimed{}, e
	}
	token := hex.EncodeToString(random)
	if _, e = tx.ExecContext(ctx, "UPDATE jobs SET state='running',attempt=attempt+1,lease_token=?,lease_until_ns=?,updated_at=? WHERE id=? AND state='pending'", token, time.Now().Add(leaseDuration).UnixNano(), stamp(time.Now()), id); e != nil {
		return claimed{}, e
	}
	j, e := getJob(ctx, tx, id)
	if e != nil {
		return claimed{}, e
	}
	c := claimed{PublicJob: j, token: token}
	if e = tx.QueryRowContext(ctx, "SELECT resource_version,delivery_id FROM jobs WHERE id=?", id).Scan(&c.version, &c.delivery); e != nil {
		return claimed{}, e
	}
	if c.delivery.Valid {
		if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET state='running',attempt=attempt+1,updated_at=? WHERE id=? AND job_id=?", stamp(time.Now()), c.delivery.Int64, id); e != nil {
			return claimed{}, e
		}
	}
	return c, tx.Commit()
}
func safeCode(e error) string {
	if e == nil {
		return ""
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, outbound.ErrCanceled) {
		return "CANCELLED"
	}
	if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, outbound.ErrTimeout) {
		return "NETWORK_TIMEOUT"
	}
	var networkError net.Error
	if errors.As(e, &networkError) && networkError.Timeout() {
		return "NETWORK_TIMEOUT"
	}
	if errors.Is(e, outbound.ErrRejected) {
		return "TARGET_REJECTED"
	}
	if errors.Is(e, outbound.ErrNetwork) {
		return "NETWORK_FAILED"
	}
	return "CHECK_FAILED"
}
func (s *Service) runOne(parent context.Context) (err error) {
	defer func() {
		if parent.Err() == nil && s.ctx.Err() == nil {
			s.observeStage("worker", err, time.Now())
		}
	}()
	if e := s.recover(parent, false); e != nil {
		return e
	}
	j, e := s.claim(parent)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	started := time.Now()
	defer func() { s.observeExecution(time.Since(started)) }()
	ctx, cancel := context.WithTimeout(parent, taskTimeout)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	s.mu.Lock()
	s.active[j.ID] = cancel
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.active, j.ID); s.mu.Unlock() }()
	// Cancellation can commit between claiming the lease and registering its
	// in-memory cancel function. Revalidate after registration, before dispatch.
	var state, token string
	var leaseUntil int64
	if e = s.db.QueryRowContext(ctx, "SELECT state,coalesce(lease_token,''),coalesce(lease_until_ns,0) FROM jobs WHERE id=?", j.ID).Scan(&state, &token, &leaseUntil); e != nil {
		return s.finish(j, DomainResult{}, SSLResult{}, e, false)
	}
	if state != "running" || token != j.token || leaseUntil < time.Now().UnixNano() {
		return nil
	}
	if e = ctx.Err(); e != nil {
		return s.finish(j, DomainResult{}, SSLResult{}, e, false)
	}
	var domain DomainResult
	var ssl SSLResult
	var workError error
	if table := tableFor(j.Kind); table != "" {
		var version, target, protocol, management string
		var port int
		if table == "domains" {
			e = s.db.QueryRowContext(ctx, "SELECT updated_at,name,"+assetmanagement.SQL("management_status", "expires_on", "?")+" FROM domains WHERE id=?", time.Now().In(s.loc).Format("2006-01-02"), j.ResourceID).Scan(&version, &target, &management)
		} else {
			e = s.db.QueryRowContext(ctx, "SELECT updated_at,host,port,protocol FROM ssl_monitors WHERE id=?", j.ResourceID).Scan(&version, &target, &port, &protocol)
		}
		if e != nil || version != j.version {
			return s.finish(j, DomainResult{}, SSLResult{}, errors.New("target changed"), true)
		}
		if table == "domains" {
			if management == assetmanagement.Archived {
				return s.finish(j, DomainResult{}, SSLResult{}, nil, true)
			}
			domain, workError = s.dep.domain(ctx, target)
		} else {
			ssl, workError = s.dep.ssl(ctx, target, port, protocol)
		}
	} else {
		workError = s.sendDelivery(ctx, &j)
	}
	if workError == nil && ctx.Err() != nil {
		workError = ctx.Err()
	}
	return s.finish(j, domain, ssl, workError, false)
}
func (s *Service) finish(j claimed, domain DomainResult, ssl SSLResult, workError error, obsolete bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = recordDeliveryObservation(ctx, tx, j.observation); e != nil {
		return e
	}
	var state, token string
	var until int64
	if e = tx.QueryRowContext(ctx, "SELECT state,coalesce(lease_token,''),coalesce(lease_until_ns,0) FROM jobs WHERE id=?", j.ID).Scan(&state, &token, &until); e != nil {
		return e
	}
	if state != "running" || token != j.token || until < time.Now().UnixNano() {
		return tx.Commit()
	}
	table := tableFor(j.Kind)
	if table != "" {
		var version string
		e = tx.QueryRowContext(ctx, "SELECT updated_at FROM "+table+" WHERE id=?", j.ResourceID).Scan(&version)
		if e == sql.ErrNoRows || version != j.version {
			obsolete = true
		} else if e != nil {
			return e
		}
	}
	now := time.Now()
	if table == "domains" && !obsolete {
		state, err := s.domainManagement(ctx, tx, j.ResourceID, now)
		if err != nil {
			return err
		}
		if state == assetmanagement.Archived {
			obsolete = true
		}
	}
	final, code := "succeeded", ""
	if obsolete {
		final = "cancelled"
		code = "TARGET_CHANGED"
	} else if workError != nil {
		final = "failed"
		code = safeCode(workError)
		if table == "" {
			code = "DELIVERY_FAILED"
			if safeCode(workError) == "NETWORK_TIMEOUT" || safeCode(workError) == "NETWORK_FAILED" || safeCode(workError) == "CANCELLED" {
				code = "DELIVERY_UNCERTAIN"
			}
		} else if j.Attempt < 3 && (code == "NETWORK_TIMEOUT" || code == "NETWORK_FAILED") {
			final = "pending"
		}
	}
	if table != "" && !obsolete {
		if workError == nil {
			if table == "domains" {
				_, e = tx.ExecContext(ctx, "UPDATE domains SET expires_on=CASE WHEN management_status='active' AND ? IS NOT NULL AND (expires_on IS NULL OR expires_on < ?) THEN ? ELSE expires_on END,expiry_source=CASE WHEN management_status='active' AND ? IS NOT NULL AND (expires_on IS NULL OR expires_on < ?) THEN 'detected' ELSE expiry_source END,detected_registered_on=?,detected_expires_on=?,last_checked_at=?,last_check_status='succeeded',last_check_error=NULL WHERE id=?", domain.ExpiresOn, domain.ExpiresOn, domain.ExpiresOn, domain.ExpiresOn, domain.ExpiresOn, domain.RegisteredOn, domain.ExpiresOn, stamp(now), j.ResourceID)
			} else {
				_, e = tx.ExecContext(ctx, "UPDATE ssl_monitors SET detected_not_before=?,detected_not_after=?,last_checked_at=?,last_check_status='succeeded',last_check_error=NULL WHERE id=?", ssl.NotBefore, ssl.NotAfter, stamp(now), j.ResourceID)
			}
		} else {
			_, e = tx.ExecContext(ctx, "UPDATE "+table+" SET last_checked_at=?,last_check_status='failed',last_check_error=? WHERE id=?", stamp(now), code, j.ResourceID)
		}
		if e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE jobs SET state=?,error_code=?,lease_token=NULL,lease_until_ns=NULL,available_ns=?,updated_at=? WHERE id=? AND state='running' AND lease_token=?", final, nullable(code), now.Add(time.Duration(j.Attempt*j.Attempt)*2*time.Second).UnixNano(), stamp(now), j.ID, j.token); e != nil {
		return e
	}
	if j.delivery.Valid {
		if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET state=?,error_code=?,updated_at=? WHERE id=? AND job_id=?", final, nullable(code), stamp(now), j.delivery.Int64, j.ID); e != nil {
			return e
		}
	}
	if e = event(ctx, tx, "task", j.Kind, j.ResourceType, j.ResourceID, fmt.Sprintf("Task %d %s", j.ID, final), final); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	s.mu.Lock()
	if s.outcomes == nil {
		s.outcomes = map[string]uint64{}
	}
	s.outcomes[final]++
	previous := s.lastProgress
	if previous.IsZero() {
		previous = s.startedAt
	}
	if available, e := time.Parse(time.RFC3339Nano, j.AvailableAt); e == nil && now.Sub(available) > workerStaleAfter && now.Sub(previous) > workerStaleAfter {
		s.workerObservation.Recovered = now
	}
	s.lastProgress = now
	s.mu.Unlock()
	return nil
}
func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}
func (s *Service) sendDelivery(ctx context.Context, j *claimed) error {
	var enabled bool
	var server, encrypted, title, body string
	var revision int64
	if e := s.db.QueryRowContext(ctx, "SELECT enabled,bark_server,encrypted_key,revision FROM notification_config WHERE id=1").Scan(&enabled, &server, &encrypted, &revision); e != nil {
		return e
	}
	if !enabled || encrypted == "" {
		return errors.New("notification not configured")
	}
	if e := s.db.QueryRowContext(ctx, "SELECT title,body FROM notification_deliveries WHERE id=? AND job_id=?", j.delivery.Int64, j.ID).Scan(&title, &body); e != nil {
		return e
	}
	if j.Kind == "notification.reminder" {
		valid, e := s.reminderStillValid(ctx, j.ResourceType, j.ResourceID, j.version)
		if e != nil {
			return e
		}
		if !valid {
			return errors.New("reminder target changed")
		}
	}
	key, e := s.decrypt(encrypted)
	if e != nil {
		j.observation = &deliveryObservation{revision: revision, at: time.Now()}
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	e = s.dep.send(ctx, server, key, title, body)
	if e == nil || (!errors.Is(e, context.Canceled) && !errors.Is(e, outbound.ErrCanceled)) {
		j.observation = &deliveryObservation{revision: revision, at: time.Now(), success: e == nil}
	}
	return e
}
func (s *Service) Start(parent context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if e := s.recover(parent, true); e != nil {
		return e
	}
	s.mu.Lock()
	s.running = true
	s.startedAt = time.Now()
	s.mu.Unlock()
	context.AfterFunc(parent, s.cancel)
	for n := 0; n < s.cfg.JobsWorkers; n++ {
		s.wg.Add(1)
		go func(slot int) {
			defer s.wg.Done()
			ticker := time.NewTicker(workerInterval)
			defer ticker.Stop()
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-ticker.C:
					e := s.runOne(s.ctx)
					if s.ctx.Err() == nil {
						s.observeWorker(slot, e, time.Now())
					}
				}
			}
		}(n)
	}
	s.wg.Add(1)
	go s.schedule()
	return nil
}
func (s *Service) Close() {
	s.once.Do(func() {
		s.cancel()
		s.wg.Wait()
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		s.detector.Close()
	})
}
