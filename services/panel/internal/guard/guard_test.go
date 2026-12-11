package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

type rig struct {
	g     *Guard
	disk  *system.FakeDisk
	dk    *system.FakeDocker
	run   *system.FakeRunners
	clock time.Time
}

func newRig() *rig {
	r := &rig{disk: &system.FakeDisk{Val: 10 * gb}, run: &system.FakeRunners{},
		dk: &system.FakeDocker{List: []system.Container{
			{ID: "g1", Name: "glitchtip-web-1", Part: "glitchtip"},
			{ID: "c1", Name: "runner-a", Part: "ci"},
			{ID: "c2", Name: "testcontainers-pg", Part: "ci"},
		}},
		clock: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	r.g = New("/", r.disk, r.dk, r.run, settings.Defaults, func() time.Time { return r.clock })
	return r
}

func (r *rig) tick(free float64, after time.Duration) State {
	r.clock = r.clock.Add(after)
	r.disk.Set(uint64(free*gb), nil)
	return r.g.Tick(context.Background())
}

func TestUpperPausesAndPrunes(t *testing.T) {
	r := newRig()
	st := r.tick(2.0, 0) // under 2.5
	if st.Level != "upper" || !st.Paused || st.Trips != 1 {
		t.Fatalf("state %+v", st)
	}
	if r.run.PauseN != 1 || r.dk.Prunes != 1 || len(r.dk.Killed) != 0 {
		t.Fatalf("pause %d prunes %d killed %v", r.run.PauseN, r.dk.Prunes, r.dk.Killed)
	}
}

func TestLowerKillsOnlyCI(t *testing.T) {
	r := newRig()
	r.tick(1.0, 0) // under 1.5
	if len(r.dk.Killed) != 2 {
		t.Fatalf("killed %v", r.dk.Killed)
	}
	for _, id := range r.dk.Killed {
		if id == "g1" {
			t.Fatal("killed a GlitchTip container")
		}
	}
}

func TestResumesAfterFiveMinutesAbove(t *testing.T) {
	r := newRig()
	r.tick(2.0, 0)
	r.tick(4.0, time.Second)
	r.tick(4.0, 4*time.Minute)
	if r.run.ResumeN != 0 {
		t.Fatal("resumed too early")
	}
	st := r.tick(4.0, time.Minute+time.Second)
	if r.run.ResumeN != 1 || st.Paused || st.Level != "ok" {
		t.Fatalf("not resumed: %+v resume=%d", st, r.run.ResumeN)
	}
}

func TestFlappingDoesNotResumeEarly(t *testing.T) {
	r := newRig()
	r.tick(2.0, 0)
	r.tick(4.0, time.Second)
	r.tick(4.0, 4*time.Minute)
	r.tick(2.0, 10*time.Second) // dips again
	r.tick(4.0, 10*time.Second)
	r.tick(4.0, 4*time.Minute)
	if r.run.ResumeN != 0 {
		t.Fatal("resumed while free space was flapping")
	}
	if st := r.g.State(); st.Trips != 2 {
		t.Fatalf("trips %d", st.Trips)
	}
}

// Review Focus 2: an unreadable disk counts as low, never as fine.
func TestGuardFailsSafeOnReadError(t *testing.T) {
	r := newRig()
	r.disk.Set(0, errors.New("statfs: input/output error"))
	st := r.g.Tick(context.Background())
	if st.Level != "upper" || !st.Paused || st.ReadErr == "" || r.run.PauseN != 1 {
		t.Fatalf("state %+v pause=%d", st, r.run.PauseN)
	}
}

func TestDoesNotResumeOwnerPause(t *testing.T) {
	r := newRig()
	r.run.St = system.RunnersPaused // the owner paused before the trip
	r.tick(2.0, 0)
	r.tick(4.0, time.Second)
	r.tick(4.0, 6*time.Minute)
	if r.run.PauseN != 0 || r.run.ResumeN != 0 {
		t.Fatalf("guard touched the owner's pause: pause=%d resume=%d", r.run.PauseN, r.run.ResumeN)
	}
}

func TestOKDoesNothing(t *testing.T) {
	r := newRig()
	st := r.tick(8.0, 0)
	if st.Level != "ok" || st.Trips != 0 || r.run.PauseN != 0 || r.dk.Prunes != 0 {
		t.Fatalf("state %+v", st)
	}
}

// The panel restarts while the guard has the runners paused (an update does
// that): the new panel must still lift the guard's pause.
func TestGuardPauseSurvivesARestart(t *testing.T) {
	r := newRig()
	r.g.Mark = filepath.Join(t.TempDir(), "runners-paused-by-guard")
	r.tick(2.0, 0)
	if _, err := os.Stat(r.g.Mark); err != nil {
		t.Fatalf("no mark after the guard paused: %v", err)
	}
	r.run.St = system.RunnersPaused // what the flag file says after the restart

	mark := r.g.Mark
	r.g = New("/", r.disk, r.dk, r.run, settings.Defaults, func() time.Time { return r.clock })
	r.g.Mark = mark
	r.tick(4.0, time.Second)
	st := r.tick(4.0, 5*time.Minute+time.Second)
	if r.run.ResumeN != 1 || st.Paused {
		t.Fatalf("restarted panel did not resume the guard's pause: %+v resume=%d", st, r.run.ResumeN)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mark left behind: %v", err)
	}
}
