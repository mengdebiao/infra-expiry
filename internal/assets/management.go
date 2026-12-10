package assets

import (
	"context"
	"database/sql"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/assetmanagement"
	"time"
)

func managedTable(table string) bool { return table == "domains" || table == "servers" }

func (s *Service) managementState(v map[string]any) string {
	stored, _ := v["management_status"].(string)
	expiry, _ := v["expires_on"].(string)
	return assetmanagement.Effective(stored, expiry, time.Now().In(s.loc).Format("2006-01-02"))
}

// Freeze derived archival before changing mutable metadata or historical records.
// Rollback of the caller's transaction also rolls back this write on rejection.
func (s *Service) freezeManagement(ctx context.Context, tx *sql.Tx, table string, v map[string]any) (string, error) {
	if !managedTable(table) {
		return "", nil
	}
	state := s.managementState(v)
	if state == assetmanagement.Archived && v["management_status"] != state {
		if _, e := tx.ExecContext(ctx, "UPDATE "+table+" SET management_status=?,updated_at=? WHERE id=?", state, now(), v["id"]); e != nil {
			return "", internal()
		}
		v["management_status"] = state
	}
	return state, nil
}

func (s *Service) Manage(ctx context.Context, table string, id int64, input map[string]any) (map[string]any, error) {
	action, ok := input["action"].(string)
	if !managedTable(table) || len(input) != 1 || !ok || !choice(action, "retire", "archive", "restore") {
		return nil, huma.Error400BadRequest("action must be retire, archive or restore")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, internal()
	}
	defer tx.Rollback()
	row, e := get(ctx, tx, table, id)
	if e != nil {
		return nil, dbError(e)
	}
	state := s.managementState(row)
	target := state
	switch action {
	case "retire":
		if state == assetmanagement.Archived {
			return nil, huma.Error409Conflict("Restore management before retiring this asset")
		}
		expiry, _ := row["expires_on"].(string)
		target = assetmanagement.Effective(assetmanagement.Retiring, expiry, time.Now().In(s.loc).Format("2006-01-02"))
	case "archive":
		target = assetmanagement.Archived
	case "restore":
		target = assetmanagement.Active
	}
	if row["management_status"] != target {
		if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET management_status=?,updated_at=? WHERE id=?", target, now(), id); e != nil {
			return nil, internal()
		}
		if e = writeEvent(ctx, tx, table, action, id); e != nil {
			return nil, internal()
		}
	}
	if e = tx.Commit(); e != nil {
		return nil, internal()
	}
	return s.Read(ctx, table, id)
}
