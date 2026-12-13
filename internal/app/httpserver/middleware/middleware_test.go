package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestResolveAllowedOrigin(t *testing.T) {
	got := resolveAllowedOrigin("https://example.com", []string{"*"}, false)
	if got != "*" {
		t.Fatalf("wildcard without credentials should return *, got %s", got)
	}

	got = resolveAllowedOrigin("https://example.com", []string{"*"}, true)
	if got != "" {
		t.Fatalf("wildcard must not authorize credentialed requests, got %s", got)
	}

	got = resolveAllowedOrigin("https://a.example.com", []string{"https://a.example.com", "https://b.example.com"}, false)
	if got != "https://a.example.com" {
		t.Fatalf("allow-list should return matched origin, got %s", got)
	}

	got = resolveAllowedOrigin("https://x.example.com", []string{"https://a.example.com"}, false)
	if got != "" {
		t.Fatalf("unmatched origin should be empty, got %s", got)
	}
}

func TestRequestIDMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(RequestIDMiddleware())
	r.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"request_id": getRequestID(c)})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(requestIDHeader, "req-123")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	if w.Header().Get(requestIDHeader) != "req-123" {
		t.Fatalf("response request id want req-123 got %s", w.Header().Get(requestIDHeader))
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp["request_id"] != "req-123" {
		t.Fatalf("context request id want req-123 got %s", resp["request_id"])
	}

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/ping", nil)
	r.ServeHTTP(w2, req2)
	generated := w2.Header().Get(requestIDHeader)
	if generated == "" {
		t.Fatalf("generated request id should not be empty")
	}
	if resp := strings.TrimSpace(generated); resp == "" {
		t.Fatalf("generated request id should not be blank")
	}
}

func TestJWTAuthMiddlewareMissingSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(JWTAuthMiddleware("", nil))
	r.GET("/admin/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	var resp struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp.StatusCode != 401 {
		t.Fatalf("status_code want 401 got %d", resp.StatusCode)
	}
}

func TestSecurityHeadersRespectAdminPathAndAppContexts(t *testing.T) {
	r := gin.New()
	r.Use(SecurityHeaders("/ops/console", nil))
	r.NoRoute(func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/uploads/:name", func(c *gin.Context) {
		c.Header("Content-Security-Policy", "sandbox; script-src 'none'")
		c.Status(http.StatusOK)
	})
	for _, tt := range []struct {
		path  string
		admin bool
	}{
		{"/ops/console", true},
		{"/ops/console/login", true},
		{"/api/v1/admin/login", true},
		{"/ops/console-extra", false},
		{"/api/v1/payments/callback", false},
		{"/uploads/logo.png", false},
		{"/", false},
	} {
		t.Run(tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			h := w.Header()
			csp := h.Get("Content-Security-Policy")
			if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" {
				t.Fatalf("missing default browser headers: %v", h)
			}
			if (h.Get("X-Frame-Options") == "DENY") != tt.admin || strings.Contains(csp, "frame-ancestors 'none'") != tt.admin {
				t.Fatalf("incorrect frame policy: %v", h)
			}
			if tt.admin && (!strings.Contains(csp, "script-src 'self' https://challenges.cloudflare.com") || h.Get("Referrer-Policy") != "no-referrer") {
				t.Fatalf("incorrect admin headers: %v", h)
			}
			if tt.path == "/api/v1/admin/login" && h.Get("Cache-Control") != "no-store" {
				t.Fatalf("admin API must not be cached: %v", h)
			}
			if tt.path == "/uploads/logo.png" && csp != "sandbox; script-src 'none'" {
				t.Fatalf("upload sandbox overridden: %s", csp)
			}
		})
	}
}

func TestHSTSOnlyOverTLSOrTrustedHTTPSProxy(t *testing.T) {
	r := gin.New()
	r.Use(SecurityHeaders("/admin", []string{"127.0.0.1", "2001:db8:1::/64"}))
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, tt := range []struct {
		url, remote, proto string
		hsts               bool
	}{
		{"https://shop.example/", "192.0.2.5:42", "", true},
		{"http://shop.example/", "127.0.0.1:42", "https", true},
		{"http://shop.example/", "[2001:db8:1::2]:42", "https", true},
		{"http://shop.example/", "192.0.2.5:42", "https", false},
		{"http://shop.example/", "127.0.0.1:42", "http", false},
	} {
		req := httptest.NewRequest(http.MethodGet, tt.url, nil)
		req.RemoteAddr = tt.remote
		req.Header.Set("X-Forwarded-Proto", tt.proto)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if got := w.Header().Get("Strict-Transport-Security"); (got == "max-age=31536000") != tt.hsts {
			t.Errorf("HSTS=%q for %+v", got, tt)
		}
	}
}
