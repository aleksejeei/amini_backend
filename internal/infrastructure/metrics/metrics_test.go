package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestMetricsPrometheusOutput(t *testing.T) {
	m := New()
	m.ObserveHTTP("GET", 200, 10*time.Millisecond)
	m.ObserveHTTP("GET", 500, 100*time.Millisecond)
	m.WebSocketConnected()
	m.SetDatabaseAvailable(true)
	m.AuthFailure()
	m.RateLimited()

	var out strings.Builder
	m.WritePrometheus(&out)
	text := out.String()
	for _, expected := range []string{
		`amini_http_requests_total{method="GET",status_class="2xx"} 1`,
		`amini_http_requests_total{method="GET",status_class="5xx"} 1`,
		`amini_http_request_duration_seconds_count{method="GET",status_class="2xx"} 1`,
		`amini_websocket_connections_active 1`,
		`amini_database_available 1`,
		`amini_auth_failures_total 1`,
		`amini_rate_limited_total 1`,
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("metrics output does not contain %q:\n%s", expected, text)
		}
	}
}

func TestLatencyHistogramCumulativeBuckets(t *testing.T) {
	m := New()
	m.ObserveHTTP("POST", 201, 20*time.Millisecond)
	var out strings.Builder
	m.WritePrometheus(&out)
	text := out.String()
	if !strings.Contains(text, `le="0.005"} 0`) || !strings.Contains(text, `le="0.025"} 1`) || !strings.Contains(text, `le="+Inf"} 1`) {
		t.Fatalf("histogram buckets are not cumulative or incorrect:\n%s", text)
	}
}
