package app

import (
	"context"
	"database/sql"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/mengdebiao/infra-expiry/internal/assets"
	"github.com/mengdebiao/infra-expiry/internal/audit"
	"github.com/mengdebiao/infra-expiry/internal/automation"
	"github.com/mengdebiao/infra-expiry/internal/identity"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"github.com/mengdebiao/infra-expiry/internal/webui"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Application struct {
	Handler    http.Handler
	DB         *sql.DB
	API        huma.API
	Identity   *identity.Service
	Automation *automation.Service
	closeDB    func() error
	cancel     context.CancelFunc
	done       chan struct{}
	once       sync.Once
	closeErr   error
	metrics    *requestMetrics
}

func New(c platform.Config) (*Application, error) { return NewWithContext(context.Background(), c) }
func NewWithContext(parent context.Context, c platform.Config) (*Application, error) {
	c, e := c.Validate()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(parent)
	db, closeDB, e := platform.Open(ctx, c)
	if e != nil {
		cancel()
		return nil, e
	}
	a := &Application{DB: db, closeDB: closeDB, cancel: cancel, metrics: newRequestMetrics()}
	initialized := false
	defer func() {
		if !initialized {
			a.Close()
		}
	}()
	a.Identity, e = identity.New(db, c)
	if e != nil {
		return nil, e
	}
	if e = assets.PruneEvents(ctx, db, time.Now()); e != nil {
		return nil, e
	}
	router := chi.NewRouter()
	router.Use(a.metrics.middleware)
	router.Use(middleware.Recoverer)
	sourceMiddleware, e := audit.Middleware(c.TrustedProxies)
	if e != nil {
		return nil, e
	}
	router.Use(sourceMiddleware)
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			if r.Header.Get("Origin") == c.PublicOrigin {
				w.Header().Set("Access-Control-Allow-Origin", c.PublicOrigin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			w.Header().Add("Vary", "Origin")
			if r.Method == "OPTIONS" {
				if r.Header.Get("Origin") != c.PublicOrigin {
					w.WriteHeader(403)
					return
				}
				w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PATCH,DELETE,OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type,X-CSRF-Token")
				w.WriteHeader(204)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	apiCfg := huma.DefaultConfig("InfraExpiry API", c.Version)
	apiCfg.Info.Description = "域名、SSL 证书与服务器到期管理及提醒"
	apiCfg.Transformers = append([]huma.Transformer{redactErrorValues}, apiCfg.Transformers...)
	api := humachi.New(router, apiCfg)
	identity.Register(api, a.Identity)
	loc, _ := c.BusinessLocation()
	assets.Register(api, db, loc)
	a.Automation, e = automation.New(db, c)
	if e != nil {
		return nil, e
	}
	automation.Register(api, a.Automation)
	a.registerDiagnostics(api)
	if e = a.Automation.Start(ctx); e != nil {
		return nil, e
	}
	a.API = api
	router.Get("/health/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"status":"live"}}`))
	})
	router.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ctx.Err() != nil || db.PingContext(r.Context()) != nil {
			w.WriteHeader(503)
			w.Write([]byte(`{"data":{"status":"unavailable"}}`))
			return
		}
		w.Write([]byte(`{"data":{"status":"ready"}}`))
	})
	huma.Register(api, huma.Operation{OperationID: "version", Method: "GET", Path: "/api/v1/system/version"}, func(_ context.Context, _ *struct{}) (*versionOutput, error) {
		o := &versionOutput{}
		o.Body.Data.Version = c.Version
		return o, nil
	})
	ui := webui.NewHandler(webui.Files)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health/") {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(404)
			w.Write([]byte(`{"title":"Not Found","status":404}`))
			return
		}
		ui.ServeHTTP(w, r)
	})
	a.Handler = router
	a.done = make(chan struct{})
	go func() {
		defer close(a.done)
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case at := <-ticker.C:
				if e := assets.PruneEvents(ctx, db, at); e != nil && ctx.Err() == nil {
					slog.Error("event retention failed", "code", "EVENT_RETENTION_FAILED")
				}
			}
		}
	}()
	initialized = true
	return a, nil
}
func (a *Application) Close() error {
	a.once.Do(func() {
		if a.cancel != nil {
			a.cancel()
		}
		if a.done != nil {
			<-a.done
		}
		if a.Automation != nil {
			a.Automation.Close()
		}
		if a.closeDB != nil {
			a.closeErr = a.closeDB()
		}
	})
	return a.closeErr
}

type versionOutput struct {
	Body struct {
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
}

func redactErrorValues(_ huma.Context, _ string, v any) (any, error) {
	if problem, ok := v.(*huma.ErrorModel); ok {
		for _, detail := range problem.Errors {
			detail.Value = nil
		}
	}
	return v, nil
}
