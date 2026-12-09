// Package guard keeps CI from filling the box's disk and stopping GlitchTip.
// Docker can't cap a container's disk on ext4/LVM-thin, so the panel watches
// free space instead:
//   - under the upper floor: pause the runners and clean up CI images;
//   - under the lower floor: also kill every non-GlitchTip container;
//   - back above the upper floor for 5 minutes: resume, if the guard paused it.
//
// It never touches containers labelled homelab.part=glitchtip.
package guard

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// ResumeAfter is how long free space must stay above the upper floor.
const ResumeAfter = 5 * time.Minute

const gb = 1 << 30

// State is what the guard last saw.
type State struct {
	Level     string `json:"level"` // ok, upper, lower
	FreeBytes uint64 `json:"free_bytes"`
	Paused    bool   `json:"paused_by_guard"`
	Trips     int    `json:"trips"`
	ReadErr   string `json:"read_error,omitempty"`
}

type Guard struct {
	Path    string
	disk    system.Disk
	docker  system.Docker
	runners system.Runners
	cfg     func() settings.Settings
	now     func() time.Time

	mu         sync.Mutex
	st         State
	aboveSince time.Time
}

func New(path string, d system.Disk, dk system.Docker, r system.Runners,
	cfg func() settings.Settings, now func() time.Time) *Guard {
	return &Guard{Path: path, disk: d, docker: dk, runners: r, cfg: cfg, now: now, st: State{Level: "ok"}}
}

// State returns a copy of the last state.
func (g *Guard) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.st
}

// Tick reads free space once and acts on it.
func (g *Guard) Tick(ctx context.Context) State {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.cfg()
	upper := uint64(c.GuardUpperGB * gb)
	lower := uint64(c.GuardLowerGB * gb)

	free, err := g.disk.Free(g.Path)
	level := "ok"
	g.st.ReadErr = ""
	switch {
	case err != nil:
		// Can't tell: act as if low (Review Focus 2), never as if fine.
		level = "upper"
		g.st.ReadErr = err.Error()
		slog.Warn("guard: free space unreadable, pausing CI", "err", err)
	case free < lower:
		level = "lower"
	case free < upper:
		level = "upper"
	}
	g.st.FreeBytes = free

	if level != "ok" {
		g.aboveSince = time.Time{}
		if g.st.Level == "ok" {
			g.st.Trips++
			slog.Warn("guard: tripped", "level", level, "free_bytes", free)
		}
		g.pause(ctx)
		if err := g.docker.PruneCI(ctx, time.Duration(c.CleanupUnusedDays)*24*time.Hour, 2*gb); err != nil {
			slog.Warn("guard: clean-up", "err", err)
		}
		if level == "lower" {
			g.killCI(ctx)
		}
	} else if g.st.Paused {
		if g.aboveSince.IsZero() {
			g.aboveSince = g.now()
		}
		if g.now().Sub(g.aboveSince) >= ResumeAfter {
			if err := g.runners.Resume(ctx); err != nil {
				slog.Warn("guard: resume", "err", err)
			} else {
				g.st.Paused = false
				slog.Info("guard: free space back, runners resumed", "free_bytes", free)
			}
		}
	}
	g.st.Level = level
	return g.st
}

// pause stops the runners, remembering only a pause the guard made itself:
// a pause the owner set stays the owner's.
func (g *Guard) pause(ctx context.Context) {
	if g.st.Paused {
		return
	}
	st, err := g.runners.State(ctx)
	if err == nil && st == system.RunnersPaused {
		return
	}
	if err := g.runners.Pause(ctx); err != nil {
		slog.Warn("guard: pause", "err", err)
		return
	}
	g.st.Paused = true
}

func (g *Guard) killCI(ctx context.Context) {
	cs, err := g.docker.Containers(ctx, "ci")
	if err != nil {
		slog.Warn("guard: list containers", "err", err)
		return
	}
	for _, c := range cs {
		if c.Part != "ci" {
			continue
		}
		if err := g.docker.Kill(ctx, c.ID); err != nil {
			slog.Warn("guard: kill", "container", c.Name, "err", err)
		}
	}
}

// Run ticks until ctx ends.
func (g *Guard) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		g.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
