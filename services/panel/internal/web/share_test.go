package web

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/share"
)

type fakeShareMgr struct {
	st      share.State
	tested  share.Config
	testErr error
	mounted []share.Config
}

func (f *fakeShareMgr) State() share.State { return f.st }
func (f *fakeShareMgr) Test(_ context.Context, c share.Config) (string, error) {
	f.tested = c
	return "connected: 3 entries at the top", f.testErr
}
func (f *fakeShareMgr) Mount(_ context.Context, c share.Config) error {
	f.mounted = append(f.mounted, c)
	f.st = share.State{EverChecked: true, Mounted: true, CheckedAt: time.Now()}
	return nil
}

func shareRig(t *testing.T) (*rig, *fakeShareMgr) {
	r := newRig(t)
	f := &fakeShareMgr{}
	r.srv.d.Share = f
	r.srv.d.Ops.Share = f
	r.srv.d.Ops.ShareConfig = r.st.Share
	// The folders are under /mnt/omv, which a test run (not root) can't make.
	r.srv.d.Ops.MkdirAll = func(string, os.FileMode) error { return nil }
	return r, f
}

const shareJSON = `{"address":"\\\\192.168.0.100\\homelab","username":"backup","password":"s3cret","auto_mount":true}`

func TestShareNeverShowsThePassword(t *testing.T) {
	r, _ := shareRig(t)
	if w := r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, sess: r.owner(true), csrf: true}); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	c, _ := r.st.Share()
	if c.Address != "//192.168.0.100/homelab" || c.Password != "s3cret" || !c.AutoMount {
		t.Fatalf("stored: %+v", c)
	}
	for _, path := range []string{"/api/v1/share", "/api/v1/status", "/api/v1/audit"} {
		body := r.do(req{method: "GET", path: path, key: r.key("read")}).Body.String()
		if strings.Contains(body, "s3cret") {
			t.Fatalf("%s shows the password", path)
		}
	}
	page := r.do(req{method: "GET", path: "/settings", sess: r.owner(false)}).Body.String()
	if strings.Contains(page, "s3cret") || !strings.Contains(page, "stored - leave blank to keep it") {
		t.Fatal("settings page and the password")
	}
	var p SharePublic
	_ = json.Unmarshal(r.do(req{method: "GET", path: "/api/v1/share", key: r.key("read")}).Body.Bytes(), &p)
	if !p.HasPassword || p.Label != "not connected yet" {
		t.Fatalf("public: %+v", p)
	}
}

func TestShareChangesNeedTheUnlock(t *testing.T) {
	r, _ := shareRig(t)
	if w := r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, sess: r.owner(false), csrf: true}); w.Code != 403 {
		t.Fatalf("locked owner: %d", w.Code)
	}
	if w := r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, key: r.key("read", "share_mount")}); w.Code != 403 {
		t.Fatalf("key: %d", w.Code)
	}
	form := url.Values{"address": {"//h/s"}}
	if w := r.do(req{method: "POST", path: "/settings/share", sess: r.owner(false), form: form, csrf: true}); w.Code != 403 {
		t.Fatalf("locked form: %d", w.Code)
	}
}

func TestShareBadAddressNamesTheField(t *testing.T) {
	r, _ := shareRig(t)
	w := r.do(req{method: "PUT", path: "/api/v1/share", body: `{"address":"nas/share"}`, sess: r.owner(true), csrf: true})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "address") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	ss := r.owner(true)
	f := r.do(req{method: "POST", path: "/settings/share", sess: ss, form: url.Values{"address": {"nas"}}, csrf: true})
	if f.Code != 303 || !strings.Contains(f.Header().Get("Location"), "share=Not+saved") {
		t.Fatalf("form: %d %v", f.Code, f.Header())
	}
}

func TestShareTestUsesTheStoredPasswordAndSavesNothing(t *testing.T) {
	r, f := shareRig(t)
	ss := r.owner(true)
	r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, sess: ss, csrf: true})
	form := url.Values{"address": {"//192.168.0.100/other"}, "username": {"backup"}}
	w := r.do(req{method: "POST", path: "/settings/share/test", sess: ss, form: form, csrf: true})
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "Not+saved+yet") {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	if f.tested.Address != "//192.168.0.100/other" || f.tested.Password != "s3cret" {
		t.Fatalf("tested: %+v", f.tested)
	}
	if c, _ := r.st.Share(); c.Address != "//192.168.0.100/homelab" {
		t.Fatal("a test saved the draft")
	}
	api := r.do(req{method: "POST", path: "/api/v1/share/test", body: `{"address":"//h/s"}`, sess: ss, csrf: true})
	if api.Code != 200 || !strings.Contains(api.Body.String(), `"ok":true`) {
		t.Fatalf("api test: %d %s", api.Code, api.Body)
	}
}

func TestMountButtonAndKeyAction(t *testing.T) {
	r, f := shareRig(t)
	ss := r.owner(true)
	r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, sess: ss, csrf: true})
	page := r.do(req{method: "GET", path: "/settings", sess: ss}).Body.String()
	if !strings.Contains(page, `action="/actions/share_mount"`) || !strings.Contains(page, ">Mount<") {
		t.Fatal("no Mount button")
	}
	w := r.do(req{method: "POST", path: "/actions/share_mount", sess: r.owner(false), form: url.Values{"back": {"settings"}}, csrf: true})
	if w.Code != 303 || w.Header().Get("Location") != "/settings?done=share_mount" {
		t.Fatalf("button: %d %v", w.Code, w.Header())
	}
	if len(f.mounted) != 1 || f.mounted[0].Password != "s3cret" {
		t.Fatalf("mounted: %+v", f.mounted)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/actions/share_mount", key: r.key("share_mount")}); w.Code != 200 {
		t.Fatalf("key: %d %s", w.Code, w.Body)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/actions/share_mount", key: r.key("read")}); w.Code != 403 {
		t.Fatalf("read key: %d", w.Code)
	}
	page = r.do(req{method: "GET", path: "/settings", sess: ss}).Body.String()
	if !strings.Contains(page, ">Reconnect<") || !strings.Contains(page, "connected") {
		t.Fatal("no Reconnect once mounted")
	}
}

func TestStatusShowsTheThreeStates(t *testing.T) {
	r, f := shareRig(t)
	r.mount.S.Present = false
	status := func() string { return r.do(req{method: "GET", path: "/", sess: r.owner(false)}).Body.String() }
	if !strings.Contains(status(), "not set up") {
		t.Fatal("not set up")
	}
	r.do(req{method: "PUT", path: "/api/v1/share", body: shareJSON, sess: r.owner(true), csrf: true})
	if !strings.Contains(status(), "not connected yet") {
		t.Fatal("not connected yet")
	}
	f.st = share.State{EverChecked: true, LastError: "mount error(112): Host is down", CheckedAt: time.Now()}
	if s := status(); !strings.Contains(s, "offline: mount error(112): Host is down") {
		t.Fatal("offline")
	}
}

func TestBackupFolderAsTheShareShowsIt(t *testing.T) {
	r, _ := shareRig(t)
	ss := r.owner(true)
	r.do(req{method: "PUT", path: "/api/v1/share", body: `{"address":"\\\\192.168.0.100\\HDD3","username":"eiyan"}`, sess: ss, csrf: true})
	w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{"backup_dir":"/HDD3/server/backups"}`, sess: ss, csrf: true})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if cur, _ := r.st.Settings(); cur.BackupDir != "/mnt/omv/server/backups" {
		t.Fatalf("stored %q", cur.BackupDir)
	}
	page := r.do(req{method: "GET", path: "/settings", sess: ss}).Body.String()
	if !strings.Contains(page, `value="server/backups"`) || !strings.Contains(page, "//192.168.0.100/HDD3/…") {
		t.Fatal("page does not show the folder on the share")
	}
}
