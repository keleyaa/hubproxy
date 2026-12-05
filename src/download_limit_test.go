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
	if w := performRequest(router, "GET", "/ready", ""); w.Code != 200 {
		t.Fatalf("health status: %d", w.Code)
	}
}
