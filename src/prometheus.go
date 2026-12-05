package main

import (
	"expvar"
	"fmt"

	"github.com/gin-gonic/gin"
)

func prometheusMetrics(c *gin.Context) {
	c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	for _, metric := range []struct {
		source, name, kind string
		divisor            int64
	}{
		{"http_in_flight", "http_in_flight", "gauge", 1},
		{"http_response_bytes", "http_response_bytes_total", "counter", 1},
		{"http_response_duration_ms", "http_response_duration_seconds_total", "counter", 1000},
		{"http_canceled_requests", "http_canceled_requests_total", "counter", 1},
		{"upstream_requests", "upstream_requests_total", "counter", 1},
		{"upstream_response_bytes", "upstream_response_bytes_total", "counter", 1},
		{"upstream_header_duration_ms", "upstream_header_duration_seconds_total", "counter", 1000},
		{"upstream_canceled_requests", "upstream_canceled_requests_total", "counter", 1},
		{"upstream_errors", "upstream_errors_total", "counter", 1},
		{"upstream_idle_timeouts", "upstream_idle_timeouts_total", "counter", 1},
		{"active_downloads", "active_downloads", "gauge", 1},
		{"rejected_downloads", "rejected_downloads_total", "counter", 1},
	} {
		value := expvar.Get(metric.source).(*expvar.Int).Value()
		fmt.Fprintf(c.Writer, "# TYPE hubproxy_%s %s\nhubproxy_%s %g\n", metric.name, metric.kind, metric.name, float64(value)/float64(metric.divisor))
	}
	for _, source := range []string{"http_responses", "upstream_responses", "memory_cache_events", "artifact_cache_events"} {
		fmt.Fprintf(c.Writer, "# TYPE hubproxy_%s_total counter\n", source)
		expvar.Get(source).(*expvar.Map).Do(func(kv expvar.KeyValue) {
			fmt.Fprintf(c.Writer, "hubproxy_%s_total{kind=%q} %s\n", source, kv.Key, kv.Value.String())
		})
	}
}
