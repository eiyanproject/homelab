package web

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// Monitor checks the parts every 30 s, so pages and /metrics read a cached
// answer instead of waiting on Docker.
type Monitor struct {
	Docker       system.Docker
	Runners      system.Runners
	GlitchtipURL string
	MeminfoPath  string // /proc/meminfo (lxcfs shows the container's own)
	Now          func() time.Time

	mu    sync.Mutex
	st    MonitorState
	since time.Time
}

// MonitorState is the last check.
type MonitorState struct {
	Checked     time.Time          `json:"checked"`
	DockerUp    bool               `json:"docker_up"`
	GlitchtipUp bool               `json:"glitchtip_up"`
	Runner      system.RunnerState `json:"runner_state"`
	MemTotal    uint64             `json:"mem_total_bytes"`
	MemAvail    uint64             `json:"mem_available_bytes"`
	Jobs        map[string]int     `json:"ci_jobs"` // since the panel started: success, failure
}

func NewMonitor(dk system.Docker, rn system.Runners, url string, now func() time.Time) *Monitor {
	return &Monitor{Docker: dk, Runners: rn, GlitchtipURL: url, MeminfoPath: "/proc/meminfo", Now: now,
		st: MonitorState{Jobs: map[string]int{"success": 0, "failure": 0}, Runner: system.RunnersDown}, since: now()}
}

func (m *Monitor) Tick(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	now := m.Now()
	dockerUp := m.Docker.Ping(ctx) == nil
	gtUp := glitchtipUp(ctx, m.GlitchtipURL)
	rs, err := m.Runners.State(ctx)
	if err != nil {
		slog.Warn("monitor: runner state", "err", err)
	}
	var done []system.Finished
	if dockerUp {
		if done, err = m.Docker.FinishedCI(ctx, m.since); err != nil {
			slog.Warn("monitor: finished jobs", "err", err)
		}
	}
	total, avail := readMeminfo(m.MeminfoPath)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Checked, m.st.DockerUp, m.st.GlitchtipUp, m.st.Runner = now, dockerUp, gtUp, rs
	m.st.MemTotal, m.st.MemAvail = total, avail
	for _, f := range done {
		if f.ExitCode == 0 {
			m.st.Jobs["success"]++
		} else {
			m.st.Jobs["failure"]++
		}
	}
	if err == nil {
		m.since = now
	}
}

func (m *Monitor) State() MonitorState {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.st
	st.Jobs = map[string]int{}
	for k, v := range m.st.Jobs {
		st.Jobs[k] = v
	}
	return st
}

func (m *Monitor) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func readMeminfo(path string) (total, avail uint64) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		switch k {
		case "MemTotal":
			total = n * 1024
		case "MemAvailable":
			avail = n * 1024
		}
	}
	return total, avail
}
