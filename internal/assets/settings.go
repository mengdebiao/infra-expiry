package assets

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"sort"
	"time"
)

func (s *Service) Preferences(ctx context.Context) (map[string]any, error) {
	var days, interval int64
	var reminderTime string
	e := s.db.QueryRowContext(ctx, "SELECT default_remind_days,check_interval_hours,reminder_time FROM preferences WHERE id=1").Scan(&days, &interval, &reminderTime)
	if e != nil {
		return nil, internal()
	}
	return map[string]any{"default_remind_days": days, "check_interval_hours": interval, "reminder_time": reminderTime, "timezone": s.loc.String()}, nil
}
func (s *Service) SetPreferences(ctx context.Context, input map[string]any) (map[string]any, error) {
	if len(input) == 0 {
		return nil, bad("At least one preference is required")
	}
	sets := []string{}
	args := []any{}
	keys := []string{}
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		x := input[k]
		switch k {
		case "default_remind_days", "check_interval_hours":
			n, ok := number(x)
			min, max := int64(0), int64(3650)
			if k == "check_interval_hours" {
				min, max = 1, 720
			}
			if !ok || n < min || n > max {
				return nil, bad("Invalid preference value")
			}
			x = n
		case "reminder_time":
			v, ok := text(x)
			t, e := time.Parse("15:04", v)
			if !ok || e != nil || t.Format("15:04") != v {
				return nil, bad("reminder_time must be HH:MM")
			}
		default:
			return nil, bad("Unknown preference field: " + k)
		}
		sets = append(sets, k+"=?")
		args = append(args, x)
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "UPDATE preferences SET "+join(sets)+" WHERE id=1", args...); e != nil {
		return nil, internal()
	}
	if e = audit.Write(ctx, tx, "settings", "update", "preferences", 1, "Preferences updated", "succeeded"); e != nil {
		return nil, internal()
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return s.Preferences(ctx)
}
func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}
func (s *Service) Dashboard(ctx context.Context) (map[string]any, error) {
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	at := time.Now()
	out := map[string]any{"attention": []map[string]any{}, "checks_failed": int64(0), "notifications_failed": int64(0)}
	attention := []map[string]any{}
	failed := int64(0)
	for _, table := range []string{"domains", "ssl_monitors", "servers"} {
		eligible := "1=1"
		if managedTable(table) {
			eligible = "_management_status!='archived'"
		}
		counts := map[string]int64{"total": 0, "unknown": 0, "normal": 0, "expiring": 0, "due_today": 0, "expired": 0}
		rows, e := tx.QueryContext(ctx, s.expiryCTE(table)+"SELECT _status,count(*) FROM filtered WHERE "+eligible+" GROUP BY _status", s.expiryArgsAt(table, at)...)
		if e != nil {
			return nil, internal()
		}
		for rows.Next() {
			var status string
			var n int64
			if e = rows.Scan(&status, &n); e != nil {
				rows.Close()
				return nil, internal()
			}
			counts[status] = n
			counts["total"] += n
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, internal()
		}
		out[table] = counts
		name := "name"
		if table == "ssl_monitors" {
			name = "CASE WHEN alias='' THEN host ELSE alias END"
		}
		expirySort := "_expiry"
		if table == "ssl_monitors" {
			expirySort = "_sort_expiry"
		}
		rows, e = tx.QueryContext(ctx, s.expiryCTE(table)+"SELECT id,"+name+",_expiry,_remaining,_status FROM filtered WHERE "+eligible+" AND _status!='normal' ORDER BY CASE _status WHEN 'expired' THEN 0 WHEN 'due_today' THEN 1 WHEN 'expiring' THEN 2 ELSE 3 END,_remaining,"+expirySort+",id LIMIT 12", s.expiryArgsAt(table, at)...)
		if e != nil {
			return nil, internal()
		}
		for rows.Next() {
			var id int64
			var name, status string
			var expiry, remaining any
			if e = rows.Scan(&id, &name, &expiry, &remaining, &status); e != nil {
				rows.Close()
				return nil, internal()
			}
			attention = append(attention, map[string]any{"resource_type": resourceType(table), "id": id, "name": name, "status": status, "effective_expiry": expiry, "remaining_days": remaining})
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, internal()
		}
		if table != "servers" {
			var n int64
			if e = tx.QueryRowContext(ctx, s.expiryCTE(table)+"SELECT count(*) FROM filtered WHERE "+eligible+" AND last_check_status='failed'", s.expiryArgsAt(table, at)...).Scan(&n); e != nil {
				return nil, internal()
			}
			failed += n
		}
	}
	rank := map[string]int{"expired": 0, "due_today": 1, "expiring": 2, "unknown": 3}
	sort.SliceStable(attention, func(i, j int) bool {
		a, b := attention[i], attention[j]
		ra, rb := rank[a["status"].(string)], rank[b["status"].(string)]
		if ra != rb {
			return ra < rb
		}
		x, _ := number(a["remaining_days"])
		y, _ := number(b["remaining_days"])
		if x != y {
			return x < y
		}
		if a["resource_type"] == "ssl_monitor" && b["resource_type"] == "ssl_monitor" {
			av, aok := a["effective_expiry"].(string)
			bv, bok := b["effective_expiry"].(string)
			if aok && bok {
				at, _ := time.Parse(time.RFC3339Nano, av)
				bt, _ := time.Parse(time.RFC3339Nano, bv)
				if !at.Equal(bt) {
					return at.Before(bt)
				}
			}
		}
		return fmt.Sprint(a["resource_type"], a["id"]) < fmt.Sprint(b["resource_type"], b["id"])
	})
	if len(attention) > 12 {
		attention = attention[:12]
	}
	out["attention"] = attention
	out["checks_failed"] = failed
	var n int64
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM notification_deliveries WHERE state='failed'").Scan(&n); e != nil {
		return nil, internal()
	}
	out["notifications_failed"] = n
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return out, nil
}
