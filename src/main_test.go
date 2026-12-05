package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"expvar"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
	"hubproxy/handlers"
	"hubproxy/utils"
)

func newTestRouter(t *testing.T, configBody string) *gin.Engine {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(configBody), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	utils.InitHTTPClients()
	globalLimiter = utils.InitGlobalLimiter()
	handlers.InitDockerProxy()
	handlers.InitImageStreamer()
	handlers.InitDebouncer()

	return buildRouter(config.GetConfig())
}

func performRequest(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "hubproxy-test")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestRedactSensitiveAccessLogValue(t *testing.T) {
	const gistID = "0123456789abcdef0123456789abcdef"

	for _, test := range []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "Gist API resource",
			input: "/https://api.github.com/gists/" + gistID,
			want:  "/https://api.github.com/gists/[redacted]",
		},
		{
			name:  "Gist web resource",
			input: "/https://gist.github.com/user/" + gistID + "/raw/file.txt",
			want:  "/https://gist.github.com/[redacted]",
		},
		{
			name:  "Gist raw resource",
			input: "/https://gist.githubusercontent.com/user/" + gistID + "/raw/main/file.txt",
			want:  "/https://gist.githubusercontent.com/[redacted]",
		},
		{
			name:  "ordinary GitHub URL remains useful",
			input: "/https://api.github.com/repos/keleyaa/hubproxy/releases/latest",
			want:  "/https://api.github.com/repos/keleyaa/hubproxy/releases/latest",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := redactSensitiveAccessLogValue(test.input); got != test.want {
				t.Fatalf("redactSensitiveAccessLogValue(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestAccessLoggerRedactsGistIdentifierAndQuery(t *testing.T) {
	const gistID = "0123456789abcdef0123456789abcdef"

	previousWriter := gin.DefaultWriter
	var logs bytes.Buffer
	gin.DefaultWriter = &logs
	t.Cleanup(func() {
		gin.DefaultWriter = previousWriter
	})

	router := gin.New()
	router.Use(accessLogMiddleware())
	router.PATCH("/*path", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPatch, "/https://api.github.com/gists/"+gistID+"?access_token=must-not-appear", nil)
	request.RemoteAddr = "198.51.100.24:12345"
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}

	logOutput := logs.String()
	for _, forbidden := range []string{gistID, "access_token", "must-not-appear"} {
		if strings.Contains(logOutput, forbidden) {
			t.Fatalf("access log leaked %q: %s", forbidden, logOutput)
		}
	}
	for _, expected := range []string{"[redacted]", "198.51.100.24", "PATCH", "204"} {
		if !strings.Contains(logOutput, expected) {
			t.Fatalf("access log missing %q: %s", expected, logOutput)
		}
	}
}

func TestReadyRoute(t *testing.T) {
	router := newTestRouter(t, "")

	w := performRequest(router, http.MethodGet, "/ready", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["ready"] != true || got["service"] != "hubproxy" {
		t.Fatalf("unexpected ready response: %#v", got)
	}
}

func TestMetricsRouteLoopbackOnly(t *testing.T) {
	router := newTestRouter(t, "")

	// httptest 默认 RemoteAddr 为 192.0.2.1,伪造 X-Forwarded-For 也不能绕过
	req := httptest.NewRequest(http.MethodGet, "/debug/vars", nil)
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("external status = %d, want 404", w.Code)
	}

	var beforeCount int64
	if before := responsesByClass.Get("2xx"); before != nil {
		beforeCount = before.(*expvar.Int).Value()
	}
	performRequest(router, http.MethodGet, "/ready", "")

	req = httptest.NewRequest(http.MethodGet, "/debug/vars", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("loopback status = %d, want 200", w.Code)
	}

	var got struct {
		Responses map[string]int64 `json:"http_responses"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Responses["2xx"] <= beforeCount {
		t.Fatalf("2xx count = %d, want > %d", got.Responses["2xx"], beforeCount)
	}
}

func TestFrontendDisabledRoutesReturnNotFound(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = false
`)

	for _, path := range []string{"/", "/images", "/search", "/favicon.ico", "/hubproxy-logo.svg", "/robots.txt", "/llms.txt"} {
		w := performRequest(router, http.MethodGet, path, "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, w.Code)
		}
	}
}

func TestFrontendMetadataFilesServeWhenEnabled(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = true
`)

	for _, test := range []struct {
		path    string
		content string
	}{
		{path: "/robots.txt", content: "User-agent: *"},
		{path: "/llms.txt", content: "# HubProxy"},
	} {
		w := performRequest(router, http.MethodGet, test.path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200; body=%s", test.path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), test.content) {
			t.Fatalf("%s body missing %q: %s", test.path, test.content, w.Body.String())
		}
	}
}

func TestFrontendStaticRoutesSupportHead(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = true
`)

	for _, test := range []struct {
		path        string
		contentType string
	}{
		{path: "/", contentType: "text/html"},
		{path: "/hubproxy-logo.svg", contentType: "image/svg+xml"},
		{path: "/robots.txt", contentType: "text/plain"},
		{path: "/llms.txt", contentType: "text/plain"},
	} {
		w := performRequest(router, http.MethodHead, test.path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("HEAD %s status = %d, want 200", test.path, w.Code)
		}
		if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, test.contentType) {
			t.Fatalf("HEAD %s content-type = %q, want %q", test.path, got, test.contentType)
		}
		if w.Body.Len() != 0 {
			t.Fatalf("HEAD %s returned a response body", test.path)
		}
	}
}

func TestFrontendLogoServesSVGWhenEnabled(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = true
`)

	w := performRequest(router, http.MethodGet, "/hubproxy-logo.svg?v=4", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "image/svg+xml") {
		t.Fatalf("content-type = %q, want image/svg+xml", got)
	}
	var logo struct {
		XMLName xml.Name `xml:"http://www.w3.org/2000/svg svg"`
		Title   string   `xml:"title"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &logo); err != nil {
		t.Fatalf("parse logo SVG: %v", err)
	}
	if got := strings.TrimSpace(logo.Title); got != "HubProxy" {
		t.Fatalf("logo SVG title = %q, want HubProxy", got)
	}
}

func TestSingleImageDownloadPrepareReturnsURL(t *testing.T) {
	router := newTestRouter(t, "")

	w := performRequest(router, http.MethodGet, "/api/image/download?image=nginx&mode=prepare", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	var got struct {
		DownloadURL string `json:"download_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.DownloadURL, "image=nginx") || !strings.Contains(got.DownloadURL, "token=") {
		t.Fatalf("download_url = %q", got.DownloadURL)
	}
	if !strings.HasPrefix(got.DownloadURL, "/api/image/download?") {
		t.Fatalf("download_url = %q", got.DownloadURL)
	}
}

func TestBatchImageDownloadPrepareReturnsURL(t *testing.T) {
	router := newTestRouter(t, "")

	body := `{"images":["nginx"],"useCompressedLayers":true}`
	w := performRequest(router, http.MethodPost, "/api/image/batch?mode=prepare", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	var got struct {
		DownloadURL string `json:"download_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.DownloadURL, "/api/image/batch?token=") {
		t.Fatalf("download_url = %q", got.DownloadURL)
	}
}

func TestBatchImageDownloadRejectsTooManyImages(t *testing.T) {
	router := newTestRouter(t, `
[download]
maxImages = 1
`)

	body := `{"images":["nginx","redis"],"useCompressedLayers":true}`
	w := performRequest(router, http.MethodPost, "/api/image/batch?mode=prepare", body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
}

func TestGitHubNoRouteRejectsUnsupportedHost(t *testing.T) {
	router := newTestRouter(t, "")

	w := performRequest(router, http.MethodGet, "/https://example.com/file.zip", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
}

func TestDockerV2PingAndInvalidPath(t *testing.T) {
	router := newTestRouter(t, "")

	w := performRequest(router, http.MethodGet, "/v2/", "")
	if w.Code != http.StatusOK {
		t.Fatalf("/v2/ status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	w = performRequest(router, http.MethodGet, "/v2/library/nginx/unknown/latest", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid v2 status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
}

func TestSearchAPIRejectsMissingQuery(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = false
`)

	w := performRequest(router, http.MethodGet, "/api/search", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}

	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["error"] == "" {
		t.Fatalf("missing error response: %#v", got)
	}
}

func TestSearchServesSPAWhenFrontendEnabled(t *testing.T) {
	router := newTestRouter(t, `
[server]
enableFrontend = true
`)

	w := performRequest(router, http.MethodGet, "/search?q=nginx", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content-type = %q, want text/html", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), `<div id="app">`) {
		t.Fatalf("SPA shell missing: %s", w.Body.String())
	}
}

func TestStatusAndPrometheusOptIn(t *testing.T) {
	for _, tc := range []struct {
		conf string
		want int
	}{{"", 404}, {"[server]\nenableStatus = true\nenablePrometheus = true\n", 200}} {
		router := newTestRouter(t, tc.conf)
		for _, path := range []string{"/status", "/api/status", "/metrics"} {
			req := httptest.NewRequest("GET", path, nil)
			req.RemoteAddr = "127.0.0.1:1234"
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%s status=%d, want %d", path, w.Code, tc.want)
			}
			if path == "/metrics" && tc.want == 200 && !strings.Contains(w.Body.String(), "hubproxy_upstream_response_bytes_total") {
				t.Fatal("metric missing")
			}
		}
		if w := performRequest(router, "GET", "/metrics", ""); w.Code != 404 {
			t.Fatalf("remote metrics status=%d", w.Code)
		}
	}
}

func TestInterruptedResponseIsNotACompleteDownload(t *testing.T) {
	for _, protocol := range []string{"HTTP/1.1", "HTTP/2.0"} {
		t.Run(protocol, func(t *testing.T) {
			router := gin.New()
			router.Use(recoverHTTPPanic)
			router.GET("/partial", func(c *gin.Context) {
				_, _ = c.Writer.WriteString("partial data")
				c.Writer.Flush()
				panic(http.ErrAbortHandler)
			})
			srv := httptest.NewUnstartedServer(router)
			if protocol == "HTTP/2.0" {
				srv.EnableHTTP2 = true
				srv.StartTLS()
			} else {
				srv.Start()
			}
			defer srv.Close()
			response, err := srv.Client().Get(srv.URL + "/partial")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.Proto != protocol {
				t.Fatalf("got protocol %s", response.Proto)
			}
			if _, err := io.ReadAll(response.Body); err == nil {
				t.Fatal("incomplete body reported as a successful download")
			}
		})
	}
}
