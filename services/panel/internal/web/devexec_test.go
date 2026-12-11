package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// devRig is the usual rig with the development route switched on; the fake
// records what it was asked to run and how long it was given.
func devRig(t *testing.T) (*rig, *[]string, *time.Duration) {
	r := newRig(t)
	var ran []string
	var gave time.Duration
	d := r.srv.d
	d.DevExec = func(ctx context.Context, cmd string) DevExecResult {
		ran = append(ran, cmd)
		dl, _ := ctx.Deadline()
		gave = time.Until(dl)
		return DevExecResult{Exit: 3, Output: "hi\n"}
	}
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	r.srv = srv
	return r, &ran, &gave
}

func TestDevExecIsOffUnlessSwitchedOn(t *testing.T) {
	r := newRig(t)
	w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: `{"cmd":"id"}`, key: r.key("read", "dev_exec")})
	if w.Code != 404 {
		t.Fatalf("code %d, want 404 without --dev-exec", w.Code)
	}
}

func TestDevExecRunsForADevKeyAndAudits(t *testing.T) {
	r, ran, gave := devRig(t)
	w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: `{"cmd":"echo hi; exit 3"}`, key: r.key("dev_exec")})
	if w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body)
	}
	var got DevExecResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Exit != 3 || got.Output != "hi\n" {
		t.Fatalf("got %+v", got)
	}
	if len(*ran) != 1 || (*ran)[0] != "echo hi; exit 3" {
		t.Fatalf("ran %q", *ran)
	}
	if *gave < 55*time.Second || *gave > 60*time.Second {
		t.Fatalf("default timeout %v, want 60 s", *gave)
	}
	rows, err := r.st.AuditSince(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0].Action != "dev_exec" || rows[0].Detail != "echo hi; exit 3" || !strings.HasPrefix(rows[0].Actor, "key:") {
		t.Fatalf("audit %+v", rows)
	}
}

func TestDevExecTimeoutIsCapped(t *testing.T) {
	r, _, gave := devRig(t)
	w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: `{"cmd":"true","timeout_s":99999}`, key: r.key("dev_exec")})
	if w.Code != 200 || *gave > 1800*time.Second || *gave < 1790*time.Second {
		t.Fatalf("code %d, timeout %v, want 1800 s", w.Code, *gave)
	}
}

func TestDevExecRefusesOthers(t *testing.T) {
	r, ran, _ := devRig(t)
	body := `{"cmd":"id"}`
	if w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: body, key: r.key("read", "backup_now")}); w.Code != 403 {
		t.Fatalf("key without dev_exec: %d", w.Code)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: body, sess: r.owner(true), csrf: true}); w.Code != 403 {
		t.Fatalf("owner session: %d", w.Code)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: body}); w.Code != 401 {
		t.Fatalf("nobody: %d", w.Code)
	}
	if w := r.do(req{method: "POST", path: "/api/v1/dev/exec", body: `{"cmd":""}`, key: r.key("dev_exec")}); w.Code != 400 {
		t.Fatalf("empty cmd: %d", w.Code)
	}
	if len(*ran) != 0 {
		t.Fatalf("ran %q", *ran)
	}
}

func TestShellExec(t *testing.T) {
	got := ShellExec(context.Background(), "echo out; echo err >&2; exit 3")
	if got.Exit != 3 || !strings.Contains(got.Output, "out\n") || !strings.Contains(got.Output, "err\n") || got.Truncated {
		t.Fatalf("got %+v", got)
	}
	big := ShellExec(context.Background(), "head -c 2000000 /dev/zero")
	if !big.Truncated || len(big.Output) != devExecMaxOutput || big.Exit != 0 {
		t.Fatalf("truncated=%v len=%d exit=%d", big.Truncated, len(big.Output), big.Exit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	slow := ShellExec(ctx, "sleep 5")
	if slow.Exit != -1 || !strings.Contains(slow.Output, "timed out") || slow.Seconds > 4 {
		t.Fatalf("got %+v", slow)
	}
}
