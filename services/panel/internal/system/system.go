// Package system is everything the panel does to the box: Docker, OpenRC
// services, the runner services, free disk space, the OMV mount and files.
// Each part is an interface so the rest of the panel is tested with fakes.
package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Exec runs a command and returns its combined output.
type Exec interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// OSExec runs real commands.
type OSExec struct{}

func (OSExec) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- callers pass fixed commands (docker, rc-service, the platform scripts); repo names are validated in settings
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// ---- Docker ----

// Container is one container and which part of the box it belongs to:
// "glitchtip" when labelled homelab.part=glitchtip, otherwise "ci" (the
// runners and anything a job started through the socket, e.g. Testcontainers).
type Container struct {
	ID, Name, Part string
}

// Finished is a runner container that exited (one CI job).
type Finished struct {
	ID       string
	ExitCode int
	At       time.Time
}

type Docker interface {
	Ping(ctx context.Context) error
	Containers(ctx context.Context, part string) ([]Container, error)
	Kill(ctx context.Context, id string) error
	// PruneCI removes stopped non-GlitchTip containers, images older than
	// unused that no container uses (never ones labelled homelab.keep=1), and
	// build cache above keepCacheBytes.
	PruneCI(ctx context.Context, unused time.Duration, keepCacheBytes int64) error
	FinishedCI(ctx context.Context, since time.Time) ([]Finished, error)
}

type DockerCLI struct{ X Exec }

func (d DockerCLI) Ping(ctx context.Context) error {
	_, err := d.X.Run(ctx, "docker", "info", "--format", "{{.ServerVersion}}")
	return err
}

func (d DockerCLI) Containers(ctx context.Context, part string) ([]Container, error) {
	out, err := d.X.Run(ctx, "docker", "ps", "-a", "--format", `{{.ID}}	{{.Names}}	{{.Label "homelab.part"}}`)
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}
	var cs []Container
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		p := "ci"
		if len(f) > 2 && f[2] == "glitchtip" {
			p = "glitchtip"
		}
		if part == "" || part == p {
			cs = append(cs, Container{ID: f[0], Name: f[1], Part: p})
		}
	}
	return cs, nil
}

func (d DockerCLI) Kill(ctx context.Context, id string) error {
	_, err := d.X.Run(ctx, "docker", "kill", id)
	return err
}

// PruneCI keeps at most keepCacheBytes of build cache; 0 drops all of it.
// -a --max-used-space, not --keep-storage: on current Docker that old name means
// "always keep at least", so it trimmed nothing.
func (d DockerCLI) PruneCI(ctx context.Context, unused time.Duration, keepCacheBytes int64) error {
	cache := []string{"docker", "builder", "prune", "-a", "-f", "--max-used-space", fmt.Sprintf("%d", keepCacheBytes)}
	if keepCacheBytes <= 0 {
		cache = []string{"docker", "builder", "prune", "-a", "-f"}
	}
	cmds := [][]string{
		{"docker", "container", "prune", "-f", "--filter", "label!=homelab.part=glitchtip"},
		{"docker", "image", "prune", "-a", "-f", "--filter", fmt.Sprintf("until=%dh", int(unused.Hours())), "--filter", "label!=homelab.keep=1"},
		cache,
	}
	var errs []error
	for _, c := range cmds {
		if out, err := d.X.Run(ctx, c[0], c[1:]...); err != nil {
			errs = append(errs, fmt.Errorf("%s: %v: %s", strings.Join(c[1:3], " "), err, bytes.TrimSpace(out)))
		}
	}
	return errors.Join(errs...)
}

func (d DockerCLI) FinishedCI(ctx context.Context, since time.Time) ([]Finished, error) {
	out, err := d.X.Run(ctx, "docker", "events", "--since", fmt.Sprint(since.Unix()), "--until", fmt.Sprint(time.Now().Unix()),
		"--filter", "type=container", "--filter", "event=die", "--filter", "label=homelab.part=ci",
		"--format", `{{.Actor.ID}}	{{index .Actor.Attributes "exitCode"}}	{{.Time}}`)
	if err != nil {
		return nil, fmt.Errorf("docker events: %w", err)
	}
	var fs []Finished
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			continue
		}
		var code, at int64
		_, _ = fmt.Sscan(f[1], &code)
		_, _ = fmt.Sscan(f[2], &at)
		fs = append(fs, Finished{ID: f[0], ExitCode: int(code), At: time.Unix(at, 0)})
	}
	return fs, nil
}

// ---- OpenRC services ----

type Services interface {
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string) error
	Restart(ctx context.Context, name string) error
	Running(ctx context.Context, name string) (bool, error)
}

type OpenRC struct{ X Exec }

func (o OpenRC) rc(ctx context.Context, name, verb string) error {
	out, err := o.X.Run(ctx, "rc-service", name, verb)
	if err != nil {
		return fmt.Errorf("rc-service %s %s: %v: %s", name, verb, err, bytes.TrimSpace(out))
	}
	return nil
}

func (o OpenRC) Start(ctx context.Context, n string) error   { return o.rc(ctx, n, "start") }
func (o OpenRC) Stop(ctx context.Context, n string) error    { return o.rc(ctx, n, "stop") }
func (o OpenRC) Restart(ctx context.Context, n string) error { return o.rc(ctx, n, "restart") }

func (o OpenRC) Running(ctx context.Context, n string) (bool, error) {
	_, err := o.X.Run(ctx, "rc-service", n, "status")
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return false, nil
	}
	return err == nil, err
}

// ---- runners ----

type RunnerState string

const (
	RunnersRunning RunnerState = "running"
	RunnersPaused  RunnerState = "paused"
	RunnersDown    RunnerState = "down"
)

type Runners interface {
	Set(ctx context.Context, repos []string, memMiB, cpus int) error
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	State(ctx context.Context) (RunnerState, error)
	Repos() []string
}

// OpenRCRunners runs one OpenRC service per repo, gh-runner.<owner>__<repo>,
// a symlink to the gh-runner script that Ansible installs. Each reads
// /etc/gh-runner/<owner>__<repo>.env.
type OpenRCRunners struct {
	Svc     Services
	X       Exec
	Files   Files
	InitDir string // /etc/init.d
	EnvDir  string // /etc/gh-runner
	Flag    string // /var/lib/platform/runners-paused
}

func Slug(repo string) string { return strings.ReplaceAll(repo, "/", "__") }

// Repos lists the repos that have a runner service now.
func (r OpenRCRunners) Repos() []string {
	m, _ := filepath.Glob(filepath.Join(r.InitDir, "gh-runner.*"))
	var out []string
	for _, p := range m {
		out = append(out, strings.Replace(strings.TrimPrefix(filepath.Base(p), "gh-runner."), "__", "/", 1))
	}
	sort.Strings(out)
	return out
}

func (r OpenRCRunners) paused() bool {
	_, err := os.Stat(r.Flag)
	return err == nil
}

func (r OpenRCRunners) Set(ctx context.Context, repos []string, memMiB, cpus int) error {
	want := map[string]bool{}
	var errs []error
	for _, repo := range repos {
		want[repo] = true
		slug := Slug(repo)
		env := fmt.Sprintf("REPO=%s\nJOB_MEM=%dm\nJOB_CPUS=%d\n", repo, memMiB, cpus)
		if err := r.Files.WriteAtomic(filepath.Join(r.EnvDir, slug+".env"), []byte(env), 0o644); err != nil {
			errs = append(errs, err)
			continue
		}
		link := filepath.Join(r.InitDir, "gh-runner."+slug)
		if _, err := os.Lstat(link); err != nil {
			if err := os.Symlink("gh-runner", link); err != nil {
				errs = append(errs, err)
				continue
			}
			if out, err := r.X.Run(ctx, "rc-update", "add", "gh-runner."+slug, "default"); err != nil {
				errs = append(errs, fmt.Errorf("rc-update add: %v: %s", err, out))
			}
		}
		if !r.paused() {
			errs = append(errs, r.Svc.Restart(ctx, "gh-runner."+slug))
		}
	}
	for _, repo := range r.Repos() {
		if want[repo] {
			continue
		}
		slug := Slug(repo)
		_ = r.Svc.Stop(ctx, "gh-runner."+slug)
		if out, err := r.X.Run(ctx, "rc-update", "del", "gh-runner."+slug, "default"); err != nil {
			errs = append(errs, fmt.Errorf("rc-update del: %v: %s", err, out))
		}
		errs = append(errs, os.Remove(filepath.Join(r.InitDir, "gh-runner."+slug)))
		_ = os.Remove(filepath.Join(r.EnvDir, slug+".env"))
	}
	return errors.Join(errs...)
}

func (r OpenRCRunners) Pause(ctx context.Context) error {
	if err := r.Files.WriteAtomic(r.Flag, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return err
	}
	var errs []error
	for _, repo := range r.Repos() {
		errs = append(errs, r.Svc.Stop(ctx, "gh-runner."+Slug(repo)))
	}
	return errors.Join(errs...)
}

func (r OpenRCRunners) Resume(ctx context.Context) error {
	if err := os.Remove(r.Flag); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var errs []error
	for _, repo := range r.Repos() {
		errs = append(errs, r.Svc.Start(ctx, "gh-runner."+Slug(repo)))
	}
	return errors.Join(errs...)
}

func (r OpenRCRunners) State(ctx context.Context) (RunnerState, error) {
	if r.paused() {
		return RunnersPaused, nil
	}
	repos := r.Repos()
	if len(repos) == 0 {
		return RunnersDown, nil
	}
	for _, repo := range repos {
		ok, err := r.Svc.Running(ctx, "gh-runner."+Slug(repo))
		if err != nil {
			return RunnersDown, err
		}
		if !ok {
			return RunnersDown, nil
		}
	}
	return RunnersRunning, nil
}

// ---- disk ----

type Disk interface {
	Free(path string) (uint64, error)
}

type Statfs struct{}

func (Statfs) Free(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

// ---- OMV mount ----

// MountState is what the panel knows about /mnt/omv.
type MountState struct {
	Present   bool   `json:"present"`
	Writable  bool   `json:"writable"`
	FreeBytes uint64 `json:"free_bytes"`
	Err       string `json:"error,omitempty"`
}

type Mount interface {
	Check(ctx context.Context) MountState
}

// MountCheck looks at the mount with a time limit, because a stat on a dead
// NFS mount can block for good: the panel must keep answering (Review Focus 1).
type MountCheck struct {
	Root    string
	Timeout time.Duration
	Disk    Disk
	// probe does the slow part; tests replace it.
	probe func(root string, d Disk) MountState
}

// mountInfo lists this process's mounts; tests point it at a file of their own.
var mountInfo = "/proc/self/mountinfo"

// isMountPoint says whether root is a mount point. A plain folder at the same
// path is not the share: writing there would fill the box's own small disk.
func isMountPoint(root string) bool {
	b, err := os.ReadFile(mountInfo)
	if err != nil {
		return false
	}
	want := filepath.Clean(root)
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		// mountinfo writes a space in a path as the four characters \040.
		if len(f) > 4 && strings.ReplaceAll(f[4], `\040`, " ") == want {
			return true
		}
	}
	return false
}

// IsMountPoint is isMountPoint for other packages (the share's state).
func IsMountPoint(root string) bool { return isMountPoint(root) }

func defaultProbe(root string, d Disk) MountState {
	var s MountState
	if !isMountPoint(root) {
		s.Err = "not mounted"
		return s
	}
	fi, err := os.Stat(root)
	if err != nil || !fi.IsDir() {
		s.Err = "not mounted"
		return s
	}
	s.Present = true
	f, err := os.CreateTemp(root, ".panel-write-test-*")
	if err != nil {
		s.Err = "not writable"
	} else {
		_ = f.Close()
		_ = os.Remove(f.Name())
		s.Writable = true
	}
	if free, err := d.Free(root); err == nil {
		s.FreeBytes = free
	}
	return s
}

func (m MountCheck) Check(ctx context.Context) MountState {
	probe := m.probe
	if probe == nil {
		probe = defaultProbe
	}
	ch := make(chan MountState, 1)
	go func() { ch <- probe(m.Root, m.Disk) }()
	select {
	case s := <-ch:
		return s
	case <-time.After(m.Timeout):
		return MountState{Err: "timed out"}
	case <-ctx.Done():
		return MountState{Err: "timed out"}
	}
}

// ---- files ----

type Files interface {
	WriteAtomic(path string, data []byte, mode os.FileMode) error
	Read(path string) ([]byte, bool, error) // ok=false when it does not exist
	Remove(path string) error
}

// OSFiles writes through a temp file in the same folder and a rename, so a
// crash never leaves half a file.
type OSFiles struct{}

func (OSFiles) WriteAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (OSFiles) Read(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func (OSFiles) Remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
