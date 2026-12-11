package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"modernc.org/sqlite"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Service struct {
	db  *sql.DB
	loc *time.Location
}

func New(db *sql.DB, loc *time.Location) *Service {
	if loc == nil {
		loc = time.UTC
	}
	return &Service{db: db, loc: loc}
}

var fields = map[string][]string{
	"groups":       {"name", "notes"},
	"domains":      {"name", "provider", "management_url", "group_id", "registered_on", "expires_on", "renewal_price", "currency", "tags", "notes", "auto_check", "reminder_enabled", "remind_days"},
	"ssl_monitors": {"host", "port", "protocol", "alias", "group_id", "not_before", "not_after", "expiry_mode", "auto_check", "reminder_enabled", "remind_days"},
	"servers":      {"name", "provider", "management_url", "provider_resource_id", "ip", "region", "configuration", "group_id", "purchased_on", "expires_on", "renewal_price", "currency", "reminder_enabled", "remind_days", "notes"},
}
var boolFields = map[string]bool{"auto_check": true, "reminder_enabled": true}

func bad(message string) error { return huma.Error422UnprocessableEntity(message) }
func internal() error          { return huma.Error500InternalServerError("Operation could not be completed") }
func dbError(e error) error {
	if errors.Is(e, sql.ErrNoRows) {
		return huma.Error404NotFound("Resource not found")
	}
	var se *sqlite.Error
	if errors.As(e, &se) && se.Code()&255 == 19 {
		if strings.Contains(e.Error(), "UNIQUE") {
			return huma.Error409Conflict("Resource already exists")
		}
		return bad("Invalid resource reference or value")
	}
	return internal()
}
func allowed(table, key string) bool {
	for _, f := range fields[table] {
		if key == f {
			return true
		}
	}
	return false
}
func number(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), n == float64(int64(n))
	case json.Number:
		x, e := n.Int64()
		return x, e == nil
	}
	return 0, false
}
func text(v any) (string, bool) { s, ok := v.(string); return s, ok }
func now() string               { return time.Now().UTC().Format(time.RFC3339Nano) }
func validDate(s string) bool {
	t, e := time.Parse("2006-01-02", s)
	return e == nil && t.Format("2006-01-02") == s
}
func normalizeHost(input string) (string, int, error) {
	input = strings.TrimSpace(input)
	if ip := net.ParseIP(input); ip != nil {
		return ip.String(), 0, nil
	}
	if input == "" {
		return "", 0, bad("Host is required")
	}
	if !strings.Contains(input, "://") {
		input = "https://" + input
	}
	u, e := url.Parse(input)
	if e != nil || u.Hostname() == "" || u.User != nil {
		return "", 0, bad("Invalid host or URL")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	host, e = idna.Lookup.ToASCII(host)
	if e != nil || len(host) > 253 {
		return "", 0, bad("Invalid host")
	}
	if net.ParseIP(host) == nil {
		for _, label := range strings.Split(host, ".") {
			if len(label) < 1 || len(label) > 63 || !regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`).MatchString(label) {
				return "", 0, bad("Invalid host")
			}
		}
	}
	port := 0
	if u.Port() != "" {
		port, e = strconv.Atoi(u.Port())
		if e != nil || port < 1 || port > 65535 {
			return "", 0, bad("Invalid port")
		}
	}
	return host, port, nil
}
func normalizeDomain(input string) (string, error) {
	h, _, e := normalizeHost(input)
	if e != nil {
		return "", e
	}
	if net.ParseIP(h) != nil {
		return "", bad("Domain cannot be an IP address")
	}
	root, e := publicsuffix.EffectiveTLDPlusOne(h)
	if e != nil {
		return "", bad("A registrable domain is required")
	}
	return root, nil
}
func defaults(table string) map[string]any {
	v := map[string]any{}
	for _, f := range fields[table] {
		switch f {
		case "name", "host", "provider", "management_url", "provider_resource_id", "ip", "region", "alias", "notes":
			v[f] = ""
		case "expiry_mode":
			v[f] = "automatic"
		case "auto_check", "reminder_enabled":
			v[f] = true
		case "port":
			v[f] = int64(443)
		case "protocol":
			v[f] = "tls"
		case "currency":
			v[f] = "CNY"
		case "tags":
			v[f] = []string{}
		case "configuration":
			v[f] = map[string]any{}
		default:
			v[f] = nil
		}
	}
	return v
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var money = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]{1,2})?$`)
var currency = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *Service) validate(table string, v map[string]any) error {
	for _, f := range fields[table] {
		x := v[f]
		switch f {
		case "name", "host":
			s, ok := text(x)
			if !ok || strings.TrimSpace(s) == "" || len(s) > 512 {
				return bad(f + " is required")
			}
			v[f] = strings.TrimSpace(s)
		case "management_url":
			s, ok := text(x)
			if !ok || !validManagementURL(s) {
				return bad("management_url must be a full http/https URL without credentials or control characters, at most 2048 bytes")
			}
		case "group_id":
			if x != nil {
				n, ok := number(x)
				if !ok || n < 1 {
					return bad("group_id must be a positive integer or null")
				}
				v[f] = n
			}
		case "remind_days":
			if x != nil {
				n, ok := number(x)
				if !ok || n < 0 || n > 3650 {
					return bad("remind_days must be 0..3650 or null")
				}
				v[f] = n
			}
		case "expires_on":
			if x != nil {
				value, err := normalizeExpiry(x)
				if err != nil {
					return err
				}
				v[f] = value
			}
		case "registered_on", "purchased_on":
			if x != nil {
				d, ok := text(x)
				if !ok || !validDate(d) {
					return bad(f + " must be YYYY-MM-DD or null")
				}
			}
		case "not_before", "not_after":
			if x != nil {
				value, ok := text(x)
				if !ok {
					return bad(f + " must be RFC3339 or null")
				}
				instant, e := time.Parse(time.RFC3339Nano, value)
				if e != nil {
					return bad(f + " must be RFC3339 or null")
				}
				v[f] = instant.UTC().Format(time.RFC3339Nano)
			}
		case "expiry_mode":
			if x != "manual" && x != "automatic" {
				return bad("Invalid expiry_mode")
			}
		case "auto_check", "reminder_enabled":
			if _, ok := x.(bool); !ok {
				return bad(f + " must be boolean")
			}
		case "port":
			n, ok := number(x)
			if !ok || n < 1 || n > 65535 {
				return bad("port must be 1..65535")
			}
			v[f] = n
		case "protocol":
			if x != "tls" && x != "smtp_starttls" {
				return bad("Invalid protocol")
			}
		case "renewal_price":
			if x != nil {
				s, ok := text(x)
				if !ok || len(s) > 128 || !money.MatchString(s) {
					return bad("续费金额只能填写非负数字，最多两位小数，未知可留空")
				}
			}
		case "ip":
			s, ok := text(x)
			if !ok || len(s) > 100 || (s != "" && net.ParseIP(s) == nil) {
				return bad("ip must be an IPv4 or IPv6 address")
			}
			if s != "" {
				v[f] = net.ParseIP(s).String()
			}
		case "currency":
			s, ok := text(x)
			if !ok || !currency.MatchString(s) {
				return bad("currency must be three uppercase letters")
			}
		case "tags":
			tags := []string{}
			switch a := x.(type) {
			case []string:
				tags = a
			case []any:
				for _, z := range a {
					s, ok := text(z)
					if !ok || len(s) > 80 {
						return bad("Invalid tag")
					}
					tags = append(tags, s)
				}
			default:
				return bad("tags must be an array of strings")
			}
			if len(tags) > 50 {
				return bad("Too many tags")
			}
			v[f] = tags
		case "configuration":
			cfg, ok := x.(map[string]any)
			if !ok {
				return bad("configuration must be an object")
			}
			canonical, e := validateConfiguration(cfg)
			if e != nil {
				return e
			}
			v[f] = canonical
		default:
			s, ok := text(x)
			if !ok || len(s) > 10000 {
				return bad(f + " must be a bounded string")
			}
		}
	}
	if table == "domains" {
		n, e := normalizeDomain(v["name"].(string))
		if e != nil {
			return e
		}
		v["name"] = n
	}
	if table == "ssl_monitors" {
		h, _, e := normalizeHost(v["host"].(string))
		if e != nil {
			return e
		}
		v["host"] = h
	}
	for _, pair := range [][2]string{{"registered_on", "expires_on"}, {"not_before", "not_after"}, {"purchased_on", "expires_on"}} {
		if a, ok := v[pair[0]].(string); ok {
			if b, ok := v[pair[1]].(string); ok {
				before := b < a
				if pair[0] == "not_before" {
					start, _ := time.Parse(time.RFC3339Nano, a)
					end, _ := time.Parse(time.RFC3339Nano, b)
					before = end.Before(start)
				} else {
					start, _ := time.ParseInLocation("2006-01-02", a, s.loc)
					end, _ := time.Parse(time.RFC3339Nano, b)
					before = end.Before(start)
				}
				if before {
					return bad("Expiry must not precede start")
				}
			}
		}
	}
	return nil
}
func encode(table string, v map[string]any) ([]any, error) {
	args := make([]any, 0, len(fields[table]))
	for _, f := range fields[table] {
		x := v[f]
		if f == "tags" || f == "configuration" {
			b, e := json.Marshal(x)
			if e != nil {
				return nil, e
			}
			x = string(b)
		}
		args = append(args, x)
	}
	return args, nil
}
func scanRow(rows *sql.Rows) (map[string]any, error) {
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if e = rows.Scan(ptrs...); e != nil {
		return nil, e
	}
	v := map[string]any{}
	for i, c := range cols {
		x := vals[i]
		if b, ok := x.([]byte); ok {
			x = string(b)
		}
		if boolFields[c] {
			x = x == int64(1)
		}
		if c == "tags" || c == "configuration" {
			var decoded any
			if s, ok := x.(string); ok && json.Unmarshal([]byte(s), &decoded) == nil {
				x = decoded
			}
		}
		v[c] = x
	}
	return v, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func get(ctx context.Context, q queryer, table string, id int64) (map[string]any, error) {
	rows, e := q.QueryContext(ctx, "SELECT * FROM "+table+" WHERE id=?", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, sql.ErrNoRows
	}
	return scanRow(rows)
}

// decorateRow only converts values already derived in the SQL read snapshot.
// It never reloads preferences or chooses a new comparison instant.
func decorateRow(v map[string]any, table string) error {
	if table == "groups" {
		return nil
	}
	expiry, ok := v["_expiry"]
	if !ok {
		return errors.New("missing derived expiry")
	}
	if managedTable(table) {
		v["management_status"] = v["_management_status"]
		provider, _ := v["provider"].(string)
		custom, _ := v["management_url"].(string)
		v["effective_management_url"] = effectiveManagementURL(table, provider, custom)
		delete(v, "_management_status")
	}
	v["effective_remind_days"] = v["_days"]
	v["remaining_days"] = v["_remaining"]
	v["status"] = v["_status"]
	switch table {
	case "domains":
		v["effective_expires_on"] = expiry
		v["effective_registered_on"] = v["registered_on"]
		v["expiry_verification"] = domainExpiryVerification(expiry, v["detected_expires_on"], v["last_check_status"])
	case "ssl_monitors":
		v["effective_not_after"] = expiry
		v["effective_not_before"] = v["not_before"]
		if v["expiry_mode"] == "automatic" {
			v["effective_not_before"] = v["detected_not_before"]
		}
	case "servers":
		v["effective_expires_on"] = expiry
		v["configuration_summary"] = configurationSummary(v["configuration"].(map[string]any))
	}
	for _, field := range []string{"_expiry", "_days", "_remaining", "_status", "_expired", "_sort_expiry"} {
		delete(v, field)
	}
	return nil
}

func writeEvent(ctx context.Context, tx *sql.Tx, table, action string, id int64) error {
	return audit.Write(ctx, tx, "asset", action, resourceType(table), id, strings.Title(strings.ReplaceAll(action, "_", " ")), "succeeded")
}
func resourceType(table string) string {
	switch table {
	case "groups":
		return "group"
	case "domains":
		return "domain"
	case "ssl_monitors":
		return "ssl_monitor"
	default:
		return "server"
	}
}
func (s *Service) Read(ctx context.Context, table string, id int64) (map[string]any, error) {
	if table == "groups" {
		v, e := get(ctx, s.db, table, id)
		if e != nil {
			return nil, dbError(e)
		}
		return v, nil
	}
	args := append(s.expiryArgs(table), id)
	rows, e := s.db.QueryContext(ctx, s.expiryCTE(table)+"SELECT * FROM filtered WHERE id=?", args...)
	if e != nil {
		return nil, internal()
	}
	defer rows.Close()
	if !rows.Next() {
		if e = rows.Err(); e != nil {
			return nil, internal()
		}
		return nil, dbError(sql.ErrNoRows)
	}
	v, e := scanRow(rows)
	if e != nil {
		return nil, internal()
	}
	if e = decorateRow(v, table); e != nil {
		return nil, internal()
	}
	return v, nil
}

func (s *Service) Save(ctx context.Context, table string, id int64, input map[string]any) (map[string]any, error) {
	if len(input) == 0 {
		return nil, bad("At least one field is required")
	}
	for k := range input {
		if !allowed(table, k) {
			return nil, bad("Unknown field: " + k)
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	v := defaults(table)
	action := "create"
	if id > 0 {
		v, e = get(ctx, tx, table, id)
		if e != nil {
			return nil, dbError(e)
		}
		action = "update"
	}
	state := ""
	if id > 0 {
		state, e = s.freezeManagement(ctx, tx, table, v)
		if e != nil {
			return nil, e
		}
	}
	previousExpiry := v["expires_on"]
	previousTarget := map[string]any{}
	targetFields := []string{}
	if table == "domains" {
		targetFields = []string{"name"}
	} else if table == "ssl_monitors" {
		targetFields = []string{"host", "port", "protocol"}
	}
	for _, field := range targetFields {
		previousTarget[field] = v[field]
	}
	for k, x := range input {
		v[k] = x
	}
	if table == "ssl_monitors" {
		if _, explicit := input["port"]; !explicit {
			if host, ok := v["host"].(string); ok {
				_, port, err := normalizeHost(host)
				if err != nil {
					return nil, err
				}
				if port > 0 {
					v["port"] = int64(port)
				}
			}
		}
	}
	if e = s.validate(table, v); e != nil {
		return nil, e
	}
	if state == assetmanagement.Archived && (v["expires_on"] != previousExpiry || (table == "domains" && previousTarget["name"] != v["name"])) {
		return nil, huma.Error409Conflict("Restore management before changing expiry or the check target")
	}
	resetDetection := false
	if id > 0 {
		for _, field := range targetFields {
			if previousTarget[field] != v[field] {
				resetDetection = true
				break
			}
		}
	}
	if table == "domains" && resetDetection {
		v["expires_on"] = nil
	}
	args, e := encode(table, v)
	if e != nil {
		return nil, internal()
	}
	if id == 0 {
		cols := append(append([]string{}, fields[table]...), "created_at", "updated_at")
		args = append(args, now(), now())
		qs := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
		result, e := tx.ExecContext(ctx, "INSERT INTO "+table+"("+strings.Join(cols, ",")+") VALUES("+qs+")", args...)
		if e != nil {
			return nil, dbError(e)
		}
		id, e = result.LastInsertId()
		if e != nil {
			return nil, internal()
		}
	} else {
		sets := make([]string, 0)
		for _, f := range fields[table] {
			sets = append(sets, f+"=?")
		}
		if resetDetection {
			detected := []string{"detected_registered_on", "detected_expires_on"}
			if table == "ssl_monitors" {
				detected = []string{"detected_not_before", "detected_not_after"}
			}
			for _, field := range append(detected, "last_checked_at", "last_check_status", "last_check_error") {
				sets = append(sets, field+"=NULL")
			}
		}
		sets = append(sets, "updated_at=?")
		args = append(args, now(), id)
		if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET "+strings.Join(sets, ",")+" WHERE id=?", args...); e != nil {
			return nil, dbError(e)
		}
	}
	if table == "domains" && (resetDetection || (input["expires_on"] != previousExpiry && input["expires_on"] != nil) || (id > 0 && input["expires_on"] == nil && hasKey(input, "expires_on") && previousExpiry != nil)) {
		var source any = "manual"
		if v["expires_on"] == nil {
			source = nil
		}
		if _, e = tx.ExecContext(ctx, "UPDATE domains SET expiry_source=? WHERE id=?", source, id); e != nil {
			return nil, internal()
		}
	}
	if e = writeEvent(ctx, tx, table, action, id); e != nil {
		return nil, internal()
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return s.Read(ctx, table, id)
}
func validIDs(ids []int64) error {
	if len(ids) < 1 || len(ids) > 100 {
		return bad("ids must contain 1..100 identifiers")
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id < 1 || seen[id] {
			return bad("ids must be unique positive integers")
		}
		seen[id] = true
	}
	return nil
}
func (s *Service) Batch(ctx context.Context, table string, ids []int64, changes map[string]any) error {
	if e := validIDs(ids); e != nil {
		return e
	}
	for k := range changes {
		if k != "group_id" && k != "auto_check" && k != "reminder_enabled" && k != "remind_days" {
			return bad("Unknown batch field: " + k)
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return internal()
	}
	defer tx.Rollback()
	for _, id := range ids {
		v, e := get(ctx, tx, table, id)
		if e != nil {
			return dbError(e)
		}
		action := "delete"
		if changes == nil {
			_, e = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=?", id)
		} else {
			action = "batch_update"
			if _, e = s.freezeManagement(ctx, tx, table, v); e != nil {
				return e
			}
			for k, x := range changes {
				v[k] = x
			}
			if e = s.validate(table, v); e != nil {
				return e
			}
			keys := make([]string, 0, len(changes))
			for k := range changes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			sets := []string{}
			args := []any{}
			for _, k := range keys {
				sets = append(sets, k+"=?")
				args = append(args, v[k])
			}
			sets = append(sets, "updated_at=?")
			args = append(args, now(), id)
			_, e = tx.ExecContext(ctx, "UPDATE "+table+" SET "+strings.Join(sets, ",")+" WHERE id=?", args...)
		}
		if e != nil {
			return dbError(e)
		}
		if e = writeEvent(ctx, tx, table, action, id); e != nil {
			return internal()
		}
	}
	if e = tx.Commit(); e != nil {
		return internal()
	}
	return nil
}
