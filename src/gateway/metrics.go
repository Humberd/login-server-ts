package gateway

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	refusedOrigin    = "origin"
	refusedAddress   = "address"
	refusedFull      = "full"
	refusedOpenPerIP = "open_per_address"
	refusedNewPerIP  = "new_per_address"
	refusedFlood     = "flood"
)

var durationBuckets = []float64{1, 10, 60, 300, 900, 3600, 10800, 43200}

type metrics struct {
	open         atomic.Int64
	bytesUp      atomic.Int64
	bytesDown    atomic.Int64
	dialFailures atomic.Int64

	mu            sync.Mutex
	refused       map[string]int64
	closed        map[string]int64
	durations     []int64
	durationSum   float64
	durationCount int64
}

func newMetrics() *metrics {
	return &metrics{refused: map[string]int64{}, closed: map[string]int64{}, durations: make([]int64, len(durationBuckets))}
}

func (m *metrics) refuse(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refused[reason]++
}

func (m *metrics) close(reason string, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed[reason]++
	m.durationSum += duration.Seconds()
	m.durationCount++
	for i, limit := range durationBuckets {
		if duration.Seconds() <= limit {
			m.durations[i]++
		}
	}
}

func (m *metrics) writeTo(w io.Writer) {
	single := func(name, kind, help string, value int64) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %d\n", name, help, name, kind, name, value)
	}
	byLabel := func(name, help, label string, values map[string]int64) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", name, help, name)
		for _, key := range slices.Sorted(maps.Keys(values)) {
			fmt.Fprintf(w, "%s{%s=%q} %d\n", name, label, key, values[key])
		}
	}

	single("game_gateway_connections_open", "gauge", "Browser connections open now.", m.open.Load())
	single("game_gateway_dial_failures_total", "counter", "Times the game server could not be reached.", m.dialFailures.Load())
	byLabel("game_gateway_bytes_total", "Game bytes carried.", "direction",
		map[string]int64{"to_browser": m.bytesDown.Load(), "to_server": m.bytesUp.Load()})

	m.mu.Lock()
	defer m.mu.Unlock()
	byLabel("game_gateway_refused_total", "Browser connections refused.", "reason", m.refused)
	byLabel("game_gateway_closed_total", "Browser connections ended.", "reason", m.closed)

	const duration = "game_gateway_connection_duration_seconds"
	fmt.Fprintf(w, "# HELP %s How long browser connections lasted.\n# TYPE %s histogram\n", duration, duration)
	for i, limit := range durationBuckets {
		fmt.Fprintf(w, "%s_bucket{le=\"%g\"} %d\n", duration, limit, m.durations[i])
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n%s_sum %g\n%s_count %d\n",
		duration, m.durationCount, duration, m.durationSum, duration, m.durationCount)
}
