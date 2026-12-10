package main

import (
	"bytes"
	"context"
	"github.com/mengdebiao/infra-expiry/internal/platform"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthChecksRunningServerWithoutOpeningDatabase(t *testing.T) {
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health/ready" {
			t.Error("wrong health endpoint")
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	cfg := platform.Config{DataDir: "/must-not-open-this-path", Address: strings.TrimPrefix(server.URL, "http://")}
	var out bytes.Buffer
	if e := runWithConfig(context.Background(), cfg, []string{"health"}, &out); e != nil {
		t.Fatal(e)
	}
	if out.String() != "ready\n" {
		t.Fatalf("health command output changed: %q", out.String())
	}
	status = 503
	if e := runWithConfig(context.Background(), cfg, []string{"health"}, &out); e == nil {
		t.Fatal("unready server accepted")
	}
}
