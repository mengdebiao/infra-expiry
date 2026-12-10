package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const scriptBody = "console.log('precompressed application');\n"

func fixtureFiles(t *testing.T) fs.FS {
	t.Helper()
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write([]byte(scriptBody)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"index.html":                  {Data: []byte("<!doctype html><title>Application</title>")},
		"theme.js":                    {Data: []byte("document.documentElement.dataset.theme = 'dark';")},
		"assets/index-Ab12_cdE.js":    {Data: []byte(scriptBody)},
		"assets/index-Ab12_cdE.js.gz": {Data: compressed.Bytes()},
		"assets/readable.js":          {Data: []byte(scriptBody)},
		"assets/.secret":              {Data: []byte("secret")},
	}
}

func request(handler http.Handler, method, target, encoding string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if encoding != "" {
		r.Header.Set("Accept-Encoding", encoding)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestHandlerNegotiatesPrecompressedAssets(t *testing.T) {
	h := NewHandler(fixtureFiles(t))
	w := request(h, http.MethodGet, "/assets/index-Ab12_cdE.js", "gzip")
	if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("status/encoding = %d/%q, want 200/gzip", w.Code, w.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	decoded, err := io.ReadAll(zr)
	if err != nil || string(decoded) != scriptBody {
		t.Fatalf("decoded body = %q, error = %v", decoded, err)
	}
	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Fatalf("Content-Type = %q, want JavaScript", got)
	}
	if got := w.Header().Values("Vary"); !strings.Contains(strings.Join(got, ","), "Accept-Encoding") {
		t.Fatalf("Vary = %v, want Accept-Encoding", got)
	}
}

func TestHandlerEncodingPreferencesAndRefusals(t *testing.T) {
	h := NewHandler(fixtureFiles(t))
	for _, tc := range []struct {
		name, path, accept, encoding string
		status                       int
	}{
		{"absent", "/assets/index-Ab12_cdE.js", "", "", 200},
		{"gzip refused", "/assets/index-Ab12_cdE.js", "gzip;q=0", "", 200},
		{"explicit refusal beats wildcard", "/assets/index-Ab12_cdE.js", "gzip;q=0, *;q=1", "", 200},
		{"identity preferred", "/assets/index-Ab12_cdE.js", "gzip;q=0.2, identity;q=0.8", "", 200},
		{"gzip preferred", "/assets/index-Ab12_cdE.js", "gzip;q=0.8, identity;q=0.2", "gzip", 200},
		{"identity refused", "/assets/index-Ab12_cdE.js", "gzip, identity;q=0", "gzip", 200},
		{"wildcard", "/assets/index-Ab12_cdE.js", "*;q=1, identity;q=0", "gzip", 200},
		{"specific beats wildcard refusal", "/assets/index-Ab12_cdE.js", "gzip, *;q=0", "gzip", 200},
		{"wildcard refuses all", "/assets/index-Ab12_cdE.js", "*;q=0", "", 406},
		{"both refused", "/assets/index-Ab12_cdE.js", "gzip;q=0, identity;q=0", "", 406},
		{"unsupported encoding", "/assets/index-Ab12_cdE.js", "br, identity;q=0", "", 406},
		{"no gzip sidecar", "/theme.js", "gzip", "", 200},
		{"missing acceptable representation", "/theme.js", "gzip, identity;q=0", "", 406},
		{"invalid q", "/assets/index-Ab12_cdE.js", "gzip;q=wrong", "", 200},
		{"out of range q", "/assets/index-Ab12_cdE.js", "gzip;q=1.1", "", 200},
		{"case insensitive token", "/assets/index-Ab12_cdE.js", "GZip; Q=1", "gzip", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(h, http.MethodGet, tc.path, tc.accept)
			if w.Code != tc.status || w.Header().Get("Content-Encoding") != tc.encoding {
				t.Fatalf("status/encoding = %d/%q, want %d/%q", w.Code, w.Header().Get("Content-Encoding"), tc.status, tc.encoding)
			}
			if tc.status == 200 && tc.encoding == "" && tc.path != "/theme.js" && w.Body.String() != scriptBody {
				t.Fatalf("identity body = %q", w.Body.String())
			}
		})
	}
}

func TestHandlerCachePolicyAndRevalidation(t *testing.T) {
	h := NewHandler(fixtureFiles(t))
	for _, tc := range []struct{ path, cache string }{
		{"/assets/index-Ab12_cdE.js", "public, max-age=31536000, immutable"},
		{"/assets/readable.js", "no-cache"},
		{"/theme.js", "no-cache"},
		{"/index.html", "no-cache"},
		{"/groups/42", "no-cache"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := request(h, http.MethodGet, tc.path, "")
			if w.Code != 200 || w.Header().Get("Cache-Control") != tc.cache {
				t.Fatalf("status/cache = %d/%q, want 200/%q", w.Code, w.Header().Get("Cache-Control"), tc.cache)
			}
			etag := w.Header().Get("ETag")
			if etag == "" {
				t.Fatal("ETag missing")
			}
			r := httptest.NewRequest(http.MethodGet, tc.path, nil)
			r.Header.Set("If-None-Match", etag)
			cached := httptest.NewRecorder()
			h.ServeHTTP(cached, r)
			if cached.Code != 304 || cached.Body.Len() != 0 || cached.Header().Get("ETag") != etag {
				t.Fatalf("revalidation status/body/ETag = %d/%q/%q", cached.Code, cached.Body.String(), cached.Header().Get("ETag"))
			}
		})
	}
	identity := request(h, http.MethodGet, "/assets/index-Ab12_cdE.js", "")
	compressed := request(h, http.MethodGet, "/assets/index-Ab12_cdE.js", "gzip")
	if identity.Header().Get("ETag") == compressed.Header().Get("ETag") {
		t.Fatal("identity and gzip must have distinct strong ETags")
	}
	r := httptest.NewRequest(http.MethodGet, "/assets/index-Ab12_cdE.js", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	r.Header.Set("If-None-Match", identity.Header().Get("ETag"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("identity ETag must not validate gzip: status/encoding = %d/%q", w.Code, w.Header().Get("Content-Encoding"))
	}
	r.Header.Set("If-None-Match", compressed.Header().Get("ETag"))
	w = httptest.NewRecorder()
	w.Header().Add("Vary", "Origin")
	h.ServeHTTP(w, r)
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != compressed.Header().Get("ETag") {
		t.Fatalf("gzip revalidation status/body/ETag = %d/%q/%q", w.Code, w.Body.String(), w.Header().Get("ETag"))
	}
	if vary := strings.Join(w.Header().Values("Vary"), ","); !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Accept-Encoding") {
		t.Fatalf("gzip revalidation Vary = %q, want Origin and Accept-Encoding", vary)
	}
}

func TestHandlerHEADAndRange(t *testing.T) {
	h := NewHandler(fixtureFiles(t))
	for _, encoding := range []string{"", "gzip"} {
		get := request(h, http.MethodGet, "/assets/index-Ab12_cdE.js", encoding)
		head := request(h, http.MethodHead, "/assets/index-Ab12_cdE.js", encoding)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Fatalf("HEAD status/body/length = %d/%d/%q", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
		}
		for _, key := range []string{"Content-Length", "Content-Encoding", "Content-Type", "ETag", "Cache-Control"} {
			if head.Header().Get(key) != get.Header().Get(key) {
				t.Fatalf("HEAD %s = %q, GET = %q", key, head.Header().Get(key), get.Header().Get(key))
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/assets/index-Ab12_cdE.js", nil)
	r.Header.Set("Range", "bytes=0-6")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "console" || w.Header().Get("Content-Range") == "" {
		t.Fatalf("range status/body = %d/%q", w.Code, w.Body.String())
	}
	r.Header.Set("Accept-Encoding", "gzip, identity;q=0")
	r.Header.Set("Range", "bytes=0-6,10-15")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Content-Range") != "" {
		t.Fatalf("gzip range status/encoding/range = %d/%q/%q", w.Code, w.Header().Get("Content-Encoding"), w.Header().Get("Content-Range"))
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || string(decoded) != scriptBody {
		t.Fatalf("gzip range response must contain a complete representation: %q, %v", decoded, err)
	}
	head := request(h, http.MethodHead, "/groups", "")
	if head.Code != 200 || head.Body.Len() != 0 || !strings.HasPrefix(head.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("SPA HEAD status/body/type = %d/%q/%q", head.Code, head.Body.String(), head.Header().Get("Content-Type"))
	}
}

func TestHandlerFailedPreconditionHasEmptyReadableBody(t *testing.T) {
	server := httptest.NewServer(NewHandler(fixtureFiles(t)))
	defer server.Close()
	for _, encoding := range []string{"identity", "gzip"} {
		t.Run(encoding, func(t *testing.T) {
			r, err := http.NewRequest(http.MethodGet, server.URL+"/assets/index-Ab12_cdE.js", nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Accept-Encoding", encoding)
			r.Header.Set("If-Match", `"stale-build"`)
			response, err := server.Client().Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if response.StatusCode != http.StatusPreconditionFailed || err != nil || len(body) != 0 {
				t.Fatalf("status/body/error = %d/%q/%v, want 412/empty/nil", response.StatusCode, body, err)
			}
			if response.Header.Get("Content-Encoding") != "" || response.ContentLength != 0 {
				t.Fatalf("empty response encoding/length = %q/%d", response.Header.Get("Content-Encoding"), response.ContentLength)
			}
		})
	}
}

func TestHandlerRejectsUnsafePathsAndMissingAssets(t *testing.T) {
	h := NewHandler(fixtureFiles(t))
	for _, path := range []string{
		"/assets/missing.js", "/assets/", "/assets/.secret", "/assets/../theme.js",
		"/assets/%2e%2e/theme.js", "//theme.js", "/assets/index-Ab12_cdE.js.gz",
	} {
		t.Run(path, func(t *testing.T) {
			w := request(h, http.MethodGet, path, "gzip")
			if w.Code != 404 || strings.Contains(w.Body.String(), "Application") {
				t.Fatalf("unsafe/missing path status/body = %d/%q", w.Code, w.Body.String())
			}
		})
	}
	for _, path := range []string{"/", "/groups", "/groups/", "/assets/42/details"} {
		w := request(h, http.MethodGet, path, "")
		want := 200
		if strings.HasPrefix(path, "/assets/") {
			want = 404
		}
		if w.Code != want {
			t.Fatalf("%s status = %d, want %d", path, w.Code, want)
		}
	}
	w := request(h, http.MethodPost, "/theme.js", "")
	if w.Code != 404 {
		t.Fatalf("POST status = %d, want 404", w.Code)
	}
}
