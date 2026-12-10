package automation

import (
	"context"
	"database/sql"
	"time"
)

const (
	schedulerInterval   = 30 * time.Second
	workerInterval      = 250 * time.Millisecond
	taskTimeout         = 40 * time.Second
	finishTimeout       = 5 * time.Second
	leaseDuration       = taskTimeout + finishTimeout
	schedulerStaleAfter = 3 * schedulerInterval
	workerStaleAfter    = 2 * (taskTimeout + finishTimeout + workerInterval)
)

type stageObservation struct{ LastAttempt, LastSuccess, LastError, FailureSince, Recovered time.Time }
type ComponentStatus struct {
	Code          string  `json:"code"`
	State         string  `json:"state"`
	Title         string  `json:"title"`
	Message       string  `json:"message"`
	Since         *string `json:"since"`
	LastSuccessAt *string `json:"last_success_at"`
	LastErrorAt   *string `json:"last_error_at"`
	RecoveredAt   *string `json:"recovered_at"`
	Action        string  `json:"action"`
}
type SystemStatus struct {
	State           string            `json:"state"`
	Timestamp       string            `json:"timestamp"`
	ValidForSeconds int               `json:"valid_for_seconds"`
	Components      []ComponentStatus `json:"components"`
	NextCheckAt     *string           `json:"next_check_at"`
	NextReminderAt  *string           `json:"next_reminder_at"`
}

func statusTime(at time.Time) *string {
	if at.IsZero() {
		return nil
	}
	v := stamp(at)
	return &v
}
func timeFromNS(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}
func stageStatus(code, title string, o stageObservation, running bool, started, now time.Time, budget time.Duration) ComponentStatus {
	c := ComponentStatus{Code: code, Title: title, State: "healthy", Action: "activity?tab=jobs", LastSuccessAt: statusTime(o.LastSuccess), LastErrorAt: statusTime(o.LastError), RecoveredAt: statusTime(o.Recovered)}
	switch {
	case !running:
		c.State = "warning"
		c.Message = "自动任务尚未运行，检测和提醒可能无法执行。"
	case !o.FailureSince.IsZero():
		c.State = "warning"
		c.Since = statusTime(o.FailureSince)
		c.Message = "最近一次内部操作失败，正在等待下一次成功确认。"
	case o.LastSuccess.IsZero() && now.Sub(started) <= budget:
		c.State = "unknown"
		c.Message = "服务刚启动，正在等待首次成功运行确认。"
	case o.LastSuccess.IsZero() || now.Sub(o.LastSuccess) > budget:
		c.State = "warning"
		since := o.LastSuccess
		if since.IsZero() {
			since = started
		}
		c.Since = statusTime(since.Add(budget))
		c.Message = "超过允许时间未获得成功运行确认，检测和提醒可能延迟。"
	default:
		c.Message = "最近运行周期已成功完成。"
	}
	return c
}
func (s *Service) SystemStatus(ctx context.Context) (SystemStatus, error) {
	d, e := s.diagnosticsAt(ctx, time.Now())
	if e != nil {
		return SystemStatus{}, e
	}
	return d["status"].(SystemStatus), nil
}

// Both endpoints use this collector, with a single database snapshot and rule set.
func (s *Service) diagnosticsAt(ctx context.Context, now time.Time) (map[string]any, error) {
	s.mu.Lock()
	running, started, next := s.running, s.startedAt, s.nextCheck
	scheduler, worker, progress := s.schedulerObservation, s.workerObservation, s.lastProgress
	workerObservations := append([]stageObservation(nil), s.workerObservations...)
	workerErrors, schedulerErrors, lastError := s.workerErrors, s.schedulerErrors, s.lastRuntimeError
	attempts, totalMS, maxMS := s.executionAttempts, s.executionTotalMS, s.executionMaxMS
	outcomes := map[string]uint64{"succeeded": 0, "failed": 0, "cancelled": 0, "pending": 0}
	for k, v := range s.outcomes {
		outcomes[k] = v
	}
	s.mu.Unlock()
	out := map[string]any{"running": running, "workers": s.cfg.JobsWorkers, "capacity": s.cfg.JobsMaxPending, "pending": 0, "active": 0, "ready": 0, "retry_waiting": 0, "oldest_wait_seconds": float64(0), "oldest_ready_seconds": float64(0), "worker_errors": workerErrors, "scheduler_errors": schedulerErrors, "last_error_at": lastError, "last_progress_at": statusTime(progress)}
	meanMS := float64(0)
	if attempts > 0 {
		meanMS = totalMS / float64(attempts)
	}
	out["execution_attempts"], out["mean_attempt_ms"], out["max_attempt_ms"], out["outcomes"] = attempts, meanMS, maxMS, outcomes
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, "SELECT state,count(*),min(created_at),sum(CASE WHEN available_ns<=? THEN 1 ELSE 0 END),min(CASE WHEN available_ns<=? THEN available_ns END) FROM jobs WHERE state IN('pending','running') GROUP BY state", now.UnixNano(), now.UnixNano())
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var state, oldest string
		var n, ready int
		var available sql.NullInt64
		if e = rows.Scan(&state, &n, &oldest, &ready, &available); e != nil {
			rows.Close()
			return nil, e
		}
		if state == "pending" {
			out["pending"], out["ready"], out["retry_waiting"] = n, ready, n-ready
			if at, e := time.Parse(time.RFC3339Nano, oldest); e == nil {
				out["oldest_wait_seconds"] = max(0, now.Sub(at).Seconds())
			}
			if available.Valid {
				out["oldest_ready_seconds"] = max(0, now.Sub(time.Unix(0, available.Int64)).Seconds())
			}
		} else {
			out["active"] = n
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	var enabled bool
	var key, clock string
	var deliveryState sql.NullString
	var deliveryNS, successNS, failureNS, sinceNS, recoveredNS int64
	e = tx.QueryRowContext(ctx, "SELECT n.enabled,n.encrypted_key,n.last_delivery_state,n.last_delivery_ns,n.last_success_ns,n.last_failure_ns,n.failure_since_ns,n.recovered_ns,p.reminder_time FROM notification_config n CROSS JOIN preferences p WHERE n.id=1 AND p.id=1").Scan(&enabled, &key, &deliveryState, &deliveryNS, &successNS, &failureNS, &sinceNS, &recoveredNS, &clock)
	if e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	schedule := stageStatus("scheduler", "自动调度", scheduler, running, started, now, schedulerStaleAfter)
	execution := stageStatus("worker", "任务执行", worker, running, started, now, workerStaleAfter)
	unresponsive := 0
	for _, o := range workerObservations {
		c := stageStatus("worker", "任务执行", o, running, started, now, workerStaleAfter)
		if c.State == "warning" {
			unresponsive++
			execution.State = "warning"
			execution.Message = "有执行器未正常完成操作，自动检测或提醒可能延迟。"
			if c.Since != nil && (execution.Since == nil || *c.Since < *execution.Since) {
				execution.Since = c.Since
			}
		} else if c.State == "unknown" && execution.State == "healthy" {
			execution.State = "unknown"
			execution.Message = "正在等待所有执行器的首次成功确认。"
		}
	}
	if execution.State == "healthy" {
		execution.Message = "任务执行器正常；排队和重试等待按计划推进。"
		last := progress
		if last.IsZero() {
			last = started
		}
		if out["ready"].(int) > 0 && out["active"].(int) == 0 && out["oldest_ready_seconds"].(float64) > workerStaleAfter.Seconds() && now.Sub(last) > workerStaleAfter {
			execution.State = "warning"
			execution.Message = "已有可执行任务持续未推进，自动检测或提醒可能延迟。"
			execution.Since = statusTime(last.Add(workerStaleAfter))
		}
	}
	notification := ComponentStatus{Code: "bark", Title: "Bark 通知", State: "healthy", Action: "settings?section=notifications", LastSuccessAt: statusTime(timeFromNS(successNS)), LastErrorAt: statusTime(timeFromNS(failureNS)), RecoveredAt: statusTime(timeFromNS(recoveredNS))}
	switch {
	case !enabled:
		notification.State = "disabled"
		notification.Message = "通知渠道未启用，不会发送到期提醒。"
	case key == "":
		notification.State = "warning"
		notification.Message = "Bark 已启用但设备 Key 未配置，无法发送提醒。"
	case !deliveryState.Valid:
		notification.State = "unknown"
		notification.Message = "当前配置尚无发送结果，请在设置中发送测试通知。"
	case deliveryState.String == "failed":
		notification.State = "warning"
		notification.Message = "最近一次 Bark 发送未获成功确认，请检查配置与通知记录。"
		notification.Since = statusTime(timeFromNS(sinceNS))
	default:
		notification.Message = "最近一次发送已被 Bark 服务接受；不代表设备已阅读。"
	}
	status := SystemStatus{State: "healthy", Timestamp: stamp(now), ValidForSeconds: 90, Components: []ComponentStatus{schedule, execution, notification}}
	if running {
		status.NextCheckAt = statusTime(next)
		status.NextReminderAt = statusTime(nextReminder(now, s.loc, clock))
	}
	for _, c := range status.Components {
		if c.State == "warning" {
			status.State = "warning"
			break
		}
		if c.State == "unknown" {
			status.State = "unknown"
		}
	}
	out["status"] = status
	out["scheduler"] = map[string]any{"last_attempt_at": statusTime(scheduler.LastAttempt), "stale_after_seconds": schedulerStaleAfter.Seconds()}
	out["worker"] = map[string]any{"last_attempt_at": statusTime(worker.LastAttempt), "stale_after_seconds": workerStaleAfter.Seconds(), "unresponsive_workers": unresponsive}
	var result any
	if deliveryState.Valid {
		result = deliveryState.String
	}
	out["notification"] = map[string]any{"enabled": enabled, "configured": key != "", "last_attempt_at": statusTime(timeFromNS(deliveryNS)), "last_result": result}
	return out, nil
}

type deliveryObservation struct {
	revision int64
	at       time.Time
	success  bool
}

func recordDeliveryObservation(ctx context.Context, tx *sql.Tx, o *deliveryObservation) error {
	if o == nil {
		return nil
	}
	state := "failed"
	if o.success {
		state = "succeeded"
	}
	ns := o.at.UnixNano()
	_, e := tx.ExecContext(ctx, `UPDATE notification_config SET last_delivery_ns=?,last_delivery_state=?,
 last_success_ns=CASE WHEN ?='succeeded' THEN ? ELSE last_success_ns END,
 last_failure_ns=CASE WHEN ?='failed' THEN ? ELSE last_failure_ns END,
 failure_since_ns=CASE WHEN ?='succeeded' THEN 0 WHEN last_delivery_state='failed' THEN failure_since_ns ELSE ? END,
 recovered_ns=CASE WHEN ?='succeeded' AND last_delivery_state='failed' THEN ? ELSE recovered_ns END
 WHERE id=1 AND revision=? AND last_delivery_ns<=?`, ns, state, state, ns, state, ns, state, ns, state, ns, o.revision, ns)
	return e
}
