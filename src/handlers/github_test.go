package handlers

import (
	"crypto/tls"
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

func TestCheckGitHubURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		user string
		repo string
	}{
		{"release", "https://github.com/user/repo/releases/download/v1/file.tar.gz", "user", "repo"},
		{"raw", "https://raw.githubusercontent.com/user/repo/main/file.sh", "user", "repo"},
		{"api", "https://api.github.com/repos/user/repo/releases/latest", "user", "repo"},
		{"huggingface", "https://huggingface.co/user/model/resolve/main/file", "user", "model/resolve/main/file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckGitHubURL(tt.url)
			if len(got) < 2 || got[0] != tt.user || got[1] != tt.repo {
				t.Fatalf("CheckGitHubURL(%q) = %#v", tt.url, got)
			}
		})
	}
}

func TestCheckGitHubURLRejectsOtherHosts(t *testing.T) {
	if got := CheckGitHubURL("https://example.com/user/repo/file"); got != nil {
		t.Fatalf("unexpected match: %#v", got)
	}
	if got := CheckGitHubURL("https://download.docker.com/linux/static/stable/x86_64/docker.tgz"); got != nil {
		t.Fatalf("download.docker.com should be rejected: %#v", got)
	}
}

func TestClassifyGistAPIRequest(t *testing.T) {
	tests := []struct {
		name   string
		url    string
		method string
		want   gistAPIRequestKind
	}{
		{"list", "https://api.github.com/gists?per_page=100&page=1", http.MethodGet, gistAPIAllowed},
		{"create", "https://api.github.com/gists", http.MethodPost, gistAPIAllowed},
		{"read", "https://api.github.com/gists/0123abcdef", http.MethodGet, gistAPIAllowed},
		{"update", "https://api.github.com/gists/0123abcdef", http.MethodPatch, gistAPIAllowed},
		{"delete is unsupported", "https://api.github.com/gists/0123abcdef", http.MethodDelete, gistAPIUnsupported},
		{"gist collection patch is unsupported", "https://api.github.com/gists", http.MethodPatch, gistAPIUnsupported},
		{"other gist API path is unsupported", "https://api.github.com/gists/public", http.MethodGet, gistAPIUnsupported},
		{"repository API remains separate", "https://api.github.com/repos/owner/repo/releases/latest", http.MethodGet, gistAPINotTarget},
		{"credentialed URL is rejected", "https://user@api.github.com/gists", http.MethodGet, gistAPINotTarget},
		{"nonstandard port is rejected", "https://api.github.com:443/gists", http.MethodGet, gistAPINotTarget},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyGistAPIRequest(tt.url, tt.method); got != tt.want {
				t.Fatalf("classifyGistAPIRequest(%q, %q) = %d, want %d", tt.url, tt.method, got, tt.want)
			}
		})
	}
}

type githubRoundTripper func(*http.Request) (*http.Response, error)

func (fn githubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func configureGitHubProxyTest(t *testing.T, configData string, transport http.RoundTripper) {
	t.Helper()

	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte(configData), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	utils.InitHTTPClients()
	utils.GetGlobalHTTPClient().Transport = transport
}

func TestGistAPIProxiesSubStoreOperationsWithAuthorization(t *testing.T) {
	type capturedRequest struct {
		method        string
		url           string
		body          string
		authorization string
		cookie        string
		apiKey        string
		userAgent     string
	}

	var requests []capturedRequest
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, capturedRequest{
			method:        req.Method,
			url:           req.URL.String(),
			body:          string(body),
			authorization: req.Header.Get("Authorization"),
			cookie:        req.Header.Get("Cookie"),
			apiKey:        req.Header.Get("X-Api-Key"),
			userAgent:     req.Header.Get("User-Agent"),
		})
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{}`)),
			Request:    req,
		}, nil
	})
	configureGitHubProxyTest(t, "[access]\nenableGistAPI = true\nwhiteList = [\"trusted/*\"]\n", transport)

	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/https://api.github.com/gists?per_page=100&page=1", ""},
		{http.MethodPost, "/https://api.github.com/gists", `{"description":"Sub-Store","files":{"data.json":{"content":"{}"}}}`},
		{http.MethodPatch, "/https://api.github.com/gists/0123abcdef", `{"files":{"data.json":{"content":"updated"}}}`},
	}

	gin.SetMode(gin.TestMode)
	for _, tt := range tests {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
		context.Request.Header.Set("Authorization", "token test-gist-token")
		context.Request.Header.Set("Cookie", "session=private")
		context.Request.Header.Set("X-Api-Key", "private-key")
		context.Request.Header.Set("User-Agent", "SubStore/test")
		if tt.body != "" {
			context.Request.Header.Set("Content-Type", "application/json")
		}

		GitHubProxyHandler(context)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200; body=%s", tt.method, tt.path, recorder.Code, recorder.Body.String())
		}
	}

	if len(requests) != len(tests) {
		t.Fatalf("upstream request count = %d, want %d", len(requests), len(tests))
	}
	for index, request := range requests {
		want := tests[index]
		if request.method != want.method || request.body != want.body {
			t.Fatalf("request %d = %#v, want method %q and body %q", index, request, want.method, want.body)
		}
		if request.authorization != "token test-gist-token" {
			t.Fatalf("request %d authorization = %q", index, request.authorization)
		}
		if request.cookie != "" || request.apiKey != "" {
			t.Fatalf("request %d leaked unrelated credentials: %#v", index, request)
		}
		if request.userAgent != "SubStore/test" {
			t.Fatalf("request %d user-agent = %q", index, request.userAgent)
		}
	}
	if requests[0].url != "https://api.github.com/gists?per_page=100&page=1" {
		t.Fatalf("list URL = %q", requests[0].url)
	}
	if requests[1].url != "https://api.github.com/gists" || requests[2].url != "https://api.github.com/gists/0123abcdef" {
		t.Fatalf("unexpected Gist write URLs: %#v", requests)
	}
}

func TestGistAPIRequiresExplicitEnablementAndAuthorization(t *testing.T) {
	called := false
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})

	gin.SetMode(gin.TestMode)
	configureGitHubProxyTest(t, "", transport)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/https://api.github.com/gists?per_page=100&page=1", nil)
	context.Request.Header.Set("Authorization", "token test-gist-token")
	GitHubProxyHandler(context)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("disabled Gist API status = %d, want 403", recorder.Code)
	}
	if called {
		t.Fatal("disabled Gist API contacted the upstream")
	}

	configureGitHubProxyTest(t, "[access]\nenableGistAPI = true\n", transport)
	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/https://api.github.com/gists?per_page=100&page=1", nil)
	GitHubProxyHandler(context)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized Gist API status = %d, want 401", recorder.Code)
	}
	if called {
		t.Fatal("unauthorized Gist API contacted the upstream")
	}
}

func TestGistAPILimitsOperationsAndRequestBody(t *testing.T) {
	called := false
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})
	configureGitHubProxyTest(t, "[access]\nenableGistAPI = true\n", transport)
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodDelete, "/https://api.github.com/gists/0123abcdef", nil)
	context.Request.Header.Set("Authorization", "token test-gist-token")
	GitHubProxyHandler(context)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported Gist method status = %d, want 405", recorder.Code)
	}
	if got := recorder.Header().Get("Allow"); got != "GET, POST, PATCH" {
		t.Fatalf("Allow = %q", got)
	}

	recorder = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/https://api.github.com/gists", strings.NewReader(`{}`))
	context.Request.ContentLength = maxGistAPIRequestBodyBytes + 1
	context.Request.Header.Set("Authorization", "token test-gist-token")
	GitHubProxyHandler(context)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized Gist body status = %d, want 413", recorder.Code)
	}
	if called {
		t.Fatal("rejected Gist API requests contacted the upstream")
	}
}

func TestGistAPIAuthorizationDoesNotFollowRedirects(t *testing.T) {
	var requests []*http.Request
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Clone(req.Context()))
		switch req.URL.Host {
		case "api.github.com":
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://objects.githubusercontent.com/gist-payload"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		case "objects.githubusercontent.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{}`)),
				Request:    req,
			}, nil
		default:
			t.Fatalf("unexpected upstream host %q", req.URL.Host)
			return nil, nil
		}
	})
	configureGitHubProxyTest(t, "[access]\nenableGistAPI = true\n", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/https://api.github.com/gists/0123abcdef", nil)
	context.Request.Header.Set("Authorization", "token test-gist-token")
	GitHubProxyHandler(context)

	if recorder.Code != http.StatusOK {
		t.Fatalf("redirected Gist API status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if len(requests) != 2 {
		t.Fatalf("upstream requests = %d, want 2", len(requests))
	}
	if got := requests[0].Header.Get("Authorization"); got != "token test-gist-token" {
		t.Fatalf("initial Gist request authorization = %q", got)
	}
	if got := requests[1].Header.Get("Authorization"); got != "" {
		t.Fatalf("redirect request leaked authorization = %q", got)
	}
}

func TestProxyFollowsApprovedRedirectWithoutCredentials(t *testing.T) {
	var requests []*http.Request
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Clone(req.Context()))
		switch req.URL.Host {
		case "github.com":
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://objects.githubusercontent.com/download"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		case "objects.githubusercontent.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": []string{"application/octet-stream"},
					"Set-Cookie":   []string{"session=upstream-secret"},
				},
				Body:    io.NopCloser(strings.NewReader("payload")),
				Request: req,
			}, nil
		default:
			t.Fatalf("unexpected upstream host %q", req.URL.Host)
			return nil, nil
		}
	})
	configureGitHubProxyTest(t, "", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	context.Request.Header.Set("Authorization", "Bearer private-token")
	context.Request.Header.Set("Cookie", "session=secret")
	context.Request.Header.Set("X-Api-Key", "private-token")
	context.Request.Header.Set("Range", "bytes=0-6")

	ProxyGitHubRequest(context, "https://github.com/owner/repo/releases/download/v1/file.bin")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "payload" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("upstream cookie was exposed: %q", got)
	}
	if len(requests) != 2 {
		t.Fatalf("upstream requests = %d, want 2", len(requests))
	}
	for _, request := range requests {
		for _, header := range []string{"Authorization", "Cookie", "X-Api-Key"} {
			if request.Header.Get(header) != "" {
				t.Fatalf("credential leaked to %s: %#v", request.URL.Host, request.Header)
			}
		}
		if request.Header.Get("Range") != "bytes=0-6" {
			t.Fatalf("Range header was not preserved for %s", request.URL.Host)
		}
	}
}

func TestProxyStopsUnknownLengthResponseAtFileLimit(t *testing.T) {
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/octet-stream"}},
			Body:       io.NopCloser(strings.NewReader("12345")),
			Request:    req,
		}, nil
	})
	configureGitHubProxyTest(t, "[server]\nfileSize = 4\n", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Fatalf("abort signal = %v", got)
		}
		if recorder.Body.Len() > 4 {
			t.Fatalf("proxied %d bytes with a 4-byte file limit", recorder.Body.Len())
		}
	}()
	ProxyGitHubRequest(context, "https://github.com/owner/repo/releases/download/v1/file.bin")
}

func TestProxyRejectsOversizedContentRange(t *testing.T) {
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusPartialContent,
			Header: http.Header{
				"Content-Length": []string{"2"},
				"Content-Range":  []string{"bytes 0-1/5"},
			},
			Body:    io.NopCloser(strings.NewReader("12")),
			Request: req,
		}, nil
	})
	configureGitHubProxyTest(t, "[server]\nfileSize = 4\n", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	ProxyGitHubRequest(context, "https://github.com/owner/repo/releases/download/v1/file.bin")

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestProxyPreservesUnsupportedScriptEncoding(t *testing.T) {
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Encoding": []string{"br"},
				"Content-Type":     []string{"text/plain"},
			},
			Body:    io.NopCloser(strings.NewReader("encoded-script")),
			Request: req,
		}, nil
	})
	configureGitHubProxyTest(t, "", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	ProxyGitHubRequest(context, "https://raw.githubusercontent.com/owner/repo/main/install.sh")

	if got := recorder.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("Content-Encoding = %q, want br", got)
	}
	if got := recorder.Body.String(); got != "encoded-script" {
		t.Fatalf("body = %q", got)
	}
}

func TestProxyDoesNotRewriteRangedScripts(t *testing.T) {
	body := "curl https://github.com/owner/repo/releases/download/v1/file"
	transport := githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusPartialContent,
			Header: http.Header{
				"Content-Range": []string{"bytes 0-9/100"},
				"Content-Type":  []string{"text/plain"},
			},
			Body:    io.NopCloser(strings.NewReader(body)),
			Request: req,
		}, nil
	})
	configureGitHubProxyTest(t, "", transport)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	context.Request.Header.Set("Range", "bytes=0-9")

	ProxyGitHubRequest(context, "https://raw.githubusercontent.com/owner/repo/main/install.sh")

	if got := recorder.Header().Get("Content-Range"); got != "bytes 0-9/100" {
		t.Fatalf("Content-Range = %q", got)
	}
	if got := recorder.Body.String(); got != body {
		t.Fatalf("ranged script body was rewritten: %q", got)
	}
}

func TestProxyPublicURLUsesTrustedForwardedHeaders(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("[server]\ntrustedProxies = [\"10.0.0.0/8\"]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	context.Request.Host = "internal:5000"
	context.Request.RemoteAddr = "10.1.2.3:443"
	context.Request.Header.Set("X-Forwarded-Host", "proxy.example.com")
	context.Request.Header.Set("X-Forwarded-Proto", "http")
	if got := proxyPublicURL(context); got != "http://proxy.example.com" {
		t.Fatalf("trusted HTTP proxy public URL = %q", got)
	}

	context.Request.Header.Set("X-Forwarded-Proto", "https")
	if got := proxyPublicURL(context); got != "https://proxy.example.com" {
		t.Fatalf("trusted HTTPS proxy public URL = %q", got)
	}

	context.Request.RemoteAddr = "192.168.1.10:443"
	if got := proxyPublicURL(context); got != "http://internal:5000" {
		t.Fatalf("untrusted public URL = %q", got)
	}

	context.Request.TLS = &tls.ConnectionState{}
	if got := proxyPublicURL(context); got != "https://internal:5000" {
		t.Fatalf("direct TLS public URL = %q", got)
	}
}
