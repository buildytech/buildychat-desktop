package serverclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBridgeProxiesServerPathsAndInjectsAuth(t *testing.T) {
	var seenPaths []string
	var seenAuth []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPaths = append(seenPaths, r.URL.Path)
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"upstream\":true,\"path\":\""+r.URL.Path+"\"}")
	}))
	defer upstream.Close()

	bridge, err := New(Config{
		BaseURL: upstream.URL,
		Token:   "secret-desktop-token",
	})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if !bridge.Enabled() {
		t.Fatal("expected bridge to be enabled")
	}

	fallbackHits := 0
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits++
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "embedded:"+r.URL.Path)
	})
	handler := bridge.Middleware(fallback)

	for _, path := range []string{"/v1/capabilities", "/v1/projects", "/mcp", "/runtime/v1/status"} {
		req := httptest.NewRequest(http.MethodGet, "http://desktop.local"+path, nil)
		req.Header.Set("Authorization", "Bearer spoofed-webview-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200", path, rec.Code)
		}
		if got := rec.Body.String(); got != "{\"upstream\":true,\"path\":\""+path+"\"}" {
			t.Fatalf("GET %s: body = %q", path, got)
		}
	}

	if len(seenPaths) != 4 {
		t.Fatalf("upstream saw %d requests, want 4", len(seenPaths))
	}
	for i, auth := range seenAuth {
		if auth != "Bearer secret-desktop-token" {
			t.Fatalf("request %d Authorization = %q, want Bearer secret-desktop-token", i, auth)
		}
	}

	// Non-API paths must still fall through to the embedded frontend handler.
	req := httptest.NewRequest(http.MethodGet, "http://desktop.local/index.html", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "embedded:/index.html" {
		t.Fatalf("GET /index.html: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if fallbackHits != 1 {
		t.Fatalf("fallbackHits = %d, want 1", fallbackHits)
	}
}

func TestBridgeDisabledFallsBackToEmbeddedRuntime(t *testing.T) {
	bridge, err := New(Config{})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if bridge.Enabled() {
		t.Fatal("expected bridge to be disabled when BaseURL is empty")
	}

	called := false
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "embedded-runtime")
	})
	handler := bridge.Middleware(fallback)

	req := httptest.NewRequest(http.MethodGet, "http://desktop.local/runtime/v1/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if !called || rec.Code != http.StatusOK || rec.Body.String() != "embedded-runtime" {
		t.Fatalf("expected fallback to handle /runtime/v1/status: called=%v code=%d body=%q", called, rec.Code, rec.Body.String())
	}
}

func TestBridgeRejectsInvalidURL(t *testing.T) {
	if _, err := New(Config{BaseURL: "ftp://example.com"}); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
	if _, err := New(Config{BaseURL: "http://"}); err == nil {
		t.Fatal("expected error for empty host")
	}
}
