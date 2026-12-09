package web

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// Hand-written Prometheus text: a few counters and one histogram don't need
// a client library.

var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type hist struct {
	counts []uint64
	sum    float64
	n      uint64
}

type metrics struct {
	mu       sync.Mutex
	requests map[[2]string]uint64 // route, code
	duration map[string]*hist
}

func newMetrics() *metrics {
	return &metrics{requests: map[[2]string]uint64{}, duration: map[string]*hist{}}
}

func (m *metrics) observe(route string, code int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[[2]string{route, strconv.Itoa(code)}]++
	h := m.duration[route]
	if h == nil {
		h = &hist{counts: make([]uint64, len(buckets))}
		m.duration[route] = h
	}
	s := d.Seconds()
	for i, b := range buckets {
		if s <= b {
			h.counts[i]++
		}
	}
	h.sum += s
	h.n++
}

func esc(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

func (s *Server) serveMetrics(w http.ResponseWriter, _ *http.Request, _ auth.Caller) {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	p("# HELP platform_build_info The running panel.\n# TYPE platform_build_info gauge\n")
	p("platform_build_info{version=\"%s\",commit=\"%s\"} 1\n", esc(s.d.Version), esc(s.d.Commit))

	s.metrics.mu.Lock()
	p("# HELP platform_http_requests_total Requests by route and status code.\n# TYPE platform_http_requests_total counter\n")
	keys := make([][2]string, 0, len(s.metrics.requests))
	for k := range s.metrics.requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, k := range keys {
		p("platform_http_requests_total{route=\"%s\",code=\"%s\"} %d\n", esc(k[0]), k[1], s.metrics.requests[k])
	}
	p("# HELP platform_http_request_duration_seconds Request time by route.\n# TYPE platform_http_request_duration_seconds histogram\n")
	routes := make([]string, 0, len(s.metrics.duration))
	for r := range s.metrics.duration {
		routes = append(routes, r)
	}
	sort.Strings(routes)
	for _, r := range routes {
		h := s.metrics.duration[r]
		for i, bk := range buckets {
			p("platform_http_request_duration_seconds_bucket{route=\"%s\",le=\"%g\"} %d\n", esc(r), bk, h.counts[i])
		}
		p("platform_http_request_duration_seconds_bucket{route=\"%s\",le=\"+Inf\"} %d\n", esc(r), h.n)
		p("platform_http_request_duration_seconds_sum{route=\"%s\"} %g\n", esc(r), h.sum)
		p("platform_http_request_duration_seconds_count{route=\"%s\"} %d\n", esc(r), h.n)
	}
	s.metrics.mu.Unlock()

	g := s.d.Guard.State()
	p("# HELP platform_disk_free_bytes Free space on the container's root disk.\n# TYPE platform_disk_free_bytes gauge\n")
	p("platform_disk_free_bytes %d\n", g.FreeBytes)
	p("# HELP platform_disk_guard_trips_total Times free space fell under the upper floor.\n# TYPE platform_disk_guard_trips_total counter\n")
	p("platform_disk_guard_trips_total %d\n", g.Trips)

	m := s.d.Monitor.State()
	p("# HELP platform_part_up Whether a part answers (1) or not (0).\n# TYPE platform_part_up gauge\n")
	p("platform_part_up{part=\"docker\"} %d\n", b2i(m.DockerUp))
	p("platform_part_up{part=\"glitchtip\"} %d\n", b2i(m.GlitchtipUp))
	p("# HELP platform_runner_state The runners' state, one series set to 1.\n# TYPE platform_runner_state gauge\n")
	for _, st := range []system.RunnerState{system.RunnersRunning, system.RunnersPaused, system.RunnersDown} {
		p("platform_runner_state{state=\"%s\"} %d\n", st, b2i(m.Runner == st))
	}
	p("# HELP platform_ci_jobs_total CI jobs finished since the panel started, by result.\n# TYPE platform_ci_jobs_total counter\n")
	p("platform_ci_jobs_total{result=\"success\"} %d\n", m.Jobs["success"])
	p("platform_ci_jobs_total{result=\"failure\"} %d\n", m.Jobs["failure"])

	if ts, ok := s.lastSuccess(); ok {
		p("# HELP platform_backup_last_success_timestamp_seconds When the last backup reached OMV.\n# TYPE platform_backup_last_success_timestamp_seconds gauge\n")
		p("platform_backup_last_success_timestamp_seconds %d\n", ts.Unix())
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	// nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter -- text/plain metrics, never HTML
	_, _ = w.Write([]byte(b.String()))
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}
