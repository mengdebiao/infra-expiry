package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

func identityRouter(s *Service) http.Handler {
	router := chi.NewRouter()
	Register(humachi.New(router, huma.DefaultConfig("session-test", "1")), s)
	return router
}

func sessionRequest(router http.Handler, method, path, token, origin, csrf string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	out := httptest.NewRecorder()
	router.ServeHTTP(out, req)
	return out
}

func seedSession(t *testing.T, s *Service, created, expires time.Time) string {
	t.Helper()
	token, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec("INSERT INTO sessions(token_hash,created_at,expires_at) VALUES(?,?,?)", tokenDigest(token), created.UTC().Format(time.RFC3339Nano), expires.UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestLoginIssuesThreeDaySession(t *testing.T) {
	s := newIdentityTestService(t)
	before := time.Now().UTC()
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"owner","password":"initial-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.cfg.PublicOrigin)
	response := httptest.NewRecorder()
	identityRouter(s).ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var body struct {
		Data Auth `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	a := body.Data
	if a.Expires.Before(before.Add(72*time.Hour)) || a.Expires.After(time.Now().UTC().Add(72*time.Hour)) {
		t.Fatalf("login expires at %s, want 72 hours after login", a.Expires)
	}
	if !a.AbsoluteExpires.Equal(a.Expires.Add(96 * time.Hour)) {
		t.Fatal("login did not retain the original seven-day deadline")
	}
	cookie := response.Result().Cookies()[0]
	if cookie.MaxAge < 604798 || cookie.MaxAge > 604800 || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("incorrect persistent session cookie: %+v", cookie)
	}
	if !cookie.Expires.Equal(a.AbsoluteExpires.Truncate(time.Second)) {
		t.Fatal("Cookie must end at the absolute deadline")
	}
}

func TestSessionActivityRenewsWithinSevenDayLimit(t *testing.T) {
	s := newIdentityTestService(t)
	s.cfg.CookieSecure = true
	router := identityRouter(s)
	for _, tc := range []struct {
		name           string
		age, remaining time.Duration
	}{
		{"extends recent activity by three days", 48 * time.Hour, 72 * time.Hour},
		{"caps renewal at original seven day deadline", 144 * time.Hour, 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			created := now.Add(-tc.age)
			token := seedSession(t, s, created, now.Add(time.Hour))
			out := sessionRequest(router, "POST", "/api/v1/auth/activity", token, s.cfg.PublicOrigin, csrfToken(token))
			if out.Code != 200 {
				t.Fatalf("activity status = %d: %s", out.Code, out.Body.String())
			}
			var body struct {
				Data Auth `json:"data"`
			}
			if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if delta := body.Data.Expires.Sub(now.Add(tc.remaining)); delta < 0 || delta > 2*time.Second {
				t.Fatalf("renewal expires at %s; wanted %s", body.Data.Expires, now.Add(tc.remaining))
			}
			if body.Data.Expires.After(created.Add(168 * time.Hour)) {
				t.Fatal("renewal exceeded the original absolute deadline")
			}
			if !body.Data.AbsoluteExpires.Equal(created.Add(168 * time.Hour)) {
				t.Fatal("activity moved the original absolute deadline")
			}
			cookies := out.Result().Cookies()
			if len(cookies) != 0 {
				t.Fatalf("activity must not overwrite a shared browser Cookie; got %d", len(cookies))
			}
			var savedCreated, savedExpires string
			if err := s.db.QueryRow("SELECT created_at,expires_at FROM sessions WHERE token_hash=?", tokenDigest(token)).Scan(&savedCreated, &savedExpires); err != nil {
				t.Fatal(err)
			}
			if savedCreated != created.Format(time.RFC3339Nano) || savedExpires != body.Data.Expires.Format(time.RFC3339Nano) || body.Data.CSRFToken != csrfToken(token) {
				t.Fatal("renewal changed session identity or did not persist its expiry")
			}
		})
	}
}

func TestDelayedActivityCannotOverwriteAnotherTabsLoginCookie(t *testing.T) {
	s := newIdentityTestService(t)
	router := identityRouter(s)
	now := time.Now().UTC()
	oldToken := seedSession(t, s, now, now.Add(time.Hour))
	// The old tab's response has completed on the server but arrives after a new login.
	late := sessionRequest(router, "POST", "/api/v1/auth/activity", oldToken, s.cfg.PublicOrigin, csrfToken(oldToken))
	if late.Code != 200 {
		t.Fatal(late.Code, late.Body.String())
	}
	if _, err := s.db.Exec("DELETE FROM sessions WHERE token_hash=?", tokenDigest(oldToken)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"owner","password":"initial-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.cfg.PublicOrigin)
	fresh := httptest.NewRecorder()
	router.ServeHTTP(fresh, req)
	if fresh.Code != 200 {
		t.Fatal(fresh.Code, fresh.Body.String())
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := url.Parse(s.cfg.PublicOrigin)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(origin, fresh.Result().Cookies())
	jar.SetCookies(origin, late.Result().Cookies())
	cookies := jar.Cookies(origin)
	if len(cookies) != 1 || cookies[0].Value != fresh.Result().Cookies()[0].Value {
		t.Fatal("a delayed activity response replaced the shared browser's new Cookie")
	}
	p, err := s.authenticate(context.Background(), cookies[0].Value)
	if err != nil {
		t.Fatalf("a delayed activity response lost the new login: %v", err)
	}
	var body struct {
		Data Auth `json:"data"`
	}
	if err := json.Unmarshal(fresh.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if p.CSRF != body.Data.CSRFToken {
		t.Fatal("new login Cookie no longer matches the new tab's CSRF token")
	}
}

func TestSessionActivityRejectsExpiredAndRevokedSessions(t *testing.T) {
	s := newIdentityTestService(t)
	router := identityRouter(s)
	for _, tc := range []struct {
		name           string
		age, remaining time.Duration
	}{
		{"idle expiry", 96 * time.Hour, -time.Second},
		{"absolute expiry despite a future sliding expiry", 168*time.Hour + time.Second, time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			token := seedSession(t, s, now.Add(-tc.age), now.Add(tc.remaining))
			for _, endpoint := range []struct{ method, path string }{{"GET", "/api/v1/auth/me"}, {"POST", "/api/v1/auth/activity"}} {
				out := sessionRequest(router, endpoint.method, endpoint.path, token, s.cfg.PublicOrigin, csrfToken(token))
				if out.Code != 401 || out.Header().Get("Set-Cookie") != "" {
					t.Fatalf("expired session accepted by %s: %d %s", endpoint.path, out.Code, out.Body.String())
				}
			}
		})
	}
	t.Run("logout revokes only the current session", func(t *testing.T) {
		now := time.Now().UTC()
		token := seedSession(t, s, now, now.Add(time.Hour))
		other := seedSession(t, s, now, now.Add(time.Hour))
		out := sessionRequest(router, "POST", "/api/v1/auth/logout", token, s.cfg.PublicOrigin, csrfToken(token))
		if out.Code != 200 {
			t.Fatal(out.Code, out.Body.String())
		}
		out = sessionRequest(router, "POST", "/api/v1/auth/activity", token, s.cfg.PublicOrigin, csrfToken(token))
		if out.Code != 401 {
			t.Fatalf("logout session resurrected: %d", out.Code)
		}
		out = sessionRequest(router, "POST", "/api/v1/auth/activity", other, s.cfg.PublicOrigin, csrfToken(other))
		if out.Code != 200 {
			t.Fatalf("logout revoked another device: %d", out.Code)
		}
	})
	t.Run("password reset revokes all sessions", func(t *testing.T) {
		now := time.Now().UTC()
		tokens := []string{seedSession(t, s, now, now.Add(time.Hour)), seedSession(t, s, now, now.Add(time.Hour))}
		if err := ResetPassword(context.Background(), s.db, "replacement-password-123"); err != nil {
			t.Fatal(err)
		}
		for _, token := range tokens {
			out := sessionRequest(router, "POST", "/api/v1/auth/activity", token, s.cfg.PublicOrigin, csrfToken(token))
			if out.Code != 401 {
				t.Fatalf("reset session resurrected: %d", out.Code)
			}
		}
	})
}

func TestBackgroundRequestsAndRejectedActivityDoNotRenew(t *testing.T) {
	s := newIdentityTestService(t)
	router := identityRouter(s)
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	token := seedSession(t, s, now.Add(-48*time.Hour), expires)
	for _, tc := range []struct {
		method, origin, csrf string
		status               int
	}{
		{"GET", "", "", 200},
		{"POST", "https://other.example", csrfToken(token), 403},
		{"POST", "", csrfToken(token), 403},
		{"POST", s.cfg.PublicOrigin, "wrong-csrf", 403},
	} {
		path := "/api/v1/auth/activity"
		if tc.method == "GET" {
			path = "/api/v1/auth/me"
		}
		out := sessionRequest(router, tc.method, path, token, tc.origin, tc.csrf)
		if out.Code != tc.status || out.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unexpected renewal for %s: %d %s", path, out.Code, out.Body.String())
		}
		var saved string
		if err := s.db.QueryRow("SELECT expires_at FROM sessions WHERE token_hash=?", tokenDigest(token)).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved != expires.Format(time.RFC3339Nano) {
			t.Fatal("background or rejected request extended the session")
		}
	}
}

func TestActivityRechecksSessionAfterAnEarlierAuthentication(t *testing.T) {
	s := newIdentityTestService(t)
	for _, action := range []string{"revoke", "expire"} {
		t.Run(action, func(t *testing.T) {
			now := time.Now().UTC()
			token := seedSession(t, s, now, now.Add(time.Hour))
			principal, err := s.authenticate(context.Background(), token)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(context.Background(), sessionKey{}, principal)
			if action == "revoke" {
				_, err = s.db.Exec("DELETE FROM sessions WHERE token_hash=?", tokenDigest(token))
			} else {
				_, err = s.db.Exec("UPDATE sessions SET expires_at=? WHERE token_hash=?", now.Add(-time.Second).Format(time.RFC3339Nano), tokenDigest(token))
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.recordActivity(ctx, token)
			status, ok := err.(interface{ GetStatus() int })
			if !ok || status.GetStatus() != 401 {
				t.Fatalf("stale authentication renewed %s session: %v", action, err)
			}
		})
	}
}

func TestConcurrentActivityPreservesLatestExpiryAndOriginalDeadline(t *testing.T) {
	s := newIdentityTestService(t)
	now := time.Now().UTC()
	created := now.Add(-96 * time.Hour)
	token := seedSession(t, s, created, now.Add(time.Hour))
	var workers sync.WaitGroup
	results := make(chan Auth, 8)
	errors := make(chan error, 8)
	for i := 0; i < 8; i++ {
		workers.Go(func() {
			a, err := s.recordActivity(context.Background(), token)
			if err != nil {
				errors <- err
				return
			}
			results <- a
		})
	}
	workers.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	var saved string
	if err := s.db.QueryRow("SELECT expires_at FROM sessions WHERE token_hash=?", tokenDigest(token)).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	latest, err := time.Parse(time.RFC3339Nano, saved)
	if err != nil {
		t.Fatal(err)
	}
	if !latest.Equal(created.Add(168 * time.Hour)) {
		t.Fatal("concurrent activity changed the absolute deadline")
	}
	for result := range results {
		if result.Expires.After(latest) {
			t.Fatal("an older concurrent write shortened the expiry")
		}
	}
}
