package httpapi

import (
	"net/http"
	"testing"
)

func TestMetricsIPAllowed(t *testing.T) {
	allowed := []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1/128", "fc00::/7"}
	tests := []struct {
		ip       string
		expected bool
	}{
		{"127.0.0.1", true}, {"10.1.2.3", true}, {"172.20.4.5", true}, {"192.168.1.20", true},
		{"8.8.8.8", false}, {"172.32.0.1", false}, {"invalid", false},
	}
	for _, test := range tests {
		if got := metricsIPAllowed(test.ip, allowed); got != test.expected {
			t.Errorf("metricsIPAllowed(%q)=%v, want %v", test.ip, got, test.expected)
		}
	}
}

func TestStatusResponseWriter(t *testing.T) {
	var written int
	underlying := &responseWriterStub{writeHeader: func(status int) { written = status }}
	recorder := &statusResponseWriter{ResponseWriter: underlying, status: http.StatusOK}
	recorder.WriteHeader(http.StatusAccepted)
	if written != http.StatusAccepted || recorder.status != http.StatusAccepted {
		t.Fatalf("status was not propagated: written=%d recorder=%d", written, recorder.status)
	}
}

type responseWriterStub struct {
	writeHeader func(int)
}

func (w *responseWriterStub) Header() http.Header            { return http.Header{} }
func (w *responseWriterStub) Write(data []byte) (int, error) { return len(data), nil }
func (w *responseWriterStub) WriteHeader(status int)         { w.writeHeader(status) }
