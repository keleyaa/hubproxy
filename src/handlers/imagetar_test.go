package handlers

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"hubproxy/config"
)

func TestDownloadDebouncer(t *testing.T) {
	d := NewDownloadDebouncer(time.Minute)
	if !d.ShouldAllow("user", "content") {
		t.Fatal("first request denied")
	}
	if d.ShouldAllow("user", "content") {
		t.Fatal("duplicate request allowed")
	}
	if !d.ShouldAllow("other", "content") {
		t.Fatal("different user denied")
	}
}

func TestTokenStoreCreateConsume(t *testing.T) {
	store := newTokenStore[SingleDownloadRequest]()
	req := SingleDownloadRequest{Image: "nginx:latest", Platform: "linux/amd64", UseCompressedLayers: true}

	token, err := store.create(req, "127.0.0.1", "ua")
	if err != nil {
		t.Fatal(err)
	}

	got, ok := store.consume(token, "127.0.0.1", "ua")
	if !ok {
		t.Fatal("token not consumed")
	}
	if got != req {
		t.Fatalf("request = %#v, want %#v", got, req)
	}
	if _, ok := store.consume(token, "127.0.0.1", "ua"); ok {
		t.Fatal("token consumed twice")
	}
}

func TestTokenStoreRejectsDifferentClient(t *testing.T) {
	store := newTokenStore[SingleDownloadRequest]()
	token, err := store.create(SingleDownloadRequest{Image: "nginx:latest"}, "127.0.0.1", "ua")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.consume(token, "127.0.0.2", "ua"); ok {
		t.Fatal("token accepted for different IP")
	}
}

func TestGenerateContentFingerprintStable(t *testing.T) {
	a := generateContentFingerprint([]string{"b:1", "a:1"}, "linux/amd64")
	b := generateContentFingerprint([]string{"a:1", "b:1"}, "linux/amd64")
	c := generateContentFingerprint([]string{"a:1", "b:1"}, "linux/arm64")
	if a != b || a == c {
		t.Fatalf("unexpected fingerprints: %q %q %q", a, b, c)
	}
}

func TestResolveImageRef(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("query preserves underscores", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download?image=user/my_app:v1", nil)
		if got := resolveImageRef(c); got != "user/my_app:v1" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("missing image is empty", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download", nil)
		if got := resolveImageRef(c); got != "" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestWriteDownloadErrorAbortsAfterBodyStarted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("before write returns json", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download", nil)
		writeDownloadError(c, errors.New("boom"), "镜像下载失败")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d", w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "镜像下载失败") || !strings.Contains(body, "boom") {
			t.Fatalf("body = %q", body)
		}
	})

	t.Run("after write aborts without appending json", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/image/download", nil)
		if _, err := c.Writer.Write([]byte("tar-bytes")); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if got := recover(); got != http.ErrAbortHandler {
				t.Fatalf("abort signal = %v", got)
			}
			if got := w.Body.String(); got != "tar-bytes" {
				t.Fatalf("body corrupted: %q", got)
			}
		}()
		writeDownloadError(c, errors.New("boom"), "镜像下载失败")
	})
}

func TestBatchArchiveReusesSharedLayers(t *testing.T) {
	img, err := random.Image(128, 1)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	archive := tar.NewWriter(&buf)
	written := make(map[string]bool)
	is := &ImageStreamer{}
	opts := &StreamOptions{UseCompressedLayers: true}
	for _, tag := range []string{"first:latest", "second:latest"} {
		manifest, _, err := is.processImageForBatch(context.Background(), img, archive, tag, opts, written)
		if err != nil {
			t.Fatal(err)
		}
		if len(manifest["Layers"].([]string)) != 1 {
			t.Fatal("missing layer in manifest")
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(&buf)
	layers := 0
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(h.Name, "/layer.tar") {
			layers++
		}
	}
	if layers != 1 {
		t.Fatalf("archive has %d copies of shared layer", layers)
	}
}

func TestArchiveContentDigestTrailer(t *testing.T) {
	const body = "archive bytes"
	r := gin.New()
	r.GET("/archive", func(c *gin.Context) {
		if err := writeArchiveWithDigest(c, func(w io.Writer) error { _, err := io.WriteString(w, body); return err }); err != nil {
			t.Error(err)
		}
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/archive", nil))
	res := w.Result()
	defer res.Body.Close()
	digest := sha256.Sum256([]byte(body))
	if got := res.Trailer.Get("Content-Digest"); got != "sha-256=:"+base64.StdEncoding.EncodeToString(digest[:])+":" {
		t.Fatalf("trailer = %q", got)
	}
}

func TestResolveOfflineReference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`
[registries."mirror.example"]
upstream = "registry.example:5443"
enabled = true

[registries."disabled.example"]
upstream = "disabled.example"
enabled = false
`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for input, want := range map[string]string{
		"alpine":                           "index.docker.io/library/alpine:latest",
		"registry-1.docker.io/alpine:3":    "index.docker.io/library/alpine:3",
		"mirror.example/org/nested/app:v2": "registry.example:5443/org/nested/app:v2",
		"mirror.example/org/app@" + digest: "registry.example:5443/org/app@" + digest,
	} {
		got, err := resolveOfflineReference(input)
		if err != nil || got.Name() != want {
			t.Errorf("%q: %v, %v; want %q", input, got, err, want)
		}
	}
	for _, domain := range []string{"disabled.example", "unconfigured.example"} {
		_, err := resolveOfflineReference(domain + "/org/app:1")
		if !errors.Is(err, errOfflineRegistryNotAllowed) {
			t.Errorf("%s: got %v", domain, err)
		}
	}
}

func TestArchiveFailureBeforeDataLeavesResponseUncommitted(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/archive", nil)
	streamer := &ImageStreamer{}
	for _, compress := range []bool{false, true} {
		err := writeArchiveWithDigest(ctx, func(w io.Writer) error {
			stopped, cancel := context.WithCancel(context.Background())
			cancel()
			return streamer.StreamMultipleImages(stopped, []string{"alpine"}, w, &StreamOptions{Compression: compress})
		})
		if !errors.Is(err, context.Canceled) || ctx.Writer.Written() || ctx.Writer.Header().Get("Trailer") != "" {
			t.Fatalf("compression %v: error=%v, response committed=%v, headers=%v", compress, err, ctx.Writer.Written(), ctx.Writer.Header())
		}
	}
}
