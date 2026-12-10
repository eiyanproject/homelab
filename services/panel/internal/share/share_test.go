package share

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormaliseAddress(t *testing.T) {
	good := map[string]string{
		`\\192.168.0.100\HDD1`:         "//192.168.0.100/HDD1",
		`//nas.lan/homelab/platform/`:  "//nas.lan/homelab/platform",
		`smb://192.168.0.100/My Share`: "//192.168.0.100/My Share",
		"  ":                           "",
	}
	for in, want := range good {
		if got, err := NormaliseAddress(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"192.168.0.100/x", `\\host`, `//host/../etc`, `//ho st/x`, `//host/a,b`, "//host/x\ny"} {
		if _, err := NormaliseAddress(in); err == nil {
			t.Errorf("%q: accepted", in)
		}
	}
}

func TestValidateKeepsThePanelsOwnOptions(t *testing.T) {
	for _, o := range []string{"uid=5", "credentials=/x", "ro", "vers=3.0,password=x", "a b"} {
		if _, err := (Config{Address: "//h/s", Options: o}).Validate(); err == nil {
			t.Errorf("options %q accepted", o)
		}
	}
	for _, c := range []Config{{Address: "//h/s", Username: "a,b"}, {Address: "//h/s", Password: "a\nb"}} {
		if _, err := c.Validate(); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	c, err := (Config{Address: `\\h\s`, Username: " me ", Options: "vers=3.0"}).Validate()
	if err != nil || c.Address != "//h/s" || c.Username != "me" {
		t.Fatalf("%+v %v", c, err)
	}
}

// fakeExec records each command; for mount it also reads the credentials
// file while it exists, as mount would.
type fakeExec struct {
	mu      sync.Mutex
	calls   []string
	cred    string
	credMod os.FileMode
	credAt  string
	fail    map[string]string // command -> output, and an error
}

func (f *fakeExec) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if name == "mount" {
		opts := args[len(args)-1]
		for _, o := range strings.Split(opts, ",") {
			if p, ok := strings.CutPrefix(o, "credentials="); ok {
				f.credAt = p
				b, _ := os.ReadFile(p)
				f.cred = string(b)
				if fi, err := os.Stat(p); err == nil {
					f.credMod = fi.Mode().Perm()
				}
			}
		}
	}
	if out, ok := f.fail[name]; ok {
		return []byte(out), errors.New("exit status 32")
	}
	return nil, nil
}

func manager(t *testing.T, x *fakeExec, mounted bool) *Manager {
	dir := t.TempDir()
	return &Manager{X: x, Root: dir + "/omv", RunDir: dir + "/run",
		Mounted: func(string) bool { return mounted }, Now: func() time.Time { return time.Unix(1700000000, 0) }}
}

var cfg = Config{Address: "//192.168.0.100/homelab", Username: "backup", Password: "s3cret", Domain: "WG", Options: "vers=3.0"}

func TestMountUsesAShortLivedCredentialsFile(t *testing.T) {
	x := &fakeExec{}
	m := manager(t, x, false)
	if err := m.Mount(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(x.calls) != 1 || !strings.HasPrefix(x.calls[0], "mount -t cifs //192.168.0.100/homelab "+m.Root+" -o credentials=") {
		t.Fatalf("calls: %v", x.calls)
	}
	if strings.Contains(x.calls[0], "s3cret") {
		t.Fatal("password on the command line")
	}
	if !strings.HasSuffix(x.calls[0], ",uid=0,gid=0,file_mode=0770,dir_mode=0770,iocharset=utf8,rw,vers=3.0") {
		t.Fatalf("options: %s", x.calls[0])
	}
	if x.cred != "username=backup\npassword=s3cret\ndomain=WG\n" || x.credMod != 0o600 {
		t.Fatalf("credentials file: %q %v", x.cred, x.credMod)
	}
	if _, err := os.Stat(x.credAt); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("credentials file left behind")
	}
	st := m.State()
	if !st.EverChecked || st.LastError != "" || st.CheckedAt.IsZero() {
		t.Fatalf("state: %+v", st)
	}
}

func TestFailedMountIsOfflineWithTheError(t *testing.T) {
	x := &fakeExec{fail: map[string]string{"mount": "mount error(13): Permission denied\nRefer to the mount.cifs(8) manual page"}}
	m := manager(t, x, false)
	if err := m.Mount(context.Background(), cfg); err == nil {
		t.Fatal("no error")
	}
	st := m.State()
	if !st.EverChecked || st.Mounted || st.LastError != "mount error(13): Permission denied" {
		t.Fatalf("state: %+v", st)
	}
	if _, err := os.Stat(x.credAt); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("credentials file left behind after a failure")
	}
}

func TestReconnectUnmountsFirst(t *testing.T) {
	x := &fakeExec{}
	m := manager(t, x, true)
	if err := m.Mount(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(x.calls) != 2 || x.calls[0] != "umount "+m.Root {
		t.Fatalf("calls: %v", x.calls)
	}
}

func TestNotSetUpIsAnError(t *testing.T) {
	m := manager(t, &fakeExec{}, false)
	if err := m.Mount(context.Background(), Config{}); err == nil || !m.State().EverChecked {
		t.Fatal("mounted nothing without saying so")
	}
	if _, err := m.Test(context.Background(), Config{}); err == nil {
		t.Fatal("tested nothing")
	}
}

func TestTestMountsReadOnlyElsewhereAndUnmounts(t *testing.T) {
	x := &fakeExec{}
	m := manager(t, x, false)
	msg, err := m.Test(context.Background(), cfg)
	if err != nil || !strings.HasPrefix(msg, "connected") {
		t.Fatalf("%q %v", msg, err)
	}
	if len(x.calls) != 2 || !strings.Contains(x.calls[0], m.RunDir+"/smb-test") || !strings.Contains(x.calls[0], ",ro,") ||
		x.calls[1] != "umount "+m.RunDir+"/smb-test" {
		t.Fatalf("calls: %v", x.calls)
	}
	if m.State().EverChecked {
		t.Fatal("a test changed the share's state")
	}
}
