package app

import (
	"context"
	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/mengdebiao/infra-expiry/internal/automation"
	"github.com/mengdebiao/infra-expiry/internal/identity"
	"net/http"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

var durationBounds = [...]float64{5, 10, 25, 50, 100, 250, 500, 1000, 5000}

type routeMeasurement struct {
	Method          string   `json:"method"`
	Route           string   `json:"route"`
	Requests        uint64   `json:"requests"`
	ClientErrors    uint64   `json:"client_errors"`
	ServerErrors    uint64   `json:"server_errors"`
	MeanMS          float64  `json:"mean_ms"`
	MaxMS           float64  `json:"max_ms"`
	DurationBuckets []uint64 `json:"duration_buckets"`
	totalMS         float64
}
type requestMetrics struct {
	mu      sync.Mutex
	routes  map[string]*routeMeasurement
	started time.Time
}

func newRequestMetrics() *requestMetrics {
	return &requestMetrics{routes: map[string]*routeMeasurement{}, started: time.Now()}
}
func (m *requestMetrics) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		defer func() {
			route := chi.RouteContext(r.Context()).RoutePattern()
			if route == "" {
				if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health/") {
					route = "unmatched"
				} else {
					route = "/web/*"
				}
			}
			method := r.Method
			switch method {
			case "GET", "HEAD", "POST", "PATCH", "DELETE", "OPTIONS":
			default:
				method = "OTHER"
			}
			status := wrapped.Status()
			if status == 0 {
				status = 200
			}
			m.record(method, route, status, time.Since(started))
		}()
		next.ServeHTTP(wrapped, r)
	})
}
func (m *requestMetrics) record(method, route string, status int, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := method + " " + route
	if _, ok := m.routes[key]; !ok && len(m.routes) >= 128 {
		method, route, key = "OTHER", "other", "OTHER other"
	}
	value := m.routes[key]
	if value == nil {
		value = &routeMeasurement{Method: method, Route: route, DurationBuckets: make([]uint64, len(durationBounds)+1)}
		m.routes[key] = value
	}
	ms := float64(elapsed.Microseconds()) / 1000
	value.Requests++
	if status >= 500 {
		value.ServerErrors++
	} else if status >= 400 {
		value.ClientErrors++
	}
	value.totalMS += ms
	value.MeanMS = value.totalMS / float64(value.Requests)
	value.MaxMS = max(value.MaxMS, ms)
	bucket := len(durationBounds)
	for i, bound := range durationBounds {
		if ms <= bound {
			bucket = i
			break
		}
	}
	value.DurationBuckets[bucket]++
}
func (m *requestMetrics) snapshot() []routeMeasurement {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]routeMeasurement, 0, len(m.routes))
	for _, value := range m.routes {
		copy := *value
		copy.DurationBuckets = append([]uint64(nil), value.DurationBuckets...)
		out = append(out, copy)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Route+out[i].Method < out[j].Route+out[j].Method })
	return out
}

type diagnosticsOutput struct {
	Body struct {
		Data map[string]any `json:"data"`
	}
}
type systemStatusOutput struct {
	Body struct {
		Data automation.SystemStatus `json:"data"`
	}
}

func (a *Application) registerDiagnostics(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "system-status", Method: "GET", Path: "/api/v1/system/status"}, func(ctx context.Context, _ *struct{}) (*systemStatusOutput, error) {
		if _, e := identity.Require(ctx); e != nil {
			return nil, e
		}
		status, e := a.Automation.SystemStatus(ctx)
		if e != nil {
			return nil, huma.Error500InternalServerError("System status could not be collected")
		}
		o := &systemStatusOutput{}
		o.Body.Data = status
		return o, nil
	})
	huma.Register(api, huma.Operation{OperationID: "system-diagnostics", Method: "GET", Path: "/api/v1/system/diagnostics"}, func(ctx context.Context, _ *struct{}) (*diagnosticsOutput, error) {
		if _, e := identity.Require(ctx); e != nil {
			return nil, e
		}
		task, e := a.Automation.Diagnostics(ctx)
		if e != nil {
			return nil, huma.Error500InternalServerError("Diagnostics could not be collected")
		}
		db := a.DB.Stats()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		o := &diagnosticsOutput{}
		status := task["status"]
		delete(task, "status")
		o.Body.Data = map[string]any{
			"status":    status,
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "uptime_seconds": time.Since(a.metrics.started).Seconds(),
			"http": a.metrics.snapshot(), "duration_bucket_upper_ms": durationBounds,
			"database":   map[string]any{"max_open_connections": db.MaxOpenConnections, "open_connections": db.OpenConnections, "in_use": db.InUse, "idle": db.Idle, "wait_count": db.WaitCount, "wait_duration_ms": float64(db.WaitDuration.Microseconds()) / 1000},
			"go_runtime": map[string]any{"heap_alloc_bytes": mem.HeapAlloc, "heap_in_use_bytes": mem.HeapInuse, "goroutines": runtime.NumGoroutine(), "gc_cycles": mem.NumGC, "memory_limit_bytes": debug.SetMemoryLimit(-1)},
			"automation": task,
		}
		return o, nil
	})
}
