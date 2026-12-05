package handlers

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"hubproxy/utils"
)

func TestBlobCacheRange(t *testing.T) {
	cache, err := utils.OpenArtifactCache(t.TempDir(), 1<<20, 1<<18, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dockerBlobCache = nil })
	dockerBlobCache = cache
	content := "alpine"
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content)))
	image := "registry.example.test/library/alpine"
	key := "blob:" + image + "@" + digest
	header := http.Header{"Content-Type": {"application/octet-stream"}, "Docker-Content-Digest": {digest}}
	r, finish := cache.Fill(strings.NewReader(content), key, utils.ArtifactMetadata{Header: header, Size: int64(len(content))}, digest)
	if _, err := io.Copy(io.Discard, r); err != nil {
		finish(false)
		t.Fatal(err)
	}
	finish(true)
	denied := false
	checks := 0
	options := []remote.Option{remote.WithTransport(githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		code := 200
		if req.URL.Path != "/v2/" {
			if req.Method != "HEAD" {
				t.Fatal("a warm hit should not read the upstream body")
			}
			checks++
			if denied {
				code = 403
			}
		}
		return &http.Response{StatusCode: code, ContentLength: int64(len(content)), Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}))}
	for _, tc := range []struct {
		image, rangeValue  string
		status             int
		contentRange, body string
	}{
		{image, "bytes=1-3", 206, "bytes 1-3/6", "lpi"},
		{image, "bytes=10-11", 416, "bytes */6", ""},
		{"registry.example.test/library/other", "bytes=1-3", 416, "", ""},
		{image, "bytes=1-3", 403, "", ""},
	} {
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Request.Header.Set("Range", tc.rangeValue)
		denied = tc.status == 403
		handleRegistryBlob(c, tc.image, digest, options)
		// Cold fallback only sets the status, and Gin normally flushes it after the handler.
		c.Writer.WriteHeaderNow()
		if response.Code != tc.status || response.Header().Get("Content-Range") != tc.contentRange || (tc.body != "" && response.Body.String() != tc.body) {
			t.Fatalf("%s %s: status=%d range=%q body=%q", tc.image, tc.rangeValue, response.Code, response.Header().Get("Content-Range"), response.Body.String())
		}
	}
	if checks != 3 {
		t.Fatalf("expected three upstream authorization checks, got %d", checks)
	}
}

type meteredAssetReader struct {
	io.Reader
	bytes *int
}

func (r meteredAssetReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	*r.bytes += n
	return n, err
}

func TestReleaseCacheRevalidatesAndRespectsResponseCookies(t *testing.T) {
	cache, err := utils.OpenArtifactCache(t.TempDir(), 1<<20, 1<<18, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	releaseAssetCache = cache
	t.Cleanup(func() { releaseAssetCache = nil })
	body, etag, cookie, read, redirects := "hello", `"v1"`, false, 0, 0
	configureGitHubProxyTest(t, "", githubRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" {
			redirects++
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {fmt.Sprintf("https://release-assets.githubusercontent.com/data?nonce=%d", redirects)}, "Cache-Control": {"no-cache"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		if req.URL.Host != "release-assets.githubusercontent.com" {
			t.Fatalf("unexpected host %s", req.URL.Host)
		}
		h := http.Header{"Content-Type": {"application/octet-stream"}}
		h.Set("ETag", etag)
		if cookie {
			h.Set("Set-Cookie", "session=not-cacheable")
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Header: h, Body: io.NopCloser(meteredAssetReader{strings.NewReader(body), &read}), Request: req}, nil
	}))
	for i, tc := range []struct {
		wantRead int
		noCache  bool
	}{{5, false}, {5, false}, {10, true}, {15, false}, {20, false}, {25, false}, {30, false}} {
		switch i {
		case 3:
			cookie = true
		case 4:
			cookie = false
			etag = `"v2"`
			body = "world"
		case 5:
			etag = `"v3"`
			cookie = true
		case 6:
			cookie = false
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.noCache {
			c.Request.Header.Set("Cache-Control", "no-cache")
		}
		ProxyGitHubRequest(c, "https://github.com/example/project/releases/download/v1/file.bin")
		if w.Code != 200 || w.Body.String() != body || w.Header().Get("Set-Cookie") != "" || read != tc.wantRead || redirects != i+1 {
			t.Fatalf("step %d: status=%d body=%q read=%d redirects=%d", i, w.Code, w.Body.String(), read, redirects)
		}
	}
}
