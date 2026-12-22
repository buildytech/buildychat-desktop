// Package serverclient provides an optional HTTP reverse-proxy bridge from the
// desktop shell to an external or sidecar buildytech/server instance.
//
// When BUILDY_SERVER_URL is unset, the bridge is a no-op and requests fall
// through to the embedded in-process runtime. When set, /v1/*, /mcp, and
// /runtime/v1/* are forwarded over HTTP with optional bearer authentication
// without exposing any token to the webview or logs.
package serverclient

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
)

const (
	// EnvServerURL configures the base URL of a buildytech/server instance.
	EnvServerURL = "BUILDY_SERVER_URL"
	// EnvServerToken configures an optional bearer token for BUILDY_SERVER_URL.
	EnvServerToken = "BUILDY_SERVER_TOKEN"
)

// Config holds the HTTP connection settings for an external buildytech/server.
type Config struct {
	BaseURL string
	Token   string
}

// ConfigFromEnv reads BUILDY_SERVER_URL and BUILDY_SERVER_TOKEN from the environment.
func ConfigFromEnv() Config {
	return Config{
		BaseURL: strings.TrimSpace(os.Getenv(EnvServerURL)),
		Token:   strings.TrimSpace(os.Getenv(EnvServerToken)),
	}
}

// Bridge forwards buildytech/server API paths over HTTP when enabled.
type Bridge struct {
	target *url.URL
	proxy  *httputil.ReverseProxy
}

// New constructs a Bridge. An empty BaseURL returns a disabled pass-through Bridge.
func New(cfg Config) (*Bridge, error) {
	rawURL := strings.TrimSpace(cfg.BaseURL)
	if rawURL == "" {
		return &Bridge{}, nil
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %w", EnvServerURL, err)
	}
	if (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("invalid %s: expected http(s) URL with host", EnvServerURL)
	}
	token := strings.TrimSpace(cfg.Token)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization")
			if token != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+token)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("{\"error\":\"buildy server unavailable\"}\n"))
		},
	}
	return &Bridge{target: target, proxy: rp}, nil
}

// Enabled reports whether the bridge is configured to proxy to an external server.
func (b *Bridge) Enabled() bool {
	return b != nil && b.proxy != nil
}

// ShouldProxyPath reports whether a request path belongs to the buildytech/server HTTP surface.
func ShouldProxyPath(path string) bool {
	return path == "/v1" ||
		strings.HasPrefix(path, "/v1/") ||
		path == "/mcp" ||
		strings.HasPrefix(path, "/mcp/") ||
		path == "/runtime/v1" ||
		strings.HasPrefix(path, "/runtime/v1/")
}

// Middleware forwards /v1/*, /mcp, and /runtime/v1/* to the configured server
// and passes all other requests (or all requests when disabled) to next.
func (b *Bridge) Middleware(next http.Handler) http.Handler {
	if !b.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ShouldProxyPath(r.URL.Path) {
			b.proxy.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
