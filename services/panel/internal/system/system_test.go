package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestContainersClassify(t *testing.T) {
	x := &FakeExec{Answers: map[string]string{
		"docker ps": "a1\tglitchtip-web-1\tglitchtip\nb2\trunner-x\tci\nc3\ttestcontainers-pg\t\n",
	}}
	d := DockerCLI{X: x}
	ci, err := d.Containers(context.Background(), "ci")
	if err != nil {
		t.Fatal(err)
	}
	if len(ci) != 2 || ci[0].ID != "b2" || ci[1].ID != "c3" {
		t.Fatalf("ci containers: %+v", ci)
	}
	gt, _ := d.Containers(context.Background(), "glitchtip")
	if len(gt) != 1 || gt[0].ID != "a1" {
		t.Fatalf("glitchtip containers: %+v", gt)
	}
}

func TestPruneCIOnlyTouchesCI(t *testing.T) {
	x := &FakeExec{}
	if err := (DockerCLI{X: x}).PruneCI(context.Background(), 72*time.Hour, 2<<30); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"docker container prune -f --filter label!=homelab.part=glitchtip",
		"docker image prune -a -f --filter until=72h --filter label!=homelab.keep=1",
		"docker builder prune -a -f --max-used-space 2147483648",
	}
	if strings.Join(x.Calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(x.Calls, "\n"))
	}
}

func runners(t *testing.T) (OpenRCRunners, *FakeServices, *FakeExec) {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"init.d", "gh-runner", "lib"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	svc, x := &FakeServices{}, &FakeExec{}
	return OpenRCRunners{Svc: svc, X: x, Files: OSFiles{}, InitDir: filepath.Join(dir, "init.d"),
		EnvDir: filepath.Join(dir, "gh-runner"), Flag: filepath.Join(dir, "lib", "runners-paused")}, svc, x
}

func TestRunnersSetRemovesOldRepo(t *testing.T) {
	r, svc, x := runners(t)
	ctx := context.Background()
	if err := r.Set(ctx, []string{"a/one", "a/two"}, 2048, 3); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(r.EnvDir, "a__one.env"))
	if string(env) != "REPO=a/one\nJOB_MEM=2048m\nJOB_CPUS=3\n" {
		t.Fatalf("env: %q", env)
	}
	if err := r.Set(ctx, []string{"a/two"}, 2048, 3); err != nil {
		t.Fatal(err)
	}
	if got := r.Repos(); len(got) != 1 || got[0] != "a/two" {
		t.Fatalf("repos: %v", got)
	}
	if _, err := os.Lstat(filepath.Join(r.InitDir, "gh-runner.a__one")); !os.IsNotExist(err) {
		t.Fatal("old service link left")
	}
	joined := strings.Join(svc.Calls, "\n") + "\n" + strings.Join(x.Calls, "\n")
	for _, w := range []string{"stop gh-runner.a__one", "rc-update del gh-runner.a__one default"} {
		if !strings.Contains(joined, w) {
			t.Fatalf("missing %q in\n%s", w, joined)
		}
	}
}

func TestRunnersPauseSurvivesSet(t *testing.T) {
	r, svc, _ := runners(t)
	ctx := context.Background()
	_ = r.Set(ctx, []string{"a/one"}, 1024, 1)
	if err := r.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	svc.Calls = nil
	_ = r.Set(ctx, []string{"a/one"}, 2048, 2)
	if len(svc.Calls) != 0 {
		t.Fatalf("set restarted a paused runner: %v", svc.Calls)
	}
	if st, _ := r.State(ctx); st != RunnersPaused {
		t.Fatalf("state %s", st)
	}
	_ = r.Resume(ctx)
	if st, _ := r.State(ctx); st != RunnersRunning {
		t.Fatalf("state after resume %s", st)
	}
}

// Review Focus 1: a hanging NFS mount must not hang the panel.
func TestMountCheckTimesOut(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	m := MountCheck{Root: "/mnt/omv", Timeout: 2 * time.Second,
		probe: func(string, Disk) MountState { <-block; return MountState{Present: true} }}
	start := time.Now()
	s := m.Check(context.Background())
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Fatalf("took %s", took)
	}
	if s.Err != "timed out" || s.Present {
		t.Fatalf("state %+v", s)
	}
}

// fakeMounts points the probe at a mount table listing only these paths.
func fakeMounts(t *testing.T, paths ...string) {
	t.Helper()
	var b strings.Builder
	for i, p := range paths {
		fmt.Fprintf(&b, "%d 1 0:5%d / %s rw - ext4 /dev/x rw\n", 30+i, i, strings.ReplaceAll(p, " ", `\040`))
	}
	f := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(f, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	old := mountInfo
	mountInfo = f
	t.Cleanup(func() { mountInfo = old })
}

func TestMountCheckReal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "omv share")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeMounts(t, "/", dir)
	s := MountCheck{Root: dir, Timeout: time.Second, Disk: Statfs{}}.Check(context.Background())
	if !s.Present || !s.Writable || s.FreeBytes == 0 {
		t.Fatalf("state %+v", s)
	}
	missing := MountCheck{Root: filepath.Join(dir, "nope"), Timeout: time.Second, Disk: Statfs{}}.Check(context.Background())
	if missing.Present || missing.Err != "not mounted" {
		t.Fatalf("missing %+v", missing)
	}
}

// A folder at the share's path with no mount behind it is the box's own disk:
// the panel must not report it as the share.
func TestMountCheckPlainFolderIsNotMounted(t *testing.T) {
	dir := t.TempDir()
	fakeMounts(t, "/")
	s := MountCheck{Root: dir, Timeout: time.Second, Disk: Statfs{}}.Check(context.Background())
	if s.Present || s.Writable || s.Err != "not mounted" {
		t.Fatalf("plain folder reported as %+v", s)
	}
}

func TestWriteAtomicRenames(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "f.env")
	if err := (OSFiles{}).WriteAtomic(p, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, ok, err := (OSFiles{}).Read(p)
	if err != nil || !ok || string(b) != "A=1\n" {
		t.Fatalf("read %q %v %v", b, ok, err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	left, _ := filepath.Glob(filepath.Join(dir, "sub", ".*tmp*"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestPruneCIZeroDropsAllCache(t *testing.T) {
	x := &FakeExec{}
	if err := (DockerCLI{X: x}).PruneCI(context.Background(), 72*time.Hour, 0); err != nil {
		t.Fatal(err)
	}
	if last := x.Calls[len(x.Calls)-1]; last != "docker builder prune -a -f" {
		t.Fatalf("last call %q", last)
	}
}
