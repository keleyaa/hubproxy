package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
	"hubproxy/utils"
)

func TestParseRegistryPath(t *testing.T) {
	tests := []struct {
		path      string
		image     string
		apiType   string
		reference string
	}{
		{"library/nginx/manifests/latest", "library/nginx", "manifests", "latest"},
		{"library/nginx/blobs/sha256:abc", "library/nginx", "blobs", "sha256:abc"},
		{"library/nginx/tags/list", "library/nginx", "tags", "list"},
	}

	for _, tt := range tests {
		image, apiType, reference := parseRegistryPath(tt.path)
		if image != tt.image || apiType != tt.apiType || reference != tt.reference {
			t.Fatalf("parseRegistryPath(%q) = %q %q %q", tt.path, image, apiType, reference)
		}
	}
}

func TestParseRegistryPathInvalid(t *testing.T) {
	image, apiType, reference := parseRegistryPath("library/nginx/unknown/latest")
	if image != "" || apiType != "" || reference != "" {
		t.Fatalf("invalid path parsed as %q %q %q", image, apiType, reference)
	}
}

func TestResolveAuthHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	data := []byte(`
[registries."ghcr.io"]
upstream = "ghcr.io"
authHost = "ghcr.io/token"
authType = "github"
enabled = true

[registries."quay.io"]
upstream = "quay.io"
authHost = "quay.io/v2/auth"
authType = "quay"
enabled = true
`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	if got := resolveAuthHost(""); got != "" {
		t.Fatalf("empty service = %q", got)
	}
	if got := resolveAuthHost("registry.docker.io"); got != "" {
		t.Fatalf("docker hub service = %q", got)
	}
	if got := resolveAuthHost("ghcr.io"); got != "ghcr.io/token" {
		t.Fatalf("ghcr.io = %q", got)
	}
	if got := resolveAuthHost("quay.io"); got != "quay.io/v2/auth" {
		t.Fatalf("quay.io = %q", got)
	}
}

func TestBuildDockerAuthURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	data := []byte(`
[registries."ghcr.io"]
upstream = "ghcr.io"
authHost = "ghcr.io/token"
enabled = true
`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)

	t.Run("docker hub keeps path", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/token?service=registry.docker.io&scope=repository:library/nginx:pull", nil)
		got := buildDockerAuthURL(c)
		want := "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/nginx:pull"
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	})

	t.Run("ghcr uses AuthHost without duplicating path", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/token?service=ghcr.io&scope=repository:foo/bar:pull", nil)
		got := buildDockerAuthURL(c)
		want := "https://ghcr.io/token?service=ghcr.io&scope=repository:foo/bar:pull"
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	})
}

func TestCopyTokenRequestHeadersExcludesCredentials(t *testing.T) {
	destination := make(http.Header)
	source := http.Header{
		"Accept":              []string{"application/json"},
		"Authorization":       []string{"Bearer secret"},
		"Cookie":              []string{"session=secret"},
		"Proxy-Authorization": []string{"Basic secret"},
		"User-Agent":          []string{"client-test"},
	}

	copyTokenRequestHeaders(destination, source)

	if destination.Get("Accept") != "application/json" || destination.Get("User-Agent") != "client-test" {
		t.Fatalf("safe headers were not copied: %#v", destination)
	}
	for _, header := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
		if destination.Get(header) != "" {
			t.Fatalf("credential header %s leaked upstream", header)
		}
	}
}
func TestCopyTokenResponseHeadersExcludesCookiesAndHopByHopHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	headers := http.Header{
		"Content-Type": []string{"application/json"},
		"Set-Cookie":   []string{"session=secret"},
		"Connection":   []string{"X-Internal"},
		"X-Internal":   []string{"private"},
	}

	copyTokenResponseHeaders(context, headers)

	if got := context.Writer.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	for _, header := range []string{"Set-Cookie", "X-Internal"} {
		if got := context.Writer.Header().Get(header); got != "" {
			t.Fatalf("unsafe response header %s was forwarded: %q", header, got)
		}
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestTokenCacheDoesNotReuseAuthenticatedResponses(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	utils.InitHTTPClients()
	utils.GlobalCache = &utils.UniversalCache{}
	utils.GetGlobalHTTPClient().Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		token := "anonymous"
		if req.Header.Get("Authorization") != "" {
			token = "authenticated"
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"token":"` + token + `"}`)),
		}, nil
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/token", ProxyDockerAuthGin)

	first := httptest.NewRequest(http.MethodGet, "/token?service=registry.docker.io&scope=repository:library/nginx:pull", nil)
	first.Header.Set("Authorization", "Bearer first-client-secret")
	firstRecorder := httptest.NewRecorder()
	router.ServeHTTP(firstRecorder, first)
	if got := firstRecorder.Body.String(); got != `{"token":"anonymous"}` {
		t.Fatalf("credentialed request forwarded a client credential upstream: %q", got)
	}

	second := httptest.NewRequest(http.MethodGet, "/token?service=registry.docker.io&scope=repository:library/nginx:pull", nil)
	secondRecorder := httptest.NewRecorder()
	router.ServeHTTP(secondRecorder, second)
	if got := secondRecorder.Body.String(); got != `{"token":"anonymous"}` {
		t.Fatalf("anonymous request received cached credentialed token: %q", got)
	}
}

func TestDisabledRegistryIsNotRoutedToDockerHub(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	configData := []byte("[registries.\"ghcr.io\"]\nupstream = \"ghcr.io\"\nenabled = false\n")
	if err := os.WriteFile(configPath, configData, 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/v2/*path", ProxyDockerRegistryGin)
	router.Any("/token", ProxyDockerAuthGin)

	registryResponse := httptest.NewRecorder()
	registryRequest := httptest.NewRequest(http.MethodGet, "/v2/ghcr.io/owner/image/manifests/latest", nil)
	router.ServeHTTP(registryResponse, registryRequest)
	if registryResponse.Code != http.StatusNotFound {
		t.Fatalf("disabled registry response = %d, want 404", registryResponse.Code)
	}

	tokenResponse := httptest.NewRecorder()
	tokenRequest := httptest.NewRequest(http.MethodGet, "/token?service=ghcr.io&scope=repository:owner/image:pull", nil)
	router.ServeHTTP(tokenResponse, tokenRequest)
	if tokenResponse.Code != http.StatusNotFound {
		t.Fatalf("disabled registry token response = %d, want 404", tokenResponse.Code)
	}
}

func TestDockerRegistryRejectsUnsupportedMethods(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/v2/*path", ProxyDockerRegistryGin)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v2/library/nginx/manifests/latest", nil)
	router.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q", got)
	}
}

func TestRejectUnsupportedBlobRange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/v2/library/nginx/blobs/sha256:abc", nil)
	context.Request.Header.Set("Range", "bytes=0-99")

	if !rejectUnsupportedBlobRange(context) {
		t.Fatal("range request was not rejected")
	}
	if context.Writer.Status() != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("status = %d, want %d", context.Writer.Status(), http.StatusRequestedRangeNotSatisfiable)
	}
	if got := context.Writer.Header().Get("Accept-Ranges"); got != "none" {
		t.Fatalf("Accept-Ranges = %q", got)
	}
}

func TestPaginateRegistryTags(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tags := []string{"v1", "v2", "v3"}

	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/v2/library/nginx/tags/list?n=2", nil)
	page, next, err := paginateRegistryTags(context, tags)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(page, ","); got != "v1,v2" || next != "v2" {
		t.Fatalf("first page = %q, next = %q", got, next)
	}

	context, _ = gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/v2/library/nginx/tags/list?n=2&last=v2", nil)
	page, next, err = paginateRegistryTags(context, tags)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(page, ","); got != "v3" || next != "" {
		t.Fatalf("second page = %q, next = %q", got, next)
	}

	context, _ = gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/v2/library/nginx/tags/list?last=v2", nil)
	page, next, err = paginateRegistryTags(context, tags)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(page, ","); got != "v3" || next != "" {
		t.Fatalf("cursor-only page = %q, next = %q", got, next)
	}
}

func TestTokenCacheOnlyAcceptsSafeHeaders(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/token?service=registry.docker.io", nil)
	request.Header.Set("X-Api-Key", "secret")
	if isCacheableTokenRequest(request) {
		t.Fatal("request with an unknown identity header was cacheable")
	}

	request = httptest.NewRequest(http.MethodGet, "/token?service=registry.docker.io", nil)
	request.Header.Set("X-Forwarded-For", "203.0.113.10")
	if !isCacheableTokenRequest(request) {
		t.Fatal("request with a forwarding header was unexpectedly not cacheable")
	}
}

func TestDockerTokenRejectsNonGetMethods(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/token", ProxyDockerAuthGin)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/token", nil)
	router.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != http.MethodGet {
		t.Fatalf("Allow = %q", got)
	}
}
