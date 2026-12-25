package autoscaler

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsExposition(t *testing.T) {
	m := NewMetrics()
	m.Inc("sk8s_nodepool_scale_ups_total", "workers")
	m.Inc("sk8s_nodepool_scale_ups_total", "workers")
	m.Inc("sk8s_nodepool_scale_ups_total", "gpu")
	m.Inc("sk8s_nodepool_failures_total", `odd"pool`)
	m.Set("sk8s_nodepool_nodes", "workers", 3)
	m.Set("sk8s_nodepool_nodes", "workers", 2.5)

	if got := m.Get("sk8s_nodepool_scale_ups_total", "workers"); got != 2 {
		t.Errorf("counter = %v, want 2", got)
	}
	if got := m.Get("sk8s_nodepool_nodes", "workers"); got != 2.5 {
		t.Errorf("gauge = %v, want the last value 2.5", got)
	}
	if got := m.Get("never_set", "workers"); got != 0 {
		t.Errorf("unknown metric = %v, want 0", got)
	}

	// Counters before gauges, names and pools sorted, so two scrapes of the
	// same state are byte for byte the same.
	want := `# TYPE sk8s_nodepool_failures_total counter
sk8s_nodepool_failures_total{pool="odd\"pool"} 1
# TYPE sk8s_nodepool_scale_ups_total counter
sk8s_nodepool_scale_ups_total{pool="gpu"} 1
sk8s_nodepool_scale_ups_total{pool="workers"} 2
# TYPE sk8s_nodepool_nodes gauge
sk8s_nodepool_nodes{pool="workers"} 2.5
`
	var b strings.Builder
	n, err := m.WriteTo(&b)
	if err != nil || b.String() != want || n != int64(len(want)) {
		t.Errorf("WriteTo (%d bytes, err %v):\n%s\nwant:\n%s", n, err, b.String(), want)
	}

	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; version=0.0.4" {
		t.Errorf("Content-Type = %q", ct)
	}
	if rec.Body.String() != want {
		t.Errorf("/metrics body differs from WriteTo:\n%s", rec.Body.String())
	}
}

func TestEmptyMetrics(t *testing.T) {
	rec := httptest.NewRecorder()
	NewMetrics().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("empty registry: %d %q", rec.Code, rec.Body.String())
	}
}
