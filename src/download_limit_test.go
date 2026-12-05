package main

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDownloadLimit(t *testing.T) {
	router := gin.New()
	router.Use(downloadLimitMiddleware(1, 0))
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() { close(release); <-done }()
	router.GET("/v2/*path", func(c *gin.Context) { close(started); <-release; c.Status(http.StatusOK) })
	router.GET("/ready", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/api/image/batch", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/api/image/batch", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/api/image/download", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	go func() {
		defer close(done)
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/v2/library/alpine/blobs/xyz", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("download did not start")
	}
	if w := performRequest(router, "GET", "/v2/library/alpine/blobs/xyz", ""); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("busy request: %d", w.Code)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPost, "/api/image/batch?mode=prepare", http.StatusNoContent},
		{http.MethodGet, "/api/image/batch", http.StatusServiceUnavailable},
		{http.MethodGet, "/api/image/download?mode=prepare", http.StatusNoContent},
		{http.MethodGet, "/api/image/download", http.StatusServiceUnavailable},
	} {
		if w := performRequest(router, tc.method, tc.path, ""); w.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
	if w := performRequest(router, "GET", "/ready", ""); w.Code != 200 {
		t.Fatalf("health status: %d", w.Code)
	}
}
