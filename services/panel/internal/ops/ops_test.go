package ops

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

type memStore struct {
	mu    sync.Mutex
	cur   settings.Settings
	puts  int
	audit []string
}

func (m *memStore) Settings() (settings.Settings, error) { return m.cur, nil }
func (m *memStore) PutSettings(s settings.Settings, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cur, m.puts = s, m.puts+1
	return nil
}
func (m *memStore) Audit(actor, action, detail, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = append(m.audit, actor+"|"+action+"|"+detail)
	return nil
}

type rig struct {
	o     *Ops
	st    *memStore
	files *system.FakeFiles
	svc   *system.FakeServices
	run   *system.FakeRunners
	x     *system.FakeExec
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: &memStore{cur: settings.Defaults()}, svc: &system.FakeServices{}, run: &system.FakeRunners{}, x: &system.FakeExec{},
		files: &system.FakeFiles{M: map[string][]byte{
			"/etc/glitchtip/env": []byte("SECRET_KEY=s\n"),
			"/etc/crontabs/root": []byte("*/15 * * * * run-parts /etc/periodic/15min\n"),
		}}}
	r.o = &Ops{Store: r.st, Files: r.files, Services: r.svc, Runners: r.run, X: r.x, P: DefaultPaths(),
		After: func(_ time.Duration, f func()) { f() }}
	if err := r.o.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.svc.Calls = nil
	return r
}

func (r *rig) file(p string) string { b, _, _ := r.files.Read(p); return string(b) }

func TestSyncRendersEverything(t *testing.T) {
	r := newRig(t)
	gt := r.file("/etc/glitchtip/env")
	if !strings.HasPrefix(gt, "SECRET_KEY=s\n") || !strings.Contains(gt, "GLITCHTIP_MAX_EVENT_LIFE_DAYS=30\n") {
		t.Fatalf("glitchtip env:\n%s", gt)
	}
	cron := r.file("/etc/crontabs/root")
	if !strings.Contains(cron, "run-parts") || !strings.Contains(cron, "30 2 * * * /opt/platform/backup.sh") ||
		!strings.Contains(cron, "30 3 * * * /opt/platform/cleanup.sh") {
		t.Fatalf("crontab:\n%s", cron)
	}
	if r.file("/opt/glitchtip/.env") != "GLITCHTIP_UPLOADS=/mnt/omv/glitchtip/uploads\n" {
		t.Fatalf("compose env: %q", r.file("/opt/glitchtip/.env"))
	}
	if len(r.run.SetRepos) != 1 || r.run.Mem != 2048 || r.run.CPUs != 3 {
		t.Fatalf("runners: %+v", r.run)
	}
}

func TestApplyRendersOnlyChanged(t *testing.T) {
	r := newRig(t)
	next := r.st.cur
	next.BackupTime = "04:05"
	if err := r.o.ApplySettings(context.Background(), next, "owner", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.file("/etc/crontabs/root"), "5 4 * * * /opt/platform/backup.sh") {
		t.Fatalf("crontab:\n%s", r.file("/etc/crontabs/root"))
	}
	if strings.Count(r.file("/etc/crontabs/root"), blockBegin) != 1 {
		t.Fatal("block duplicated")
	}
	if len(r.svc.Calls) != 0 {
		t.Fatalf("restarted for a cron change: %v", r.svc.Calls)
	}
	if r.st.puts != 1 || !strings.Contains(r.st.audit[0], "backup_time: 02:30 -> 04:05") {
		t.Fatalf("store/audit: %d %v", r.st.puts, r.st.audit)
	}
}

func TestFailedRestartRollsBack(t *testing.T) {
	r := newRig(t)
	before := r.file("/etc/glitchtip/env")
	r.svc.FailOn = map[string]bool{"restart glitchtip": true}
	next := r.st.cur
	next.EventDays = 7
	err := r.o.ApplySettings(context.Background(), next, "owner", "")
	if err == nil {
		t.Fatal("want an error")
	}
	if r.file("/etc/glitchtip/env") != before {
		t.Fatalf("file not rolled back:\n%s", r.file("/etc/glitchtip/env"))
	}
	if r.st.puts != 0 || r.st.cur.EventDays != 30 {
		t.Fatal("store changed after a failed apply")
	}
	if !strings.Contains(r.st.audit[0], "refused") {
		t.Fatalf("audit %v", r.st.audit)
	}
}

func TestFailedRunnerSetRestoresOld(t *testing.T) {
	r := newRig(t)
	r.run.SetErr = errors.New("rc-update failed")
	next := r.st.cur
	next.Repos = []string{"a/b", "c/d"}
	if err := r.o.ApplySettings(context.Background(), next, "owner", ""); err == nil {
		t.Fatal("want an error")
	}
	if r.st.puts != 0 {
		t.Fatal("store changed")
	}
}

func TestInvalidRefused(t *testing.T) {
	r := newRig(t)
	next := r.st.cur
	next.EventDays = 0
	if err := r.o.ApplySettings(context.Background(), next, "owner", ""); err == nil {
		t.Fatal("invalid settings applied")
	}
}

func TestActionAudited(t *testing.T) {
	r := newRig(t)
	r.x.Answers = map[string]string{"/opt/platform/backup.sh": "dumping\nbackup ok: glitchtip-x.tar.age\n"}
	res, err := r.o.Do(context.Background(), "backup_now", "", "key:command-center", "10.0.0.1")
	if err != nil || !res.OK || res.Message != "backup ok: glitchtip-x.tar.age" {
		t.Fatalf("%+v %v", res, err)
	}
	if r.st.audit[0] != "key:command-center|backup_now|backup ok: glitchtip-x.tar.age" {
		t.Fatalf("audit %v", r.st.audit)
	}
}

func TestScriptFailureReported(t *testing.T) {
	r := newRig(t)
	r.x.Fail = map[string]error{"/opt/platform/restore-test.sh": errors.New("exit status 1")}
	res, err := r.o.Do(context.Background(), "restore_test", "", "owner", "")
	if err != nil || res.OK {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestUnknownActionRejected(t *testing.T) {
	r := newRig(t)
	if _, err := r.o.Do(context.Background(), "rm_rf", "", "owner", ""); !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("err %v", err)
	}
	if _, err := r.o.Do(context.Background(), "restart", "postgres", "owner", ""); !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("err %v", err)
	}
	if len(r.st.audit) != 0 {
		t.Fatal("unknown action audited as done")
	}
}

func TestRestartPanelLater(t *testing.T) {
	r := newRig(t)
	if _, err := r.o.Do(context.Background(), "restart", "panel", "owner", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.svc.Calls) != 1 || r.svc.Calls[0] != "restart platform-panel" {
		t.Fatalf("calls %v", r.svc.Calls)
	}
}

func TestCronLine(t *testing.T) {
	if got := cronLine("00:00", "x"); got != "0 0 * * * x\n" {
		t.Fatalf("%q", got)
	}
	if got := cronLine("23:59", "x"); got != "59 23 * * * x\n" {
		t.Fatalf("%q", got)
	}
}

type fakeMounter struct {
	got share.Config
	err error
}

func (f *fakeMounter) Mount(_ context.Context, c share.Config) error { f.got = c; return f.err }

func TestShareMountMakesFoldersAndRestartsGlitchTip(t *testing.T) {
	r := newRig(t)
	dir := t.TempDir()
	r.st.cur.BackupDir, r.st.cur.UploadsDir = dir+"/backups", dir+"/glitchtip/uploads"
	m := &fakeMounter{}
	r.o.Share = m
	r.o.ShareConfig = func() (share.Config, error) { return share.Config{Address: "//h/s"}, nil }
	res, err := r.o.Do(context.Background(), "share_mount", "", "owner", "1.2.3.4")
	if err != nil || !res.OK || m.got.Address != "//h/s" {
		t.Fatalf("%+v %v", res, err)
	}
	for _, d := range []string{r.st.cur.BackupDir, r.st.cur.UploadsDir} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Fatalf("%s not made", d)
		}
	}
	if strings.Join(r.svc.Calls, ";") != "restart glitchtip" {
		t.Fatalf("services: %v", r.svc.Calls)
	}
	if last := r.st.audit[len(r.st.audit)-1]; !strings.HasPrefix(last, "owner|share_mount|share mounted") {
		t.Fatalf("audit: %s", last)
	}
}

func TestShareMountFailureLeavesGlitchTipAlone(t *testing.T) {
	r := newRig(t)
	r.o.Share = &fakeMounter{err: errors.New("mount error(112): Host is down")}
	r.o.ShareConfig = func() (share.Config, error) { return share.Config{Address: "//h/s"}, nil }
	res, err := r.o.Do(context.Background(), "share_mount", "", "owner", "")
	if err != nil || res.OK || !strings.Contains(res.Message, "Host is down") {
		t.Fatalf("%+v %v", res, err)
	}
	if len(r.svc.Calls) != 0 {
		t.Fatalf("services: %v", r.svc.Calls)
	}
}

func TestShareMountWithoutAManagerIsUnknown(t *testing.T) {
	r := newRig(t)
	if _, err := r.o.Do(context.Background(), "share_mount", "", "owner", ""); !errors.Is(err, ErrUnknownAction) {
		t.Fatalf("%v", err)
	}
}
