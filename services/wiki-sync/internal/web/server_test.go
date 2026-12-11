package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline/fake"
)

type rig struct {
	s   *Server
	o   *fake.Outline
	ts  *httptest.Server
	dir string
}

func newRig(t *testing.T, dev bool) *rig {
	t.Helper()
	dir := t.TempDir()
	o := fake.New("k")
	t.Cleanup(o.Close)
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"status":"OK"}`)) }))
	t.Cleanup(health.Close)
	// The fake answers /_health only with a key; give Outline's health its own server.
	mux := http.NewServeMux()
	mux.HandleFunc("/_health", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("OK")) })
	mux.Handle("/api/", o.Config.Handler)
	front := httptest.NewServer(mux)
	t.Cleanup(front.Close)
	if err := os.MkdirAll(filepath.Join(dir, "vaults", "V"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vaults", "V", "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Version: "1", Commit: "abc", VaultRoot: filepath.Join(dir, "vaults"), StatePath: filepath.Join(dir, "state.json"),
		OutlineURL: front.URL, KeyFile: filepath.Join(dir, "api-key"), SyncthingURL: health.URL,
		DevKeyFile: filepath.Join(dir, "dev-key"), ForceAt: -1,
		ScanEvery: 10 * time.Millisecond, FullEvery: time.Hour,
	}
	if dev {
		s.DevExec = ShellExec
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &rig{s: s, o: o, ts: ts, dir: dir}
}

func (r *rig) setKey(t *testing.T, name, val string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(val+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestReadyzWithoutKeyThenWithKey(t *testing.T) {
	r := newRig(t, false)
	code, body := get(t, r.ts.URL+"/readyz")
	if code != 503 || !strings.Contains(body, "setkey") {
		t.Fatalf("no key: %d %s", code, body)
	}
	if _, err := r.s.RunPass(context.Background(), false); err == nil {
		t.Fatal("a pass ran without a key")
	}
	r.setKey(t, "api-key", "k")
	if _, err := r.s.RunPass(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	code, body = get(t, r.ts.URL+"/readyz")
	if code != 200 {
		t.Fatalf("with key: %d %s", code, body)
	}
	_, m := get(t, r.ts.URL+"/metrics")
	for _, want := range []string{`wiki_sync_build_info{version="1",commit="abc"} 1`, `wiki_sync_passes_total{result="ok"} 1`, `wiki_sync_passes_total{result="nokey"} 1`, `wiki_sync_pages{vault="V"} 1`, `wiki_sync_writes_total{op="created"} 1`} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics missing %q:\n%s", want, m)
		}
	}
	if _, page := get(t, r.ts.URL+"/status"); !strings.Contains(page, "outline_key") || !strings.Contains(page, ">V<") {
		t.Errorf("status page: %s", page)
	}
}

func TestReadyzReportsAFailedPass(t *testing.T) {
	r := newRig(t, false)
	r.setKey(t, "api-key", "k")
	r.o.FailOn = "collections.list"
	_, _ = r.s.RunPass(context.Background(), false)
	code, body := get(t, r.ts.URL+"/readyz")
	if code != 503 || !strings.Contains(body, "boom") {
		t.Fatalf("%d %s", code, body)
	}
}

func TestLoopSyncsAfterFilesSettleAndOnKick(t *testing.T) {
	r := newRig(t, false)
	r.setKey(t, "api-key", "k")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.Loop(ctx); close(done) }()
	// Stop the loop before t.TempDir is removed: a pass may still be writing.
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, func() bool { return r.o.DocByTitle("a") != nil })
	if err := os.WriteFile(filepath.Join(r.dir, "vaults", "V", "b.md"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return r.o.DocByTitle("b") != nil })
	before := r.o.Count("documents.update")
	resp, err := http.Post(r.ts.URL+"/api/v1/sync?force=1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	waitFor(t, func() bool { return r.o.Count("documents.update") >= before+2 })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func devCall(t *testing.T, r *rig, auth, body string) (int, DevExecResult) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.ts.URL+"/api/v1/dev/exec", strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out DevExecResult
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestDevExec(t *testing.T) {
	r := newRig(t, true)
	if code, _ := devCall(t, r, "x", `{"cmd":"true"}`); code != 401 {
		t.Errorf("no key file: %d", code)
	}
	r.setKey(t, "dev-key", "wsd_secret")
	if code, _ := devCall(t, r, "wrong", `{"cmd":"true"}`); code != 401 {
		t.Errorf("wrong key: %d", code)
	}
	if code, _ := devCall(t, r, "", `{"cmd":"true"}`); code != 401 {
		t.Errorf("no key: %d", code)
	}
	if code, _ := devCall(t, r, "wsd_secret", `{}`); code != 400 {
		t.Errorf("empty cmd: %d", code)
	}
	code, out := devCall(t, r, "wsd_secret", `{"cmd":"echo hi; exit 3"}`)
	if code != 200 || out.Exit != 3 || strings.TrimSpace(out.Output) != "hi" {
		t.Errorf("run: %d %+v", code, out)
	}
}

func TestDevExecOffByDefault(t *testing.T) {
	r := newRig(t, false)
	r.setKey(t, "dev-key", "wsd_secret")
	if code, _ := devCall(t, r, "wsd_secret", `{"cmd":"true"}`); code != 404 && code != 405 {
		t.Errorf("route exists without --dev-exec: %d", code)
	}
}

func TestShellExecTimeoutAndCap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res := ShellExec(ctx, "sleep 5 & sleep 5")
	if res.Exit != -1 || !strings.Contains(res.Output, "timed out") || res.Seconds > 4 {
		t.Errorf("timeout: %+v", res)
	}
	res = ShellExec(context.Background(), "head -c 2000000 /dev/zero")
	if !res.Truncated || len(res.Output) != devExecMaxOutput {
		t.Errorf("cap: truncated=%v len=%d", res.Truncated, len(res.Output))
	}
}
