package main

import (
	"expvar"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"hubproxy/handlers"
)

var (
	activeDownloads   = expvar.NewInt("active_downloads")
	rejectedDownloads = expvar.NewInt("rejected_downloads")
)

func downloadLimitMiddleware(limit int, idle time.Duration) gin.HandlerFunc {
	var slots chan struct{}
	if limit > 0 {
		slots = make(chan struct{}, limit)
	}
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		transfer := (strings.HasPrefix(p, "/v2/") && strings.Contains(p, "/blobs/")) ||
			((p == "/api/image/download" || p == "/api/image/batch") && c.Query("mode") != "prepare") || (c.FullPath() == "" && c.Request.Method == http.MethodGet && handlers.IsGitHubContentDownload(c.Request))
		if !transfer || (c.Request.Method != http.MethodGet && c.Request.Method != http.MethodPost) {
			c.Next()
			return
		}
		if slots != nil {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				rejectedDownloads.Add(1)
				c.Header("Retry-After", "5")
				c.AbortWithStatus(http.StatusServiceUnavailable)
				return
			}
		}
		activeDownloads.Add(1)
		defer activeDownloads.Add(-1)
		if idle > 0 {
			c.Writer = &downloadWriter{ResponseWriter: c.Writer, idle: idle, control: http.NewResponseController(c.Writer)}
		}
		c.Next()
	}
}

// 每次写入仅限制这次阻塞时间，不限制连续传输的总时长。
type downloadWriter struct {
	gin.ResponseWriter
	control *http.ResponseController
	idle    time.Duration
}

func (w *downloadWriter) Write(p []byte) (int, error) {
	if w.control.SetWriteDeadline(time.Now().Add(w.idle)) == nil {
		defer w.control.SetWriteDeadline(time.Time{})
	}
	return w.ResponseWriter.Write(p)
}

func (w *downloadWriter) WriteString(s string) (int, error) {
	if w.control.SetWriteDeadline(time.Now().Add(w.idle)) == nil {
		defer w.control.SetWriteDeadline(time.Time{})
	}
	return w.ResponseWriter.WriteString(s)
}

func (w *downloadWriter) Flush() {
	if w.control.SetWriteDeadline(time.Now().Add(w.idle)) == nil {
		defer w.control.SetWriteDeadline(time.Time{})
	}
	w.ResponseWriter.Flush()
}
