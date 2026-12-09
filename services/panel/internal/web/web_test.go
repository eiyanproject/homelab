package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/guard"
	"github.com/eiyanproject/homelab/services/panel/internal/ops"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/store"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

type rig struct {
	t      *testing.T
	srv    *Server
	st     *store.Store
	docker *system.FakeDocker
	mount  *system.FakeMount
	run    *system.FakeRunners
	x      *system.FakeExec
	svc    *system.FakeServices
	sess   *auth.Sessions
	state  string
	totp   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, _, err := store.Open(filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	gt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(302) }))
	t.Cleanup(gt.Close)

	r := &rig{t: t, st: st, docker: &system.FakeDocker{}, mount: &system.FakeMount{S: system.MountState{Present: true, Writable: true, FreeBytes: 5 << 40}},
		run: &system.FakeRunners{SetRepos: []string{"eiyanproject/homelab"}}, x: &system.FakeExec{}, svc: &system.FakeServices{},
		sess: auth.NewSessions(time.Hour, 12*time.Hour), state: filepath.Join(dir, "state")}
	if err := os.MkdirAll(r.state, 0o755); err != nil {
		t.Fatal(err)
	}
	secret, _, err := auth.NewTOTPSecret("platform", "owner")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword("correct horse battery")
	if err := st.SetOwner(store.Owner{Name: "owner", PasswordHash: hash, TOTPSecret: secret}); err != nil {
		t.Fatal(err)
	}
	r.totp = secret
	o := &ops.Ops{Store: st, Files: &system.FakeFiles{}, Services: r.svc, Runners: r.run, X: r.x, P: ops.DefaultPaths(),
		After: func(_ time.Duration, f func()) { f() }}
	cfg := func() settings.Settings { s, _ := st.Settings(); return s }
	g := guard.New("/", &system.FakeDisk{Val: 8 << 30}, r.docker, r.run, cfg, time.Now)
	g.Tick(context.Background())
	mon := NewMonitor(r.docker, r.run, gt.URL+"/", time.Now)
	mon.MeminfoPath = filepath.Join(dir, "none")
	mon.Tick(context.Background())
	srv, err := New(Deps{Store: st, Ops: o, Guard: g, Docker: r.docker, Mount: r.mount, Runners: r.run,
		Sessions: r.sess, Throttle: auth.NewThrottle(), Monitor: mon, GlitchtipURL: gt.URL + "/",
		StateDir: r.state, LocalDump: filepath.Join(dir, "latest.dump"), Version: "test", Commit: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	r.srv = srv
	return r
}

type req struct {
	method, path, body string
	key                string
	sess               *auth.Session
	csrf               bool
	form               url.Values
}

func (r *rig) do(q req) *httptest.ResponseRecorder {
	r.t.Helper()
	var body io.Reader
	if q.form != nil {
		if q.csrf && q.sess != nil {
			q.form.Set("csrf", q.sess.CSRF)
		}
		body = strings.NewReader(q.form.Encode())
	} else if q.body != "" {
		body = strings.NewReader(q.body)
	}
	h := httptest.NewRequest(q.method, q.path, body)
	h.RemoteAddr = "192.168.0.10:5555"
	if q.form != nil {
		h.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if q.key != "" {
		h.Header.Set("Authorization", "Bearer "+q.key)
	}
	if q.sess != nil {
		h.AddCookie(&http.Cookie{Name: cookieName, Value: q.sess.ID})
		if q.csrf && q.form == nil {
			h.Header.Set("X-CSRF-Token", q.sess.CSRF)
		}
	}
	w := httptest.NewRecorder()
	r.srv.ServeHTTP(w, h)
	return w
}

func (r *rig) owner(steppedUp bool) *auth.Session {
	ss := r.sess.Create("owner", 1, "192.168.0.10")
	if steppedUp {
		r.sess.StepUp(ss.ID, 5*time.Minute)
	}
	return ss
}

func (r *rig) key(actions ...string) string {
	tok, err := r.st.CreateKey("k"+auth.RandToken(4), actions)
	if err != nil {
		r.t.Fatal(err)
	}
	return tok
}

func TestReadyz200(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "GET", path: "/readyz"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestReadyz503WhenDockerDown(t *testing.T) {
	r := newRig(t)
	r.docker.PingErr = errors.New("no socket")
	if w := r.do(req{method: "GET", path: "/readyz"}); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestReadyzDegradedWhenOMVMissing(t *testing.T) {
	r := newRig(t)
	r.mount.S = system.MountState{Err: "timed out"}
	w := r.do(req{method: "GET", path: "/readyz"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"degraded"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestMetricsNames(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(filepath.Join(r.state, "backup-last-success"), []byte("1765000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.do(req{method: "GET", path: "/healthz"})
	body := r.do(req{method: "GET", path: "/metrics"}).Body.String()
	for _, name := range []string{
		`platform_build_info{version="test",commit="abc"} 1`,
		`platform_http_requests_total{route="/healthz",code="200"} 1`,
		`platform_http_request_duration_seconds_bucket{route="/healthz",le="+Inf"} 1`,
		`platform_disk_free_bytes 8589934592`,
		`platform_part_up{part="glitchtip"} 1`,
		`platform_runner_state{state="running"} 1`,
		`platform_ci_jobs_total{result="success"} 0`,
		`platform_backup_last_success_timestamp_seconds 1765000000`,
		`platform_disk_guard_trips_total 0`,
	} {
		if !strings.Contains(body, name) {
			t.Errorf("missing %s", name)
		}
	}
}

func TestStatusNeedsAuth(t *testing.T) {
	r := newRig(t)
	if w := r.do(req{method: "GET", path: "/api/v1/status"}); w.Code != 401 || !strings.Contains(w.Body.String(), `"code":"unauthorized"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := r.do(req{method: "GET", path: "/"}); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatalf("page: %d %v", w.Code, w.Header())
	}
	if w := r.do(req{method: "GET", path: "/api/v1/status", key: "pk_wrong"}); w.Code != 401 {
		t.Fatalf("bad key: %d", w.Code)
	}
	if w := r.do(req{method: "GET", path: "/api/v1/status", key: r.key("read")}); w.Code != 200 {
		t.Fatalf("read key: %d %s", w.Code, w.Body)
	}
}

func TestHostTimerKeyReadsReposOnly(t *testing.T) {
	r := newRig(t)
	k := r.key("runner_repos")
	w := r.do(req{method: "GET", path: "/api/v1/runner/repos", key: k})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"eiyanproject/homelab"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := r.do(req{method: "GET", path: "/api/v1/settings", key: k}); w.Code != 403 {
		t.Fatalf("settings: %d", w.Code)
	}
}

// Review Focus 3.
func TestPutSettingsRejectsUnknownField(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{"event_days": 10, "rm_rf": true}`, sess: r.owner(true), csrf: true})
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"bad_request"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPutSettingsMergesMissing(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{"event_days": 10}`, sess: r.owner(true), csrf: true})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	cur, _ := r.st.Settings()
	if cur.EventDays != 10 || cur.BackupsKept != 14 || cur.BackupTime != "02:30" {
		t.Fatalf("settings %+v", cur)
	}
}

func TestPutSettingsInvalid400NamesField(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{"backup_dir": "/mnt/omv/../etc"}`, sess: r.owner(true), csrf: true})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "backup_dir") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPutSettingsNeedsStepUpAndCSRF(t *testing.T) {
	r := newRig(t)
	if w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{}`, sess: r.owner(false), csrf: true}); w.Code != 403 {
		t.Fatalf("no step-up: %d", w.Code)
	}
	if w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{}`, sess: r.owner(true)}); w.Code != 403 {
		t.Fatalf("no csrf: %d", w.Code)
	}
	if w := r.do(req{method: "PUT", path: "/api/v1/settings", body: `{}`, key: r.key("read", "backup_now")}); w.Code != 403 {
		t.Fatalf("key: %d", w.Code)
	}
}

func TestInternalErrorIsGeneric(t *testing.T) {
	r := newRig(t)
	ss := r.owner(false)
	_ = r.st.Close()
	w := r.do(req{method: "GET", path: "/api/v1/settings", sess: ss})
	body := w.Body.String()
	if w.Code != 500 || !strings.Contains(body, `"code":"internal"`) || strings.Contains(body, "closed") || strings.Contains(body, "/") {
		t.Fatalf("%d %s", w.Code, body)
	}
}

func TestFormWithoutCSRF403(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "POST", path: "/actions/runner_pause", sess: r.owner(false), form: url.Values{}})
	if w.Code != 403 || r.run.PauseN != 0 {
		t.Fatalf("%d pause=%d", w.Code, r.run.PauseN)
	}
	w = r.do(req{method: "POST", path: "/actions/runner_pause", sess: r.owner(false), form: url.Values{}, csrf: true})
	if w.Code != 303 || r.run.PauseN != 1 {
		t.Fatalf("with csrf: %d pause=%d", w.Code, r.run.PauseN)
	}
}

func TestEscapesJobOutput(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(filepath.Join(r.state, "backup-last-result"), []byte("failed 1765000000 <script>alert(1)</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := r.do(req{method: "GET", path: "/", sess: r.owner(false)}).Body.String()
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("not escaped:\n%s", body)
	}
}

func TestCommandCenterKeyActions(t *testing.T) {
	r := newRig(t)
	k := r.key("read", "backup_now", "restore_test", "cleanup_now", "runner_pause", "runner_resume")
	if w := r.do(req{method: "POST", path: "/api/v1/actions/runner_pause", key: k}); w.Code != 200 || r.run.PauseN != 1 {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/actions/restart/glitchtip", key: k}); w.Code != 403 {
		t.Fatalf("restart: %d", w.Code)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/actions/backup_now", key: k}); w.Code != 202 {
		t.Fatalf("backup: %d %s", w.Code, w.Body)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(r.srv.jobs.list()) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	rows, _ := r.st.AuditSince(time.Time{})
	var seen []string
	for _, x := range rows {
		seen = append(seen, x.Actor+" "+x.Action)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "backup_now") || !strings.Contains(joined, "runner_pause") || !strings.Contains(joined, "key:") {
		t.Fatalf("audit:\n%s", joined)
	}
}

func TestBusyActionRefused(t *testing.T) {
	r := newRig(t)
	if !r.srv.jobs.start("backup_now", time.Now()) {
		t.Fatal("start")
	}
	if w := r.do(req{method: "POST", path: "/api/v1/actions/backup_now", sess: r.owner(false), csrf: true}); w.Code != 409 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRestartUnknownPart404(t *testing.T) {
	r := newRig(t)
	if w := r.do(req{method: "POST", path: "/api/v1/actions/restart/postgres", sess: r.owner(false), csrf: true}); w.Code != 404 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestLoginFlow(t *testing.T) {
	r := newRig(t)
	bad := r.do(req{method: "POST", path: "/login", form: url.Values{"password": {"nope"}, "code": {"000000"}}})
	if bad.Code != 401 || strings.Contains(bad.Header().Get("Set-Cookie"), cookieName+"=") {
		t.Fatalf("bad login: %d", bad.Code)
	}
	code := auth.CodeAt(r.totp, time.Now())
	ok := r.do(req{method: "POST", path: "/login", form: url.Values{"password": {"correct horse battery"}, "code": {code}}})
	ck := ok.Header().Get("Set-Cookie")
	if ok.Code != 303 || !strings.Contains(ck, "HttpOnly") || !strings.Contains(ck, "SameSite=Strict") {
		t.Fatalf("login: %d %q", ok.Code, ck)
	}
	// Review Focus 4: the same code again is refused.
	again := r.do(req{method: "POST", path: "/login", form: url.Values{"password": {"correct horse battery"}, "code": {code}}})
	if again.Code != 401 {
		t.Fatalf("replayed code: %d", again.Code)
	}
}

func TestSettingsFormNeedsUnlock(t *testing.T) {
	r := newRig(t)
	ss := r.owner(false)
	page := r.do(req{method: "GET", path: "/settings", sess: ss}).Body.String()
	if !strings.Contains(page, "Unlock changes") || !strings.Contains(page, "disabled") {
		t.Fatal("locked page lacks the unlock form")
	}
	form := url.Values{"event_days": {"7"}, "backups_kept": {"14"}, "cleanup_unused_days": {"3"}, "job_memory_mib": {"2048"},
		"job_cpus": {"3"}, "guard_upper_gb": {"2.5"}, "guard_lower_gb": {"1.5"}, "backup_time": {"02:30"}, "cleanup_time": {"03:30"},
		"backup_dir": {"/mnt/omv/backups"}, "uploads_dir": {"/mnt/omv/glitchtip/uploads"}, "repos": {"eiyanproject/homelab\r\n"}}
	if w := r.do(req{method: "POST", path: "/settings", sess: ss, form: form, csrf: true}); w.Code != 403 {
		t.Fatalf("locked save: %d", w.Code)
	}
	up := r.do(req{method: "POST", path: "/stepup", sess: ss, form: url.Values{"code": {auth.CodeAt(r.totp, time.Now())}}, csrf: true})
	if up.Code != 303 || up.Header().Get("Location") != "/settings" {
		t.Fatalf("step-up: %d %v", up.Code, up.Header())
	}
	if w := r.do(req{method: "POST", path: "/settings", sess: ss, form: form, csrf: true}); w.Code != 303 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if cur, _ := r.st.Settings(); cur.EventDays != 7 {
		t.Fatalf("not saved: %+v", cur)
	}
}
