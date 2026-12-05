package utils

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
)

func TestRateLimitMiddlewareExemptsHealthAndStaticLogo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := &IPRateLimiter{}
	router := gin.New()
	router.Use(RateLimitMiddleware(limiter))
	router.GET("/ready", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/hubproxy-logo.svg", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	for _, path := range []string{"/ready", "/hubproxy-logo.svg"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		router.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent {
			t.Fatalf("%s status = %d, want %d", path, response.Code, http.StatusNoContent)
		}
	}
}

func TestExtractIPFromAddress(t *testing.T) {
	if got := extractIPFromAddress("127.0.0.1:5000"); got != "127.0.0.1" {
		t.Fatalf("extract IPv4 = %q", got)
	}
	if got := extractIPFromAddress("[2001:db8::1]:5000"); got != "2001:db8::1" {
		t.Fatalf("extract IPv6 = %q", got)
	}
}

func TestNormalizeIPv6ForRateLimit(t *testing.T) {
	if got := normalizeIPForRateLimit("192.168.1.2"); got != "192.168.1.2" {
		t.Fatalf("IPv4 normalized = %q", got)
	}
	if got := normalizeIPForRateLimit("2001:db8::1"); got != "2001:db8::/64" {
		t.Fatalf("IPv6 normalized = %q", got)
	}
}

func TestClientIPIgnoresSpoofedXFFWithoutTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	ConfigureTrustedProxies(router)

	var got string
	router.GET("/", func(c *gin.Context) {
		got = c.ClientIP()
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.50:12345"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if got != "203.0.113.50" {
		t.Fatalf("ClientIP() = %q, want 203.0.113.50", got)
	}
}

func TestClientIPTrustsXFFFromTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	if err := router.SetTrustedProxies([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}

	var got string
	router.GET("/", func(c *gin.Context) {
		got = c.ClientIP()
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if got != "203.0.113.50" {
		t.Fatalf("ClientIP() = %q, want 203.0.113.50", got)
	}
}

func TestClientIPDoesNotTrustPrivatePeersByDefault(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	ConfigureTrustedProxies(router)

	var got string
	router.GET("/", func(c *gin.Context) {
		got = c.ClientIP()
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.25:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if got != "10.0.0.25" {
		t.Fatalf("ClientIP() = %q, want direct private peer address", got)
	}
}

func TestClientIPTrustsConfiguredProxy(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	configData := []byte("[server]\ntrustedProxies = [\"10.0.0.0/8\"]\n")
	if err := os.WriteFile(configPath, configData, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := ConfigureTrustedProxies(router); err != nil {
		t.Fatal(err)
	}

	var got string
	router.GET("/", func(c *gin.Context) {
		got = c.ClientIP()
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.25:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if got != "203.0.113.50" {
		t.Fatalf("ClientIP() = %q, want forwarded client address", got)
	}
}

func TestParseIPListUsesHostMaskForBareAddresses(t *testing.T) {
	items := parseIPList([]string{"192.0.2.10", "2001:db8::10", "2001:db8:1::/64"}, "测试名单")
	if len(items) != 3 {
		t.Fatalf("本地测试名单长度 = %d", len(items))
	}
	for addr, want := range map[string]bool{
		"192.0.2.10": true, "192.0.2.11": false,
		"2001:db8::10": true, "2001:db8::11": false,
		"2001:db8:1::abcd": true, "2001:db8:2::abcd": false,
	} {
		if got := isIPInCIDRList(addr, items); got != want {
			t.Errorf("%s: got %v, want %v", addr, got, want)
		}
	}
}
