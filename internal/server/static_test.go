package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStaticServesPWAFiles(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html>")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Docklet"}`)},
		"sw.js":                {Data: []byte("self.addEventListener('fetch', () => {});")},
		"offline.html":         {Data: []byte("<!doctype html>offline")},
		"icons/icon-192.png":   {Data: []byte("\x89PNG\r\n\x1a\n")},
	}
	h := staticHandler(dist)
	for path, want := range map[string]string{
		"/manifest.webmanifest": "application/manifest+json",
		"/sw.js":                "text/javascript",
		"/offline.html":         "text/html",
		"/icons/icon-192.png":   "image/png",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if ct := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || !strings.HasPrefix(ct, want) {
			t.Errorf("%s: %d %q, want 200 %s", path, rec.Code, ct, want)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/icons/missing.png", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing icon: %d, want 404", rec.Code)
	}
}
