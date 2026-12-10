package identity

import (
	"context"
	"errors"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

func TestBootstrapPasswordIsRequiredAndNotReapplied(t *testing.T) {
	cfg := platform.Config{DataDir: t.TempDir()}
	db, closeDB, e := platform.Open(context.Background(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer closeDB()
	if _, e = New(db, cfg); e == nil {
		t.Fatal("implicit initial password accepted")
	}
	cfg.OperatorUsername = "owner"
	cfg.OperatorPassword = "initial-password-123"
	s, e := New(db, cfg)
	if e != nil {
		t.Fatal(e)
	}
	auth, token, e := s.login(context.Background(), "owner", "initial-password-123")
	if e != nil {
		t.Fatal(e)
	}
	var hash string
	if e = db.QueryRow("SELECT token_hash FROM sessions").Scan(&hash); e != nil {
		t.Fatal(e)
	}
	if hash == token || len(hash) != 64 {
		t.Fatal("session stored in clear text")
	}
	if auth.User.Username != "owner" {
		t.Fatal(auth)
	}
	cfg.OperatorPassword = "new-environment-password"
	s, e = New(db, cfg)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.login(context.Background(), "owner", "new-environment-password"); e == nil {
		t.Fatal("restart reapplied bootstrap secret")
	}
	if _, _, e = s.login(context.Background(), "owner", "initial-password-123"); e != nil {
		t.Fatal(e)
	}
	s.cfg.CookieSecure = true
	if cookie := s.cookie(token, auth.AbsoluteExpires); !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "Secure") || !strings.Contains(cookie, "SameSite=Lax") {
		t.Fatal(cookie)
	}
}

func TestStartupUsesOnlyRequiredPasswordHash(t *testing.T) {
	if scenario := os.Getenv("IDENTITY_STARTUP_MEMORY_CASE"); scenario != "" {
		cfg := platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "initial-password-123"}
		db, closeDB, e := platform.Open(context.Background(), cfg)
		if e != nil {
			t.Fatal(e)
		}
		defer closeDB()
		budget := uint64(80 * 1024 * 1024)
		if scenario == "existing" {
			// Startup needs the existing row, without performing password work.
			_, e = db.Exec("INSERT INTO operator(id,username,password_hash,created_at,updated_at) VALUES(1,'owner',?,'2026-12-10T00:00:00Z','2026-12-10T00:00:00Z')", "$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0c2FsdA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
			if e != nil {
				t.Fatal(e)
			}
			budget = 1024 * 1024
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, e = New(db, cfg)
		runtime.ReadMemStats(&after)
		if e != nil {
			t.Fatal(e)
		}
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > budget {
			t.Fatalf("%s startup allocated %d bytes, budget %d; unnecessary password hash", scenario, allocated, budget)
		}
		return
	}
	for _, scenario := range []string{"existing", "initial"} {
		t.Run(scenario, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestStartupUsesOnlyRequiredPasswordHash$")
			cmd.Env = append(os.Environ(), "IDENTITY_STARTUP_MEMORY_CASE="+scenario)
			if output, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("startup allocation check failed: %v\n%s", e, output)
			}
		})
	}
}

func TestServiceSerializesPasswordWork(t *testing.T) {
	s := newIdentityTestService(t)
	s.passwords.slots <- struct{}{}
	defer func() { <-s.passwords.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, _, e := s.login(ctx, "owner", "initial-password-123"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("login ran password work alongside an occupied worker: %v", e)
	}
}

func TestPasswordRequestsPreserveCancellation(t *testing.T) {
	s := newIdentityTestService(t)
	for range cap(s.passwords.slots) {
		s.passwords.slots <- struct{}{}
		defer func() { <-s.passwords.slots }()
	}
	for _, operation := range []string{"login", "unknown-login", "change-password"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			var e error
			switch operation {
			case "login":
				_, _, e = s.login(ctx, "owner", "initial-password-123")
			case "unknown-login":
				_, _, e = s.login(ctx, "unknown", "initial-password-123")
			case "change-password":
				ctx = context.WithValue(ctx, sessionKey{}, session{User: User{Username: "owner"}})
				e = s.changePassword(ctx, "initial-password-123", "replacement-password-123")
			}
			if !errors.Is(e, context.DeadlineExceeded) {
				t.Fatalf("%s lost request cancellation: %v", operation, e)
			}
		})
	}
}

func TestPasswordRequestsPreservePreCanceledContext(t *testing.T) {
	s := newIdentityTestService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e := s.login(ctx, "owner", "initial-password-123"); !errors.Is(e, context.Canceled) {
		t.Fatalf("login lost a canceled context before admission: %v", e)
	}
	ctx = context.WithValue(ctx, sessionKey{}, session{User: User{Username: "owner"}})
	if e := s.changePassword(ctx, "initial-password-123", "replacement-password-123"); !errors.Is(e, context.Canceled) {
		t.Fatalf("password change lost a canceled context before admission: %v", e)
	}
}

func TestPasswordChangeOverloadReturns429(t *testing.T) {
	s := newIdentityTestService(t)
	s.passwords.slots <- struct{}{}
	defer func() { <-s.passwords.slots }()
	stop := queuePasswordWaiter(t, s.passwords)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	ctx = context.WithValue(ctx, sessionKey{}, session{User: User{Username: "owner"}})
	e := s.changePassword(ctx, "initial-password-123", "replacement-password-123")
	var status interface{ GetStatus() int }
	if !errors.As(e, &status) || status.GetStatus() != http.StatusTooManyRequests {
		t.Fatalf("overloaded password change did not return 429: %v", e)
	}
}

func TestLoginOverloadReturns429(t *testing.T) {
	s := newIdentityTestService(t)
	for range cap(s.passwords.slots) {
		s.passwords.slots <- struct{}{}
		defer func() { <-s.passwords.slots }()
	}
	stop := queuePasswordWaiter(t, s.passwords)
	defer stop()
	router := chi.NewRouter()
	Register(humachi.New(router, huma.DefaultConfig("identity-test", "1")), s)
	for _, username := range []string{"owner", "unknown"} {
		t.Run(username, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"`+username+`","password":"initial-password-123"}`)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", s.cfg.PublicOrigin)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != http.StatusTooManyRequests {
				t.Fatalf("overloaded login status = %d; want 429", response.Code)
			}
			if response.Header().Get("Set-Cookie") != "" {
				t.Fatal("overloaded login issued a session cookie")
			}
		})
	}
}

func TestUnknownUsernameCannotUseOperatorPassword(t *testing.T) {
	s := newIdentityTestService(t)
	for _, credentials := range [][2]string{{"unknown", "initial-password-123"}, {"owner", "wrong-test-password"}} {
		_, token, e := s.login(context.Background(), credentials[0], credentials[1])
		var status interface{ GetStatus() int }
		if !errors.As(e, &status) || status.GetStatus() != http.StatusUnauthorized || e.Error() != "Invalid username or password" || token != "" {
			t.Fatalf("invalid credentials response differed: %v", e)
		}
	}
	var count int
	if e := s.db.QueryRow("SELECT count(*) FROM sessions").Scan(&count); e != nil || count != 0 {
		t.Fatalf("invalid credentials created a session: count=%d error=%v", count, e)
	}
}

func newIdentityTestService(t *testing.T) *Service {
	t.Helper()
	cfg := platform.Config{DataDir: t.TempDir(), OperatorUsername: "owner", OperatorPassword: "initial-password-123"}
	db, closeDB, e := platform.Open(context.Background(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := closeDB(); e != nil {
			t.Error(e)
		}
	})
	s, e := New(db, cfg)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
