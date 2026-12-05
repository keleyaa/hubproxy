package utils

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUpstreamIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	client := &http.Client{Transport: &observedTransport{base: http.DefaultTransport, idleTimeout: 50 * time.Millisecond}, Timeout: time.Second}
	before := upstreamIdleTimeouts.Value()
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Fatal("expected idle timeout")
	}
	if upstreamIdleTimeouts.Value() != before+1 {
		t.Fatal("response ended without firing the body idle timeout")
	}
}
