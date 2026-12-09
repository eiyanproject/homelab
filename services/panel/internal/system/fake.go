package system

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"
)

// Fakes for tests across the panel. Each records what was asked of it.

// FakeExec answers by command prefix and records every call as one string.
type FakeExec struct {
	mu      sync.Mutex
	Calls   []string
	Answers map[string]string // prefix -> output
	Fail    map[string]error  // prefix -> error
}

func (f *FakeExec) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.Calls = append(f.Calls, line)
	for p, err := range f.Fail {
		if strings.HasPrefix(line, p) {
			return nil, err
		}
	}
	for p, out := range f.Answers {
		if strings.HasPrefix(line, p) {
			return []byte(out), nil
		}
	}
	return nil, nil
}

type FakeDocker struct {
	mu       sync.Mutex
	PingErr  error
	List     []Container
	Killed   []string
	Prunes   int
	Finished []Finished
}

func (f *FakeDocker) Ping(context.Context) error { return f.PingErr }

func (f *FakeDocker) Containers(_ context.Context, part string) ([]Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Container
	for _, c := range f.List {
		if part == "" || c.Part == part {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *FakeDocker) Kill(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Killed = append(f.Killed, id)
	return nil
}

func (f *FakeDocker) PruneCI(context.Context, time.Duration, int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Prunes++
	return nil
}

func (f *FakeDocker) FinishedCI(_ context.Context, since time.Time) ([]Finished, error) {
	var out []Finished
	for _, x := range f.Finished {
		if !x.At.Before(since) {
			out = append(out, x)
		}
	}
	return out, nil
}

type FakeServices struct {
	mu      sync.Mutex
	Calls   []string
	FailOn  map[string]bool // "restart glitchtip" -> fail
	Stopped map[string]bool
}

func (f *FakeServices) do(verb, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, verb+" "+name)
	if f.Stopped == nil {
		f.Stopped = map[string]bool{}
	}
	if f.FailOn[verb+" "+name] {
		return errors.New(verb + " " + name + " failed")
	}
	f.Stopped[name] = verb == "stop"
	return nil
}

func (f *FakeServices) Start(_ context.Context, n string) error   { return f.do("start", n) }
func (f *FakeServices) Stop(_ context.Context, n string) error    { return f.do("stop", n) }
func (f *FakeServices) Restart(_ context.Context, n string) error { return f.do("restart", n) }
func (f *FakeServices) Running(_ context.Context, n string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.Stopped[n], nil
}

type FakeRunners struct {
	mu        sync.Mutex
	St        RunnerState
	SetRepos  []string
	SetErr    error
	PauseN    int
	ResumeN   int
	Mem, CPUs int
}

func (f *FakeRunners) Set(_ context.Context, repos []string, mem, cpus int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SetErr != nil {
		return f.SetErr
	}
	f.SetRepos, f.Mem, f.CPUs = append([]string(nil), repos...), mem, cpus
	return nil
}
func (f *FakeRunners) Pause(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PauseN++
	f.St = RunnersPaused
	return nil
}
func (f *FakeRunners) Resume(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ResumeN++
	f.St = RunnersRunning
	return nil
}
func (f *FakeRunners) State(context.Context) (RunnerState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.St == "" {
		return RunnersRunning, nil
	}
	return f.St, nil
}
func (f *FakeRunners) Repos() []string { return f.SetRepos }

type FakeDisk struct {
	mu  sync.Mutex
	Val uint64
	Err error
}

func (f *FakeDisk) Set(v uint64, err error) { f.mu.Lock(); f.Val, f.Err = v, err; f.mu.Unlock() }
func (f *FakeDisk) Free(string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Val, f.Err
}

type FakeMount struct{ S MountState }

func (f FakeMount) Check(context.Context) MountState { return f.S }

// FakeFiles keeps files in memory.
type FakeFiles struct {
	mu   sync.Mutex
	M    map[string][]byte
	Fail map[string]bool
}

func (f *FakeFiles) WriteAtomic(p string, data []byte, _ os.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Fail[p] {
		return errors.New("write " + p + " failed")
	}
	if f.M == nil {
		f.M = map[string][]byte{}
	}
	f.M[p] = append([]byte(nil), data...)
	return nil
}

func (f *FakeFiles) Read(p string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.M[p]
	return append([]byte(nil), b...), ok, nil
}

func (f *FakeFiles) Remove(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.M, p)
	return nil
}
