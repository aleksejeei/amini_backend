package metrics

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type Metrics struct {
	httpMu          sync.Mutex
	requests        map[string]uint64
	durationCounts  map[string]uint64
	durationSums    map[string]float64
	durationBuckets map[string]map[int]uint64
	activeWS        atomic.Int64
	dbAvailable     atomic.Bool
	authFailures    atomic.Uint64
	rateLimitEvents atomic.Uint64
}

var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

func New() *Metrics {
	return &Metrics{
		requests:        make(map[string]uint64),
		durationCounts:  make(map[string]uint64),
		durationSums:    make(map[string]float64),
		durationBuckets: make(map[string]map[int]uint64),
	}
}

func key(method, statusClass string) string { return method + "|" + statusClass }

func (m *Metrics) ObserveHTTP(method string, status int, duration time.Duration) {
	class := fmt.Sprintf("%dxx", status/100)
	k := key(method, class)
	seconds := duration.Seconds()
	m.httpMu.Lock()
	m.requests[k]++
	m.durationCounts[k]++
	m.durationSums[k] += seconds
	buckets := m.durationBuckets[k]
	if buckets == nil {
		buckets = make(map[int]uint64, len(latencyBuckets)+1)
		m.durationBuckets[k] = buckets
	}
	placed := false
	for index, boundary := range latencyBuckets {
		if seconds <= boundary {
			buckets[index]++
			placed = true
			break
		}
	}
	if !placed {
		buckets[len(latencyBuckets)]++
	}
	m.httpMu.Unlock()
}

func (m *Metrics) WebSocketConnected()                 { m.activeWS.Add(1) }
func (m *Metrics) WebSocketDisconnected()              { m.activeWS.Add(-1) }
func (m *Metrics) SetDatabaseAvailable(available bool) { m.dbAvailable.Store(available) }
func (m *Metrics) AuthFailure()                        { m.authFailures.Add(1) }
func (m *Metrics) RateLimited()                        { m.rateLimitEvents.Add(1) }

func (m *Metrics) WritePrometheus(w io.Writer) {
	m.httpMu.Lock()
	keys := make([]string, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintln(w, "# HELP amini_http_requests_total HTTP requests by method and status class")
	fmt.Fprintln(w, "# TYPE amini_http_requests_total counter")
	for _, k := range keys {
		method, class := splitKey(k)
		fmt.Fprintf(w, "amini_http_requests_total{method=%q,status_class=%q} %d\n", method, class, m.requests[k])
	}
	fmt.Fprintln(w, "# HELP amini_http_request_duration_seconds HTTP request latency")
	fmt.Fprintln(w, "# TYPE amini_http_request_duration_seconds histogram")
	for _, k := range keys {
		method, class := splitKey(k)
		var cumulative uint64
		for index, boundary := range latencyBuckets {
			cumulative += m.durationBuckets[k][index]
			fmt.Fprintf(w, "amini_http_request_duration_seconds_bucket{method=%q,status_class=%q,le=%q} %d\n", method, class, fmt.Sprintf("%g", boundary), cumulative)
		}
		cumulative += m.durationBuckets[k][len(latencyBuckets)]
		fmt.Fprintf(w, "amini_http_request_duration_seconds_bucket{method=%q,status_class=%q,le=\"+Inf\"} %d\n", method, class, cumulative)
		fmt.Fprintf(w, "amini_http_request_duration_seconds_sum{method=%q,status_class=%q} %.6f\n", method, class, m.durationSums[k])
		fmt.Fprintf(w, "amini_http_request_duration_seconds_count{method=%q,status_class=%q} %d\n", method, class, m.durationCounts[k])
	}
	m.httpMu.Unlock()
	fmt.Fprintln(w, "# HELP amini_websocket_connections_active Active authenticated WebSocket connections")
	fmt.Fprintln(w, "# TYPE amini_websocket_connections_active gauge")
	fmt.Fprintf(w, "amini_websocket_connections_active %d\n", m.activeWS.Load())
	fmt.Fprintln(w, "# HELP amini_database_available PostgreSQL availability")
	fmt.Fprintln(w, "# TYPE amini_database_available gauge")
	value := 0
	if m.dbAvailable.Load() {
		value = 1
	}
	fmt.Fprintf(w, "amini_database_available %d\n", value)
	fmt.Fprintln(w, "# HELP amini_auth_failures_total Authentication failures")
	fmt.Fprintln(w, "# TYPE amini_auth_failures_total counter")
	fmt.Fprintf(w, "amini_auth_failures_total %d\n", m.authFailures.Load())
	fmt.Fprintln(w, "# HELP amini_rate_limited_total Rate-limit events")
	fmt.Fprintln(w, "# TYPE amini_rate_limited_total counter")
	fmt.Fprintf(w, "amini_rate_limited_total %d\n", m.rateLimitEvents.Load())
}

func splitKey(value string) (string, string) {
	for index, r := range value {
		if r == '|' {
			return value[:index], value[index+1:]
		}
	}
	return value, "unknown"
}
