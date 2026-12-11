package automation

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/outbound"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type NotificationConfig struct {
	Enabled           bool   `json:"enabled"`
	BarkServer        string `json:"bark_server"`
	BarkKeyConfigured bool   `json:"bark_key_configured"`
}

func keyCipher(dir string) (cipher.AEAD, error) {
	path := filepath.Join(dir, "notification.key")
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		key := make([]byte, 32)
		if _, e = rand.Read(key); e != nil {
			return nil, e
		}
		file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, we := file.Write(key)
		ce := file.Close()
		if we != nil {
			return nil, we
		}
		if ce != nil {
			return nil, ce
		}
		info, e = os.Lstat(path)
	}
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("notification key requires a private regular file")
	}
	key, e := os.ReadFile(path)
	if e != nil || len(key) != 32 {
		return nil, errors.New("invalid notification key")
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}
func (s *Service) encrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	nonce := make([]byte, s.cipher.NonceSize())
	if _, e := rand.Read(nonce); e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(s.cipher.Seal(nonce, nonce, []byte(value), []byte("bark-device-key:v1"))), nil
}
func (s *Service) decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	raw, e := base64.StdEncoding.DecodeString(value)
	n := s.cipher.NonceSize()
	if e != nil || len(raw) < n {
		return "", errors.New("invalid encrypted notification key")
	}
	plain, e := s.cipher.Open(nil, raw[:n], raw[n:], []byte("bark-device-key:v1"))
	if e != nil {
		return "", errors.New("notification key cannot be decrypted")
	}
	return string(plain), nil
}
func (s *Service) NotificationSettings(ctx context.Context) (NotificationConfig, error) {
	var c NotificationConfig
	var key string
	e := s.db.QueryRowContext(ctx, "SELECT enabled,bark_server,encrypted_key FROM notification_config WHERE id=1").Scan(&c.Enabled, &c.BarkServer, &key)
	c.BarkKeyConfigured = key != ""
	return c, e
}
func (s *Service) ConfigureNotifications(ctx context.Context, body map[string]any) (NotificationConfig, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return NotificationConfig{}, e
	}
	defer tx.Rollback()
	var enabled bool
	var server, key string
	if e = tx.QueryRowContext(ctx, "SELECT enabled,bark_server,encrypted_key FROM notification_config WHERE id=1").Scan(&enabled, &server, &key); e != nil {
		return NotificationConfig{}, e
	}
	for field, value := range body {
		switch field {
		case "enabled":
			v, ok := value.(bool)
			if !ok {
				return NotificationConfig{}, huma.Error400BadRequest("enabled must be boolean")
			}
			enabled = v
		case "bark_server":
			v, ok := value.(string)
			if !ok {
				return NotificationConfig{}, huma.Error400BadRequest("invalid Bark server")
			}
			u, e := outbound.NormalizeURL(strings.TrimSpace(v))
			if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
				return NotificationConfig{}, huma.Error400BadRequest("Bark server must be an HTTP or HTTPS origin")
			}
			server = strings.TrimRight(u.String(), "/")
		case "bark_device_key":
			v, ok := value.(string)
			if !ok || len(v) > 1024 || strings.ContainsAny(v, "\r\n\x00") {
				return NotificationConfig{}, huma.Error400BadRequest("invalid Bark device key")
			}
			key, e = s.encrypt(strings.TrimSpace(v))
			if e != nil {
				return NotificationConfig{}, e
			}
		default:
			return NotificationConfig{}, huma.Error400BadRequest("unknown notification field")
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE notification_config SET enabled=?,bark_server=?,encrypted_key=?,revision=revision+1,last_delivery_state=NULL,last_delivery_ns=0,last_success_ns=0,last_failure_ns=0,failure_since_ns=0,recovered_ns=0 WHERE id=1", enabled, server, key); e != nil {
		return NotificationConfig{}, e
	}
	if e = event(ctx, tx, "notification", "configure", "", nil, "Notification settings changed", "succeeded"); e != nil {
		return NotificationConfig{}, e
	}
	if e = tx.Commit(); e != nil {
		return NotificationConfig{}, e
	}
	return NotificationConfig{enabled, server, key != ""}, nil
}
func (d *Detector) sendBark(ctx context.Context, server, key, title, body string) error {
	u, e := url.Parse(server)
	if e != nil {
		return errors.New("invalid Bark endpoint")
	}
	u.Path = "/push"
	raw, _ := json.Marshal(map[string]string{"device_key": key, "title": title, "body": body, "group": "到期台账"})
	req, e := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(raw))
	if e != nil {
		return errors.New("invalid Bark request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := d.client.DoNoRedirect(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	raw, e = io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil {
		return e
	}
	if len(raw) > 65536 {
		return errors.New("invalid Bark response")
	}
	var result struct {
		Code int `json:"code"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(raw, &result) != nil || result.Code != 200 {
		return errors.New("Bark rejected notification")
	}
	return nil
}
func (s *Service) EnqueueTest(ctx context.Context) ([]PublicJob, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var enabled bool
	var key string
	if e = tx.QueryRowContext(ctx, "SELECT enabled,encrypted_key FROM notification_config WHERE id=1").Scan(&enabled, &key); e != nil {
		return nil, e
	}
	if !enabled || key == "" {
		return nil, huma.Error409Conflict("Bark is not configured or enabled")
	}
	var id int64
	e = tx.QueryRowContext(ctx, "SELECT id FROM jobs WHERE kind='notification.test' AND state IN('pending','running') LIMIT 1").Scan(&id)
	if e == nil {
		j, e := getJob(ctx, tx, id)
		if e != nil {
			return nil, e
		}
		return []PublicJob{j}, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return nil, e
	}
	if e = s.capacity(ctx, tx, 1); e != nil {
		return nil, e
	}
	now := stamp(time.Now())
	res, e := tx.ExecContext(ctx, "INSERT INTO notification_deliveries(title,body,created_at,updated_at) VALUES(?,?,?,?)", "到期管理测试", "Bark 通知渠道已连接。", now, now)
	if e != nil {
		return nil, e
	}
	delivery, _ := res.LastInsertId()
	id, e = insertJob(ctx, tx, "notification.test", "", nil, "", &delivery)
	if e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET job_id=? WHERE id=?", id, delivery); e != nil {
		return nil, e
	}
	j, e := getJob(ctx, tx, id)
	if e != nil {
		return nil, e
	}
	return []PublicJob{j}, tx.Commit()
}
func (s *Service) RetryDelivery(ctx context.Context, id int64) ([]PublicJob, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var state, kind, typ, version string
	var rid sql.NullInt64
	if e = tx.QueryRowContext(ctx, "SELECT d.state,j.kind,d.resource_type,d.resource_id,d.expiry_version FROM notification_deliveries d JOIN jobs j ON j.id=d.job_id WHERE d.id=?", id).Scan(&state, &kind, &typ, &rid, &version); e == sql.ErrNoRows {
		return nil, huma.Error404NotFound("delivery not found")
	}
	if e != nil {
		return nil, e
	}
	if state != "failed" {
		return nil, huma.Error409Conflict("only failed deliveries can be retried")
	}
	if e = s.capacity(ctx, tx, 1); e != nil {
		return nil, e
	}
	var enabled bool
	var key string
	if e = tx.QueryRowContext(ctx, "SELECT enabled,encrypted_key FROM notification_config WHERE id=1").Scan(&enabled, &key); e != nil {
		return nil, e
	}
	if !enabled || key == "" {
		return nil, huma.Error409Conflict("Bark is not configured or enabled")
	}
	jobID, e := insertJob(ctx, tx, kind, typ, nullID(rid), version, &id)
	if e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE notification_deliveries SET state='pending',error_code=NULL,job_id=?,updated_at=? WHERE id=?", jobID, stamp(time.Now()), id); e != nil {
		return nil, e
	}
	j, e := getJob(ctx, tx, jobID)
	if e != nil {
		return nil, e
	}
	return []PublicJob{j}, tx.Commit()
}
func nullID(v sql.NullInt64) any {
	if v.Valid {
		return v.Int64
	}
	return nil
}
