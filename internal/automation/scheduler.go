package automation

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"strings"
	"time"
)

type reminder struct {
	typ                    string
	id                     int64
	name, provider, expiry string
	days                   int
}

func reminderRows(ctx context.Context, tx *sql.Tx, now time.Time, loc *time.Location) ([]reminder, error) {
	var days int
	if e := tx.QueryRowContext(ctx, "SELECT default_remind_days FROM preferences WHERE id=1").Scan(&days); e != nil {
		return nil, e
	}
	items := []reminder{}
	for _, table := range []string{"domains", "ssl_monitors", "servers"} {
		name, expiry, provider := "name", "expires_on", "provider"
		if table == "ssl_monitors" {
			name = "CASE WHEN alias='' THEN host ELSE alias END"
			expiry = "CASE WHEN expiry_mode='manual' THEN not_after ELSE detected_not_after END"
			provider = "''"
		}
		eligible := ""
		args := []any{days}
		if table != "ssl_monitors" {
			eligible = " AND " + assetmanagement.SQL("management_status", "expires_on", "?") + "='active'"
			args = append(args, stamp(now))
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,"+name+","+provider+","+expiry+",coalesce(remind_days,?) FROM "+table+" WHERE reminder_enabled=1"+eligible, args...)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var r reminder
			var date sql.NullString
			r.typ = table
			if e = rows.Scan(&r.id, &r.name, &r.provider, &date, &r.days); e != nil {
				rows.Close()
				return nil, e
			}
			if !date.Valid {
				continue
			}
			r.expiry = date.String
			if remaining, ok := remainingDays(r.expiry, now, loc); ok && remaining <= r.days {
				items = append(items, r)
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
	}
	return items, nil
}
func remainingDays(date string, now time.Time, loc *time.Location) (int, bool) {
	var expiry time.Time
	var e error
	expiry, e = time.Parse(time.RFC3339Nano, date)
	expiry = expiry.In(loc)
	if e != nil {
		return 0, false
	}
	a := time.Date(expiry.Year(), expiry.Month(), expiry.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, time.UTC)
	return int(a.Sub(b) / (24 * time.Hour)), true
}
func (s *Service) queueReminders(ctx context.Context, now time.Time) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var enabled bool
	var key string
	if e = tx.QueryRowContext(ctx, "SELECT enabled,encrypted_key FROM notification_config WHERE id=1").Scan(&enabled, &key); e != nil {
		return e
	}
	if !enabled || key == "" {
		return nil
	}
	items, e := reminderRows(ctx, tx, now, s.loc)
	if e != nil {
		return e
	}
	var pending int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN('pending','running')").Scan(&pending); e != nil {
		return e
	}
	day := now.In(s.loc).Format("2006-01-02")
	for _, r := range items {
		if pending >= s.cfg.JobsMaxPending {
			break
		}
		var exists int
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM notification_deliveries WHERE resource_type=? AND resource_id=? AND expiry_version=? AND business_day=?", r.typ, r.id, r.expiry, day).Scan(&exists); e != nil {
			return e
		}
		if exists > 0 {
			continue
		}
		remaining, _ := remainingDays(r.expiry, now, s.loc)
		label := map[string]string{"domains": "域名", "ssl_monitors": "SSL 证书", "servers": "服务器"}[r.typ]
		name := r.name
		if provider := strings.TrimSpace(r.provider); provider != "" {
			name = provider + "-" + name
		}
		expiry := r.expiry
		date, e := time.Parse(time.RFC3339Nano, r.expiry)
		if e != nil {
			return e
		}
		expiry = date.In(s.loc).Format("2006-01-02 15:04:05")
		body := fmt.Sprintf("%s：%s\n到期：%s\n剩余：%d 天", label, name, expiry, remaining)
		res, e := tx.ExecContext(ctx, "INSERT INTO notification_deliveries(resource_type,resource_id,expiry_version,business_day,title,body,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)", r.typ, r.id, r.expiry, day, "资产到期提醒", body, stamp(now), stamp(now))
		if e != nil {
			return e
		}
		delivery, _ := res.LastInsertId()
		job, e := insertJob(ctx, tx, "notification.reminder", r.typ, r.id, r.expiry, &delivery)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET job_id=? WHERE id=?", job, delivery); e != nil {
			return e
		}
		pending++
	}
	return tx.Commit()
}
func (s *Service) reminderStillValid(ctx context.Context, typ string, id *int64, expiry string) (bool, error) {
	if id == nil || *id < 1 || (typ != "domains" && typ != "ssl_monitors" && typ != "servers") {
		return false, nil
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	at := time.Now()
	name, date := "name", "expires_on"
	eligible := ""
	args := []any{*id}
	if typ == "ssl_monitors" {
		name = "CASE WHEN alias='' THEN host ELSE alias END"
		date = "CASE WHEN expiry_mode='manual' THEN not_after ELSE detected_not_after END"
	} else {
		eligible = " AND " + assetmanagement.SQL("management_status", "expires_on", "?") + "='active'"
		args = append(args, stamp(at))
	}
	var r reminder
	var current sql.NullString
	e = tx.QueryRowContext(ctx, "SELECT id,"+name+","+date+",coalesce(remind_days,(SELECT default_remind_days FROM preferences WHERE id=1)) FROM "+typ+" WHERE id=? AND reminder_enabled=1"+eligible, args...).Scan(&r.id, &r.name, &current, &r.days)
	if e == sql.ErrNoRows {
		return false, tx.Commit()
	}
	if e != nil {
		return false, e
	}
	remaining, known := remainingDays(current.String, at, s.loc)
	return current.Valid && current.String == expiry && known && remaining <= r.days, tx.Commit()
}
func nextReminder(now time.Time, loc *time.Location, clock string) time.Time {
	var h, m int
	fmt.Sscanf(clock, "%d:%d", &h, &m)
	n := now.In(loc)
	at := time.Date(n.Year(), n.Month(), n.Day(), h, m, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at
}
func (s *Service) schedule() {
	defer s.wg.Done()
	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			_ = s.scheduleOnce(s.ctx, now)
		}
	}
}
func (s *Service) scheduleOnce(ctx context.Context, now time.Time) (err error) {
	defer func() {
		if ctx.Err() == nil {
			s.observeStage("scheduler", err, time.Now())
		}
	}()
	var interval int
	var clock string
	if err = s.db.QueryRowContext(ctx, "SELECT check_interval_hours,reminder_time FROM preferences WHERE id=1").Scan(&interval, &clock); err != nil {
		return err
	}
	s.mu.Lock()
	due := !now.Before(s.nextCheck)
	s.mu.Unlock()
	if due {
		err = s.queuePeriodic(ctx, now, interval)
		s.mu.Lock()
		s.nextCheck = now.Add(time.Minute)
		s.mu.Unlock()
	}
	if now.In(s.loc).Format("15:04") >= clock {
		if e := s.queueReminders(ctx, now); e != nil {
			err = e
		} else if _, e = s.db.ExecContext(ctx, "UPDATE notification_config SET last_reminder_day=? WHERE id=1", now.In(s.loc).Format("2006-01-02")); e != nil {
			err = e
		}
	}
	return err
}
func (s *Service) queuePeriodic(ctx context.Context, now time.Time, hours int) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var pending int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN('pending','running')").Scan(&pending); e != nil {
		return e
	}
	free := s.cfg.JobsMaxPending - pending
	if free <= 0 {
		return nil
	}
	type target struct {
		id      int64
		version string
	}
	kinds := []string{"domain.check", "ssl.check"}
	candidates := make([][]target, 2)
	for i, kind := range kinds {
		table := tableFor(kind)
		args := []any{stamp(now.Add(-time.Duration(hours) * time.Hour)), kind}
		eligible := ""
		if table == "domains" {
			eligible = " AND " + assetmanagement.SQL("a.management_status", "a.expires_on", "?") + "!='archived'"
			args = append(args, stamp(now))
		}
		args = append(args, min(100, free))
		q := "SELECT a.id,a.updated_at,a.last_checked_at FROM " + table + " a WHERE a.auto_check=1 AND (a.last_checked_at IS NULL OR julianday(a.last_checked_at) IS NULL OR julianday(a.last_checked_at)<=julianday(?)) AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.kind=? AND j.resource_id=a.id AND j.resource_version=a.updated_at AND j.state IN('pending','running'))" + eligible + " ORDER BY coalesce(a.last_checked_at,''),a.id LIMIT ?"
		rows, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t target
			var checked sql.NullString
			if err = rows.Scan(&t.id, &t.version, &checked); err != nil {
				rows.Close()
				return err
			}
			at, parseErr := time.Parse(time.RFC3339Nano, checked.String)
			if !checked.Valid || parseErr != nil || !at.Add(time.Duration(hours)*time.Hour).After(now) {
				candidates[i] = append(candidates[i], t)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	turn := s.periodicTurn
	s.periodicTurn = (s.periodicTurn + 1) % len(kinds)
	s.mu.Unlock()
	queued := make([]int, 2)
	for free > 0 && (len(candidates[0]) > 0 || len(candidates[1]) > 0) {
		for step := 0; step < len(kinds) && free > 0; step++ {
			i := (turn + step) % len(kinds)
			if len(candidates[i]) == 0 {
				continue
			}
			t := candidates[i][0]
			candidates[i] = candidates[i][1:]
			if _, e = insertJob(ctx, tx, kinds[i], tableFor(kinds[i]), t.id, t.version, nil); e != nil {
				return e
			}
			queued[i]++
			free--
		}
	}
	for i, n := range queued {
		if n > 0 {
			if e = event(ctx, tx, "check", "enqueue", tableFor(kinds[i]), nil, "Asset checks queued", "succeeded"); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func (s *Service) AutomationSettings(ctx context.Context) (map[string]any, error) {
	var clock string
	if e := s.db.QueryRowContext(ctx, "SELECT reminder_time FROM preferences WHERE id=1").Scan(&clock); e != nil {
		return nil, e
	}
	s.mu.Lock()
	running, next := s.running, s.nextCheck
	s.mu.Unlock()
	out := map[string]any{"running": running, "next_check_at": nil, "next_reminder_at": nil}
	if running {
		out["next_check_at"] = stamp(next)
		out["next_reminder_at"] = stamp(nextReminder(time.Now(), s.loc, strings.TrimSpace(clock)))
	}
	return out, nil
}
