package assets

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"net/url"
	"strconv"
	"strings"
)

type List struct {
	List  []map[string]any `json:"list"`
	Total int64            `json:"total"`
	Page  int              `json:"page"`
	Size  int              `json:"size"`
}
type listOptions struct {
	page, size                                                                           int
	keyword, group, status, provider, region, sort, order, category, outcome, management string
}

func options(q url.Values, table string) (listOptions, error) {
	o := listOptions{page: 1, size: 20, sort: "id", order: "desc"}
	if managedTable(table) {
		o.management = "current"
	}
	for key, values := range q {
		if len(values) != 1 {
			return o, bad("Repeated query field")
		}
		v := values[0]
		switch key {
		case "page", "size":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || (key == "size" && n > 100) || (key == "page" && n > 1000000) {
				return o, bad("Invalid pagination")
			}
			if key == "page" {
				o.page = n
			} else {
				o.size = n
			}
		case "keyword":
			if len(v) > 200 {
				return o, bad("Keyword too long")
			}
			o.keyword = v
		case "group_id":
			n, e := strconv.ParseInt(v, 10, 64)
			if e != nil || n < 1 || table == "groups" || table == "events" || (table == "server_renewals" || table == "domain_renewals") {
				return o, bad("Invalid group filter")
			}
			o.group = v
		case "status":
			if table == "groups" || table == "events" || (table == "server_renewals" || table == "domain_renewals") || !choice(v, "unknown", "normal", "expiring", "due_today", "expired") {
				return o, bad("Invalid status filter")
			}
			o.status = v
		case "management_status":
			if !managedTable(table) || !choice(v, "current", "active", "retiring", "archived", "all") {
				return o, bad("Invalid management_status filter")
			}
			o.management = v
		case "provider", "region":
			if (key == "provider" && !managedTable(table)) || (key == "region" && table != "servers") {
				return o, bad("Invalid server filter")
			}
			if key == "provider" {
				o.provider = v
			} else {
				o.region = v
			}
		case "category", "outcome":
			if table != "events" {
				return o, bad("Invalid event filter")
			}
			if key == "category" {
				o.category = v
			} else {
				o.outcome = v
			}
		case "sort":
			if !choice(v, "id", "name", "created_at", "updated_at", "expires_on", "effective_expires_on", "effective_not_after", "remaining_days", "status", "provider", "region", "host") {
				return o, bad("Invalid sort")
			}
			o.sort = v
		case "order":
			if v != "asc" && v != "desc" {
				return o, bad("Invalid order")
			}
			o.order = v
		default:
			return o, bad("Unknown query field: " + key)
		}
	}
	return o, nil
}
func (s *Service) expiryCTE(table string) string {
	expiry := "expires_on"
	if table == "ssl_monitors" {
		expiry = "CASE WHEN expiry_mode='automatic' THEN detected_not_after ELSE not_after END"
	}
	if table == "ssl_monitors" {
		return "WITH dates AS(SELECT *," + expiry + " AS _expiry,COALESCE(remind_days,(SELECT default_remind_days FROM preferences WHERE id=1)) AS _days FROM ssl_monitors),remaining AS(SELECT *,CAST(julianday(infra_expiry_civil_date(_expiry,?))-julianday(?) AS INTEGER) AS _remaining,infra_expiry_instant_expired(_expiry,?) AS _expired,infra_expiry_instant_order(_expiry) AS _sort_expiry FROM dates),filtered AS(SELECT *,CASE WHEN _expiry IS NULL THEN 'unknown' WHEN _expired=1 THEN 'expired' WHEN _remaining=0 THEN 'due_today' WHEN _remaining<=_days THEN 'expiring' ELSE 'normal' END AS _status FROM remaining) "
	}
	return "WITH dates AS(SELECT *," + assetmanagement.SQL("management_status", "expires_on", "?") + " AS _management_status," + expiry + " AS _expiry,COALESCE(remind_days,(SELECT default_remind_days FROM preferences WHERE id=1)) AS _days FROM " + table + "),remaining AS(SELECT *,CAST(julianday(infra_expiry_civil_date(_expiry,?))-julianday(?) AS INTEGER) AS _remaining,infra_expiry_instant_expired(_expiry,?) AS _expired FROM dates),filtered AS(SELECT *,CASE WHEN _expiry IS NULL THEN 'unknown' WHEN _expired=1 THEN 'expired' WHEN _remaining=0 THEN 'due_today' WHEN _remaining<=_days THEN 'expiring' ELSE 'normal' END AS _status FROM remaining) "
}
func (s *Service) list(ctx context.Context, table string, o listOptions, serverID int64) (List, error) {
	result := List{List: []map[string]any{}, Page: o.page, Size: o.size}
	source := table
	prefix := ""
	args := []any{}
	if table == "domains" || table == "ssl_monitors" || table == "servers" {
		prefix = s.expiryCTE(table)
		source = "filtered"
		args = append(args, s.expiryArgs(table)...)
	}
	where := []string{"1=1"}
	if managedTable(table) {
		if o.management == "" || o.management == "current" {
			where = append(where, "_management_status!='archived'")
		} else if o.management != "all" {
			where = append(where, "_management_status=?")
			args = append(args, o.management)
		}
	}
	if o.keyword != "" {
		columns := []string{"name", "notes"}
		if table == "ssl_monitors" {
			columns = []string{"host", "alias"}
		} else if table == "events" {
			columns = []string{"message", "action"}
		} else if table == "server_renewals" || table == "domain_renewals" {
			columns = []string{"currency"}
		}
		parts := []string{}
		for _, c := range columns {
			parts = append(parts, c+" LIKE ? ESCAPE '\\'")
			term := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(o.keyword)
			args = append(args, "%"+term+"%")
		}
		where = append(where, "("+strings.Join(parts, " OR ")+")")
	}
	for _, f := range []struct{ column, value string }{{"group_id", o.group}, {"_status", o.status}, {"provider", o.provider}, {"region", o.region}, {"category", o.category}, {"outcome", o.outcome}} {
		if f.value != "" {
			where = append(where, f.column+"=?")
			args = append(args, f.value)
		}
	}
	if serverID > 0 {
		fk := "server_id"
		if table == "domain_renewals" {
			fk = "domain_id"
		}
		where = append(where, fk+"=?")
		args = append(args, serverID)
	}
	sortColumn := o.sort
	if sortColumn == "effective_expires_on" || sortColumn == "effective_not_after" {
		sortColumn = "_expiry"
	} else if sortColumn == "remaining_days" {
		sortColumn = "_remaining"
	} else if sortColumn == "status" {
		sortColumn = "_status"
	}
	if table == "ssl_monitors" && sortColumn == "_expiry" {
		sortColumn = "_sort_expiry"
	}
	validSort := sortColumn == "id" || sortColumn == "created_at"
	if table == "events" || (table == "server_renewals" || table == "domain_renewals") {
		if !validSort {
			return result, bad("Invalid sort for resource")
		}
	} else if !validSort {
		validSort = sortColumn == "updated_at"
		for _, c := range fields[table] {
			if c == sortColumn {
				validSort = true
			}
		}
		if table != "groups" && (sortColumn == "_expiry" || sortColumn == "_remaining" || sortColumn == "_status" || sortColumn == "_sort_expiry") {
			validSort = true
		}
		if !validSort {
			return result, bad("Invalid sort for resource")
		}
	}
	base := prefix + "SELECT %s FROM " + source + " WHERE " + strings.Join(where, " AND ")
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return result, internal()
	}
	defer tx.Rollback()
	if e = tx.QueryRowContext(ctx, fmt.Sprintf(base, "count(*)"), args...).Scan(&result.Total); e != nil {
		return result, internal()
	}
	rowArgs := append(append([]any{}, args...), o.size, (o.page-1)*o.size)
	rows, e := tx.QueryContext(ctx, fmt.Sprintf(base, "*")+" ORDER BY "+sortColumn+" "+o.order+",id "+o.order+" LIMIT ? OFFSET ?", rowArgs...)
	if e != nil {
		return result, internal()
	}
	for rows.Next() {
		v, e := scanRow(rows)
		if e != nil {
			rows.Close()
			return result, internal()
		}
		if table == "domains" || table == "ssl_monitors" || table == "servers" {
			if e = decorateRow(v, table); e != nil {
				rows.Close()
				return result, internal()
			}
		}
		result.List = append(result.List, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return result, internal()
	}
	if e = tx.Commit(); e != nil {
		return result, internal()
	}
	return result, nil
}
