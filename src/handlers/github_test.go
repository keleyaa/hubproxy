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

	ProxyGitHubRequest(context, "https://github.com/owner/repo/releases/download/v1/file.bin")

	if recorder.Body.Len() > 4 {
		t.Fatalf("proxied %d bytes with a 4-byte file limit", recorder.Body.Len())
	}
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
