package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"syscall"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
)

// Development only (docs/superpowers/specs/2026-12-11-panel-dev-exec-design.md):
// POST /api/v1/dev/exec runs one shell command as root on the box, for a key
// that lists "dev_exec". The route exists only with serve --dev-exec
// (Ansible platform_dev_exec); the security phase turns it off.

const (
	devExecAction     = "dev_exec"
	devExecMaxOutput  = 1 << 20
	devExecDefaultSec = 60
	devExecMaxSec     = 1800
)

// DevExecResult is what one command left behind.
type DevExecResult struct {
	Exit      int     `json:"exit"`
	Output    string  `json:"output"`
	Truncated bool    `json:"truncated"`
	Seconds   float64 `json:"seconds"`
}

// DevExecFunc runs cmd with sh -c until ctx ends.
type DevExecFunc func(ctx context.Context, cmd string) DevExecResult

// capped keeps the first max bytes written to it and notes the rest.
type capped struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room < len(p) {
		c.truncated = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// ShellExec is the real DevExecFunc: sh -c, stdout and stderr together, at
// most 1 MiB kept. A command killed by ctx's end answers exit -1.
func ShellExec(ctx context.Context, cmd string) DevExecResult {
	start := time.Now()
	out := &capped{max: devExecMaxOutput}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the point of this development-only route: a dev_exec key runs commands as root on the box
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Stdout, c.Stderr = out, out
	// Its own process group, all killed on timeout: killing only sh would
	// leave its children holding the output open.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	err := c.Run()
	res := DevExecResult{Output: out.buf.String(), Truncated: out.truncated, Seconds: time.Since(start).Seconds()}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		res.Exit = -1
		res.Output += "\n[timed out]"
	case errors.As(err, &ee):
		res.Exit = ee.ExitCode()
	case err != nil:
		res.Exit = -1
		res.Output += "\n[" + err.Error() + "]"
	}
	return res
}

func (s *Server) apiDevExec(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	if c.Owner {
		jsonError(w, http.StatusForbidden, "forbidden", "only a dev_exec key may run commands")
		return
	}
	var in struct {
		Cmd      string `json:"cmd"`
		TimeoutS int    `json:"timeout_s"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || in.Cmd == "" {
		jsonError(w, http.StatusBadRequest, "bad_request", `send {"cmd": "...", "timeout_s": 60}`)
		return
	}
	switch {
	case in.TimeoutS <= 0:
		in.TimeoutS = devExecDefaultSec
	case in.TimeoutS > devExecMaxSec:
		in.TimeoutS = devExecMaxSec
	}
	_ = s.d.Store.Audit(c.Name(), devExecAction, in.Cmd, clientIP(r))
	limit := time.Duration(in.TimeoutS) * time.Second
	// The server's own write timeout (60 s) would cut a longer command off.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(limit + 30*time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	writeJSON(w, http.StatusOK, s.d.DevExec(ctx, in.Cmd))
}
