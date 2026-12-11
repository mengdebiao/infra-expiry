package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

func hasKey(m map[string]any, k string) bool { _, ok := m[k]; return ok }
func renewalTable(table string) (string, string) {
	if table == "domains" {
		return "domain_renewals", "domain_id"
	}
	return "server_renewals", "server_id"
}

var requestUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func normalizeRenewal(v map[string]any, creation bool) error {
	expiry, err := normalizeExpiry(v["expires_on"])
	if err != nil {
		return err
	}
	v["expires_on"] = expiry
	if creation || v["renewed_on"] != nil {
		d, ok := text(v["renewed_on"])
		if !ok || !validDate(d) {
			return bad("renewed_on must be YYYY-MM-DD")
		}
	}
	if p := v["previous_expires_on"]; p != nil {
		d, err := normalizeExpiry(p)
		if err != nil || expiry <= d {
			return bad("Expiry must extend previous expiry")
		}
		v["previous_expires_on"] = d
	}

	if p := v["price"]; p != nil {
		d, ok := text(p)
		if !ok || len(d) > 128 || !money.MatchString(d) {
			return bad("price must be nonnegative with at most two decimal places")
		}
		parts := strings.Split(d, ".")
		if len(parts) == 1 {
			d += ".00"
		} else if len(parts[1]) == 1 {
			d += "0"
		}
		v["price"] = d
	}
	c, ok := text(v["currency"])
	if !ok || !currency.MatchString(c) {
		return bad("Invalid currency")
	}
	if v["notes"] == nil {
		v["notes"] = ""
	}
	notes, ok := text(v["notes"])
	if !ok || utf8.RuneCountInString(notes) > 4000 {
		return bad("Invalid notes")
	}
	if creation {
		mode, ok := text(v["mode"])
		if !ok || !choice(mode, "record", "history") {
			return bad("Invalid renewal mode")
		}
		key, ok := text(v["request_key"])
		if !ok || !requestUUID.MatchString(key) {
			return bad("request_key must be UUID")
		}
		v["request_key"] = strings.ToLower(key)
	}
	return nil
}

// Only first creation and explicit history edits depend on mutable asset state.
func (s *Service) validateRenewalState(v, asset map[string]any) error {
	if d, ok := v["renewed_on"].(string); ok && d > time.Now().In(s.loc).Format("2006-01-02") {
		return bad("renewed_on cannot be in the future")
	}
	start := asset["purchased_on"]
	if hasKey(asset, "registered_on") {
		start = asset["registered_on"]
	}
	if d, ok := start.(string); ok {
		for _, field := range []string{"renewed_on", "previous_expires_on", "expires_on"} {
			if date, ok := v[field].(string); ok {
				if field != "renewed_on" {
					at, _ := time.Parse(time.RFC3339Nano, date)
					date = at.In(s.loc).Format("2006-01-02")
				}
				if date < d {
					return bad(field + " must not precede asset start")
				}
			}
		}
	}
	if v["mode"] == "record" {
		if old, ok := asset["expires_on"].(string); ok && v["expires_on"].(string) < old {
			return bad("Renewal expiry cannot precede current date")
		}
	}
	return nil
}
func (s *Service) CreateRenewal(ctx context.Context, table string, id int64, input map[string]any) (map[string]any, error) {
	v := map[string]any{"previous_expires_on": nil, "price": nil, "notes": ""}
	for k, x := range input {
		if !choice(k, "request_key", "mode", "renewed_on", "previous_expires_on", "expires_on", "price", "currency", "notes") {
			return nil, bad("Unknown renewal field: " + k)
		}
		v[k] = x
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	asset, e := get(ctx, tx, table, id)
	if e != nil {
		return nil, dbError(e)
	}
	if e = normalizeRenewal(v, true); e != nil {
		return nil, e
	}
	raw, _ := json.Marshal(map[string]any{"table": table, "id": id, "body": v})
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	var oldHash, response string
	e = tx.QueryRowContext(ctx, "SELECT request_hash,response_json FROM renewal_requests WHERE request_key=?", v["request_key"]).Scan(&oldHash, &response)
	if e == nil {
		if oldHash != hash {
			return nil, huma.Error409Conflict("Idempotency key already used for different request")
		}
		var out map[string]any
		json.Unmarshal([]byte(response), &out)
		return out, nil
	}
	if e != sql.ErrNoRows {
		return nil, internal()
	}
	state, e := s.freezeManagement(ctx, tx, table, asset)
	if e != nil {
		return nil, e
	}
	if v["mode"] == "record" && state != assetmanagement.Active {
		return nil, huma.Error409Conflict("Restore management before recording a current renewal")
	}
	if e = s.validateRenewalState(v, asset); e != nil {
		return nil, e
	}
	ht, fk := renewalTable(table)
	stamp := now()
	r, e := tx.ExecContext(ctx, "INSERT INTO "+ht+"("+fk+",previous_expires_on,expires_on,renewed_on,price,currency,notes,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)", id, v["previous_expires_on"], v["expires_on"], v["renewed_on"], v["price"], v["currency"], v["notes"], stamp, stamp)
	if e != nil {
		return nil, dbError(e)
	}
	rid, _ := r.LastInsertId()
	if v["mode"] == "record" {
		source := ""
		if table == "domains" {
			source = ",expiry_source='renewal'"
		}
		if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET expires_on=?,updated_at=?"+source+" WHERE id=?", v["expires_on"], stamp, id); e != nil {
			return nil, internal()
		}
	}
	out, e := get(ctx, tx, ht, rid)
	if e != nil {
		return nil, internal()
	}
	b, _ := json.Marshal(out)
	if _, e = tx.ExecContext(ctx, "INSERT INTO renewal_requests(request_key,"+fk+",request_hash,response_json) VALUES(?,?,?,?)", v["request_key"], id, hash, string(b)); e != nil {
		return nil, dbError(e)
	}
	if e = writeEvent(ctx, tx, table, "renewal_create", id); e != nil {
		return nil, internal()
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return out, nil
}
func (s *Service) ChangeRenewal(ctx context.Context, table string, id, rid int64, input map[string]any, remove bool) (map[string]any, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	ht, fk := renewalTable(table)
	v, e := get(ctx, tx, ht, rid)
	if e != nil {
		return nil, dbError(e)
	}
	if v[fk] != id {
		return nil, huma.Error404NotFound("Resource not found")
	}
	asset, e := get(ctx, tx, table, id)
	if e != nil {
		return nil, dbError(e)
	}
	if _, e = s.freezeManagement(ctx, tx, table, asset); e != nil {
		return nil, e
	}
	if remove {
		_, e = tx.ExecContext(ctx, "DELETE FROM "+ht+" WHERE id=?", rid)
	} else {
		if len(input) == 0 {
			return nil, bad("At least one field is required")
		}
		for k, x := range input {
			if !choice(k, "renewed_on", "previous_expires_on", "expires_on", "price", "currency", "notes") {
				return nil, bad("Unknown renewal field: " + k)
			}
			v[k] = x
		}
		if e = normalizeRenewal(v, false); e != nil {
			return nil, e
		}
		if e = s.validateRenewalState(v, asset); e != nil {
			return nil, e
		}
		v["updated_at"] = now()
		_, e = tx.ExecContext(ctx, "UPDATE "+ht+" SET renewed_on=?,previous_expires_on=?,expires_on=?,price=?,currency=?,notes=?,updated_at=? WHERE id=?", v["renewed_on"], v["previous_expires_on"], v["expires_on"], v["price"], v["currency"], v["notes"], v["updated_at"], rid)
	}
	if e != nil {
		return nil, dbError(e)
	}
	action := "renewal_update"
	if remove {
		action = "renewal_delete"
	}
	if e = writeEvent(ctx, tx, table, action, id); e != nil {
		return nil, internal()
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	if remove {
		return map[string]any{"ok": true}, nil
	}
	return v, nil
}
func (s *Service) CorrectExpiry(ctx context.Context, table string, id int64, input map[string]any) (map[string]any, error) {
	for k := range input {
		if !choice(k, "expires_on", "expected_expires_on", "source", "notes") {
			return nil, bad("Unknown correction field")
		}
	}
	date, err := normalizeExpiry(input["expires_on"])
	if err != nil {
		return nil, bad("Invalid expires_on")
	}
	source, ok := text(input["source"])
	if !ok || !choice(source, "manual", "detected") || (table == "servers" && source != "manual") {
		return nil, bad("Invalid source")
	}
	if !hasKey(input, "expected_expires_on") {
		return nil, bad("expected_expires_on is required")
	}
	if expected := input["expected_expires_on"]; expected != nil {
		d, err := normalizeExpiry(expected)
		if err != nil {
			return nil, bad("Invalid expected expiry")
		}
		input["expected_expires_on"] = d
	}
	if n := input["notes"]; n != nil {
		d, ok := text(n)
		if !ok || utf8.RuneCountInString(d) > 4000 {
			return nil, bad("Invalid notes")
		}
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	v, e := get(ctx, tx, table, id)
	if e != nil {
		return nil, dbError(e)
	}
	state, e := s.freezeManagement(ctx, tx, table, v)
	if e != nil {
		return nil, e
	}
	if state == assetmanagement.Archived {
		return nil, huma.Error409Conflict("Restore management before correcting expiry")
	}
	if v["expires_on"] != input["expected_expires_on"] {
		return nil, huma.Error409Conflict("Current expiry changed")
	}
	if source == "detected" && (v["last_check_status"] != "succeeded" || v["detected_expires_on"] != date) {
		return nil, bad("Must adopt latest successful detected expiry")
	}
	start := v["purchased_on"]
	if table == "domains" {
		start = v["registered_on"]
	}
	if d, ok := start.(string); ok {
		at, _ := time.Parse(time.RFC3339Nano, date)
		if at.In(s.loc).Format("2006-01-02") < d {
			return nil, bad("Expiry must not precede asset start")
		}
	}
	sets := "expires_on=?,updated_at=?"
	args := []any{date, now()}
	if table == "domains" {
		sets += ",expiry_source=?"
		args = append(args, source)
	}
	args = append(args, id)
	if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET "+sets+" WHERE id=?", args...); e != nil {
		return nil, internal()
	}
	notes, _ := input["notes"].(string)
	message := fmt.Sprintf("Expiry correction (%s): %v -> %s", source, v["expires_on"], date)
	if notes != "" {
		message += "; " + notes
	}
	if e = audit.Write(ctx, tx, "asset", "expiry_correction", resourceType(table), id, message, "succeeded"); e != nil {
		return nil, internal()
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return s.Read(ctx, table, id)
}
