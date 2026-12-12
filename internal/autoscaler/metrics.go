package autoscaler

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Metrics is a tiny Prometheus text-format registry (one "pool" label).
type Metrics struct {
	mu       sync.Mutex
	counters map[string]map[string]float64
	gauges   map[string]map[string]float64
}

// NewMetrics returns an empty registry.
func NewMetrics() *Metrics {
	return &Metrics{counters: map[string]map[string]float64{}, gauges: map[string]map[string]float64{}}
}

// Inc adds one to a counter.
func (m *Metrics) Inc(name, pool string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.counters[name] == nil {
		m.counters[name] = map[string]float64{}
	}
	m.counters[name][pool]++
}

// Set sets a gauge.
func (m *Metrics) Set(name, pool string, v float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gauges[name] == nil {
		m.gauges[name] = map[string]float64{}
	}
	m.gauges[name][pool] = v
}

// Get returns a counter or gauge value (tests).
func (m *Metrics) Get(name, pool string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.counters[name][pool]; ok {
		return v
	}
	return m.gauges[name][pool]
}

// WriteTo writes the Prometheus exposition format.
func (m *Metrics) WriteTo(w io.Writer) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	write := func(kind string, set map[string]map[string]float64) {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&b, "# TYPE %s %s\n", n, kind)
			pools := make([]string, 0, len(set[n]))
			for p := range set[n] {
				pools = append(pools, p)
			}
			sort.Strings(pools)
			for _, p := range pools {
				fmt.Fprintf(&b, "%s{pool=%q} %g\n", n, p, set[n][p])
			}
		}
	}
	write("counter", m.counters)
	write("gauge", m.gauges)
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// ServeHTTP serves /metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = m.WriteTo(w)
}
