package audit

import (
	"context"
	"database/sql"
	"time"
)

// Write participates in the caller's transaction so a rolled-back operation
// never produces a successful event. It never records request bodies or tokens.
func Write(ctx context.Context, tx *sql.Tx, category, action, resourceType string, resourceID any, message, outcome string) error {
	source, ip := Source(ctx)
	var clientIP any
	if ip != "" {
		clientIP = ip
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO events(category,action,resource_type,resource_id,message,outcome,created_at,source,client_ip) VALUES(?,?,?,?,?,?,?,?,?)", category, action, resourceType, resourceID, message, outcome, time.Now().UTC().Format(time.RFC3339Nano), source, clientIP)
	return err
}
