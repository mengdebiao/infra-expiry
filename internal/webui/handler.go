package webui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type representation struct {
	data []byte
	etag string
}

type staticAsset struct {
	identity    representation
	gzip        *representation
	contentType string
	cache       string
}

type handler struct {
	assets map[string]staticAsset
}

var fingerprint = regexp.MustCompile(`-[A-Za-z0-9_-]{8}\.[^.]+$`)
var qualityValue = regexp.MustCompile(`^(0(\.[0-9]{0,3})?|1(\.0{0,3})?)$`)

// NewHandler serves an immutable build filesystem and falls back to its index
// for client routes. Contents and representation-specific ETags are loaded once.
func NewHandler(files fs.FS) http.Handler {
	h := &handler{assets: make(map[string]staticAsset)}
	fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if name != "." && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || strings.HasSuffix(name, ".gz") {
			return nil
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return nil
		}
		asset := staticAsset{
			identity:    newRepresentation(data),
			contentType: mime.TypeByExtension(path.Ext(name)),
			cache:       "no-cache",
		}
		if asset.contentType == "" {
			asset.contentType = http.DetectContentType(data)
		}
		if strings.HasPrefix(name, "assets/") && fingerprint.MatchString(path.Base(name)) {
			asset.cache = "public, max-age=31536000, immutable"
		}
		if compressed, err := fs.ReadFile(files, name+".gz"); err == nil {
			gz := newRepresentation(compressed)
			asset.gzip = &gz
		}
		h.assets[name] = asset
		return nil
	})
	return h
}

func newRepresentation(data []byte) representation {
	return representation{data: data, etag: fmt.Sprintf(`"%x"`, sha256.Sum256(data))}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept-Encoding")
	name := strings.TrimPrefix(r.URL.Path, "/")
	if r.Method != http.MethodGet && r.Method != http.MethodHead || !safePath(name) {
		http.NotFound(w, r)
		return
	}
	asset, exists := h.assets[name]
	if !exists {
		if strings.HasPrefix(name, "assets/") || strings.HasSuffix(name, ".gz") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		asset, exists = h.assets[name]
		if !exists {
			http.NotFound(w, r)
			return
		}
	}
	gzipQuality, identityQuality := encodingQuality(r.Header.Values("Accept-Encoding"))
	selected := asset.identity
	if asset.gzip != nil && gzipQuality > 0 && gzipQuality >= identityQuality {
		selected = *asset.gzip
		w.Header().Set("Content-Encoding", "gzip")
		// A byte range of a compressed stream is not an independently decodable
		// gzip file. Serve the complete representation, including for multipart
		// ranges, and leave byte-range serving to the identity representation.
		if r.Header.Get("Range") != "" {
			r = r.Clone(r.Context())
			r.Header.Del("Range")
		}
	} else if identityQuality <= 0 {
		http.Error(w, "no acceptable asset encoding", http.StatusNotAcceptable)
		return
	}
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("ETag", selected.etag)
	w.Header().Set("Cache-Control", asset.cache)
	http.ServeContent(assetResponseWriter{ResponseWriter: w, size: len(selected.data)}, r, name, time.Time{}, bytes.NewReader(selected.data))
}

type assetResponseWriter struct {
	http.ResponseWriter
	size int
}

func (w assetResponseWriter) WriteHeader(status int) {
	// ServeContent deliberately omits a length for encoded content. Our gzip
	// bytes are immutable, so their length is known, but only for a full 200
	// response. Failed preconditions must not inherit the asset's headers.
	if status == http.StatusOK {
		w.Header().Set("Content-Length", strconv.Itoa(w.size))
	} else if status >= http.StatusBadRequest {
		w.Header().Del("Content-Length")
		w.Header().Del("Content-Encoding")
	}
	w.ResponseWriter.WriteHeader(status)
}

func safePath(name string) bool {
	if name == "" {
		return true
	}
	if !fs.ValidPath(strings.TrimSuffix(name, "/")) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.Contains(part, `\`) {
			return false
		}
	}
	return true
}

func encodingQuality(headers []string) (gzipQuality, identityQuality float64) {
	qualities := make(map[string]float64)
	for _, value := range headers {
		for _, item := range strings.Split(value, ",") {
			parts := strings.Split(item, ";")
			coding := strings.ToLower(strings.TrimSpace(parts[0]))
			if coding == "" {
				continue
			}
			quality := 1.0
			for _, parameter := range parts[1:] {
				key, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
				if !strings.EqualFold(strings.TrimSpace(key), "q") {
					continue
				}
				value = strings.TrimSpace(value)
				if !found || !qualityValue.MatchString(value) {
					quality = 0
					break
				}
				quality, _ = strconv.ParseFloat(value, 64)
			}
			qualities[coding] = quality
		}
	}
	gzipQuality, exists := qualities["gzip"]
	if !exists {
		gzipQuality = qualities["*"]
	}
	identityQuality, exists = qualities["identity"]
	if !exists {
		identityQuality = 1
		if wildcard, exists := qualities["*"]; exists && wildcard == 0 {
			identityQuality = 0
		}
	}
	return gzipQuality, identityQuality
}
