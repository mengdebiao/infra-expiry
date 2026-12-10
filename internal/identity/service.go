package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net/http"
	"regexp"
	"time"
)

const CookieName = "infra_expiry_session"
const sessionIdleTTL = 72 * time.Hour
const sessionAbsoluteTTL = 168 * time.Hour

type User struct {
	Username string `json:"username"`
}
type Auth struct {
	User            User      `json:"user"`
	Expires         time.Time `json:"expires"`
	AbsoluteExpires time.Time `json:"absolute_expires"`
	CSRFToken       string    `json:"csrf_token"`
}
type session struct {
	User             User
	Hash, CSRF       string
	Expires, Created time.Time
}
type sessionKey struct{}

func Require(ctx context.Context) (User, error) {
	s, ok := ctx.Value(sessionKey{}).(session)
	if !ok || s.User.Username == "" {
		return User{}, huma.Error401Unauthorized("Authentication required")
	}
	return s.User, nil
}
func currentSession(ctx context.Context) (session, error) {
	if _, e := Require(ctx); e != nil {
		return session{}, e
	}
	return ctx.Value(sessionKey{}).(session), nil
}

type Service struct {
	db        *sql.DB
	cfg       platform.Config
	passwords *passwordVerifier
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,63}$`)

func New(db *sql.DB, cfg platform.Config) (*Service, error) {
	if db == nil {
		return nil, errors.New("identity database is required")
	}
	cfg, e := cfg.Validate()
	if e != nil {
		return nil, e
	}
	s := &Service{db: db, cfg: cfg, passwords: newPasswordVerifier()}
	ctx := context.Background()
	var count int
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM operator").Scan(&count); e != nil {
		return nil, e
	}
	if count == 1 {
		return s, nil
	}
	if !usernamePattern.MatchString(cfg.OperatorUsername) || len(cfg.OperatorPassword) < 12 || len(cfg.OperatorPassword) > 128 {
		return nil, fmt.Errorf("first initialization requires OPERATOR_USERNAME (3..64 identifier characters) and OPERATOR_PASSWORD (12..128 bytes)")
	}
	hash, e := s.passwords.hash(ctx, cfg.OperatorPassword)
	if e != nil {
		return nil, e
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, e = db.ExecContext(ctx, "INSERT INTO operator(id,username,password_hash,created_at,updated_at) VALUES(1,?,?,?,?)", cfg.OperatorUsername, hash, now, now)
	if e != nil {
		return nil, e
	}
	return s, nil
}
func internalError() error {
	return huma.Error500InternalServerError("Operation could not be completed")
}
func passwordWorkError(e error) error {
	if errors.Is(e, errPasswordWorkBusy) {
		return huma.Error429TooManyRequests("Too many password requests; try again shortly")
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return e
	}
	return internalError()
}
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func csrfToken(token string) string {
	sum := sha256.Sum256([]byte("github.com/mengdebiao/infra-expiry/csrf/" + token))
	return hex.EncodeToString(sum[:])
}
func event(ctx context.Context, tx *sql.Tx, action, message string) error {
	return audit.Write(ctx, tx, "identity", action, "operator", 1, message, "succeeded")
}
func (s *Service) login(ctx context.Context, username, password string) (Auth, string, error) {
	if len(username) > 64 || len(password) > 128 {
		return Auth{}, "", huma.Error401Unauthorized("Invalid username or password")
	}
	var actual, hash string
	// Use the current operator's hash for every username so unknown names still
	// perform the same password work, without allocating a separate dummy hash.
	e := s.db.QueryRowContext(ctx, "SELECT username,password_hash FROM operator WHERE id=1").Scan(&actual, &hash)
	if e != nil {
		return Auth{}, "", passwordWorkError(e)
	}
	valid, e := s.passwords.verify(ctx, hash, password)
	if e != nil {
		return Auth{}, "", passwordWorkError(e)
	}
	if !valid || actual != username {
		return Auth{}, "", huma.Error401Unauthorized("Invalid username or password")
	}
	token, e := randomToken()
	if e != nil {
		return Auth{}, "", internalError()
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return Auth{}, "", internalError()
	}
	defer tx.Rollback()
	var latest string
	if e = tx.QueryRowContext(ctx, "SELECT password_hash FROM operator WHERE id=1").Scan(&latest); e != nil {
		return Auth{}, "", internalError()
	}
	if subtle.ConstantTimeCompare([]byte(latest), []byte(hash)) != 1 {
		return Auth{}, "", huma.Error401Unauthorized("Credentials changed; sign in again")
	}
	now := time.Now().UTC()
	expires := now.Add(sessionIdleTTL)
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=?", now.Format(time.RFC3339Nano)); e == nil {
		_, e = tx.ExecContext(ctx, "INSERT INTO sessions(token_hash,expires_at,created_at) VALUES(?,?,?)", tokenDigest(token), expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	}
	if e == nil {
		e = event(ctx, tx, "login", "Signed in")
	}
	if e != nil || tx.Commit() != nil {
		return Auth{}, "", internalError()
	}
	return Auth{User: User{Username: actual}, Expires: expires, AbsoluteExpires: now.Add(sessionAbsoluteTTL), CSRFToken: csrfToken(token)}, token, nil
}
func (s *Service) authenticate(ctx context.Context, token string) (session, error) {
	return readSession(ctx, s.db, token, time.Now().UTC())
}

type sessionReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readSession(ctx context.Context, db sessionReader, token string, now time.Time) (session, error) {
	if len(token) != 64 {
		return session{}, sql.ErrNoRows
	}
	if _, e := hex.DecodeString(token); e != nil {
		return session{}, sql.ErrNoRows
	}
	var username, hash, expires, created string
	e := db.QueryRowContext(ctx, "SELECT operator.username,sessions.token_hash,sessions.expires_at,sessions.created_at FROM sessions CROSS JOIN operator WHERE operator.id=1 AND sessions.token_hash=?", tokenDigest(token)).Scan(&username, &hash, &expires, &created)
	if e != nil {
		return session{}, e
	}
	at, e := time.Parse(time.RFC3339Nano, expires)
	if e != nil {
		return session{}, e
	}
	started, e := time.Parse(time.RFC3339Nano, created)
	if e != nil {
		return session{}, e
	}
	deadline := started.Add(sessionAbsoluteTTL)
	if at.After(deadline) {
		at = deadline
	}
	if !at.After(now) || started.After(now) {
		return session{}, sql.ErrNoRows
	}
	return session{User: User{Username: username}, Hash: hash, CSRF: csrfToken(token), Expires: at, Created: started}, nil
}

func (s *Service) recordActivity(ctx context.Context, token string) (Auth, error) {
	// BEGIN IMMEDIATE reserves the writer before reading. Logout/password changes
	// and concurrent activity therefore cannot resurrect a revoked session or
	// overwrite a newer expiry using an old authentication snapshot.
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return Auth{}, internalError()
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	p, e := readSession(ctx, tx, token, now)
	if errors.Is(e, sql.ErrNoRows) {
		return Auth{}, huma.Error401Unauthorized("Authentication required")
	}
	if e != nil {
		return Auth{}, internalError()
	}
	expires := now.Add(sessionIdleTTL)
	if deadline := p.Created.Add(sessionAbsoluteTTL); expires.After(deadline) {
		expires = deadline
	}
	if expires.After(p.Expires) {
		if _, e = tx.ExecContext(ctx, "UPDATE sessions SET expires_at=? WHERE token_hash=?", expires.Format(time.RFC3339Nano), p.Hash); e != nil {
			return Auth{}, internalError()
		}
	} else {
		expires = p.Expires
	}
	if e = tx.Commit(); e != nil {
		return Auth{}, internalError()
	}
	return Auth{User: p.User, Expires: expires, AbsoluteExpires: p.Created.Add(sessionAbsoluteTTL), CSRFToken: p.CSRF}, nil
}

func (s *Service) cookie(token string, expires time.Time) string {
	remaining := int(time.Until(expires).Seconds())
	if remaining < 1 {
		remaining = -1
	}
	return (&http.Cookie{Name: CookieName, Value: token, Path: "/", Expires: expires, MaxAge: remaining, HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode}).String()
}
func (s *Service) clearCookie() string {
	return (&http.Cookie{Name: CookieName, Path: "/", Expires: time.Unix(1, 0), MaxAge: -1, HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode}).String()
}
func (s *Service) changePassword(ctx context.Context, current, replacement string) error {
	if _, e := Require(ctx); e != nil {
		return e
	}
	if len(current) > 128 || len(replacement) < 12 || len(replacement) > 128 {
		return huma.Error422UnprocessableEntity("Password must contain 12..128 bytes")
	}
	var old string
	if e := s.db.QueryRowContext(ctx, "SELECT password_hash FROM operator WHERE id=1").Scan(&old); e != nil {
		return passwordWorkError(e)
	}
	ok, e := s.passwords.verify(ctx, old, current)
	if e != nil {
		return passwordWorkError(e)
	}
	if !ok {
		return huma.Error401Unauthorized("Current password is incorrect")
	}
	hash, e := s.passwords.hash(ctx, replacement)
	if e != nil {
		return passwordWorkError(e)
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return internalError()
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, "UPDATE operator SET password_hash=?,updated_at=? WHERE id=1 AND password_hash=?", hash, time.Now().UTC().Format(time.RFC3339Nano), old)
	if e != nil {
		return internalError()
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return huma.Error409Conflict("Credentials changed; sign in again")
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions"); e == nil {
		e = event(ctx, tx, "password", "Password changed; sessions revoked")
	}
	if e != nil || tx.Commit() != nil {
		return internalError()
	}
	return nil
}

// ResetPassword is a local maintenance operation; the caller must hold platform's directory lock.
func ResetPassword(ctx context.Context, db *sql.DB, password string) error {
	if len(password) < 12 || len(password) > 128 {
		return errors.New("replacement password must contain 12..128 bytes")
	}
	v := newPasswordVerifier()
	hash, e := v.hash(ctx, password)
	if e != nil {
		return e
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, "UPDATE operator SET password_hash=?,updated_at=? WHERE id=1", hash, time.Now().UTC().Format(time.RFC3339Nano))
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return errors.New("operator is not initialized")
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions"); e == nil {
		e = event(ctx, tx, "password_reset", "Password reset locally; sessions revoked")
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}
