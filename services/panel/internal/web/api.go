package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/guard"
	"github.com/eiyanproject/homelab/services/panel/internal/ops"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// Result is a script's last outcome, read from <state>/<name>-last-result:
// "ok|failed <unix time> <message>".
type Result struct {
	OK      bool      `json:"ok"`
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

func (s *Server) lastResult(name string) *Result {
	b, err := os.ReadFile(filepath.Join(s.d.StateDir, name+"-last-result"))
	if err != nil {
		return nil
	}
	f := strings.SplitN(strings.TrimSpace(string(b)), " ", 3)
	if len(f) < 2 {
		return nil
	}
	sec, _ := strconv.ParseInt(f[1], 10, 64)
	r := &Result{OK: f[0] == "ok", At: time.Unix(sec, 0)}
	if len(f) == 3 {
		r.Message = f[2]
	}
	return r
}

func (s *Server) lastSuccess() (time.Time, bool) {
	b, err := os.ReadFile(filepath.Join(s.d.StateDir, "backup-last-success"))
	if err != nil {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

// Status is what the Status page and GET /api/v1/status show.
type Status struct {
	Version     string               `json:"version"`
	Commit      string               `json:"commit"`
	Monitor     MonitorState         `json:"parts"`
	Guard       guard.State          `json:"disk_guard"`
	OMV         system.MountState    `json:"omv"`
	Share       SharePublic          `json:"share"`
	Repos       []string             `json:"repos"`
	LastBackup  *time.Time           `json:"last_backup_success,omitempty"`
	Backup      *Result              `json:"backup_last_result,omitempty"`
	RestoreTest *Result              `json:"restore_test_last_result,omitempty"`
	Cleanup     *Result              `json:"cleanup_last_result,omitempty"`
	Running     map[string]time.Time `json:"running_actions"`
}

func (s *Server) status(ctx context.Context) Status {
	st := Status{
		Version: s.d.Version, Commit: s.d.Commit,
		Monitor: s.d.Monitor.State(), Guard: s.d.Guard.State(), OMV: s.d.Mount.Check(ctx),
		Repos: s.d.Runners.Repos(), Running: s.jobs.list(),
		Backup: s.lastResult("backup"), RestoreTest: s.lastResult("restore-test"), Cleanup: s.lastResult("cleanup"),
	}
	if t, ok := s.lastSuccess(); ok {
		st.LastBackup = &t
	}
	if p, err := s.sharePublic(); err == nil {
		st.Share = p
	}
	return st
}

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	writeJSON(w, 200, s.status(r.Context()))
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	cur, err := s.d.Store.Settings()
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, 200, cur)
}

func (s *Server) apiRepos(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	cur, err := s.d.Store.Settings()
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, 200, map[string][]string{"repos": cur.Repos})
}

// applyErr maps ApplySettings errors: a bad value is 400 naming the field;
// a failed restart (rolled back) is 409; the detail stays in the log.
func applyErr(w http.ResponseWriter, r *http.Request, err error) {
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		code := "invalid"
		if fe.Field == "body" {
			code = "bad_request"
		}
		jsonError(w, http.StatusBadRequest, code, fe.Error())
		return
	}
	if strings.HasPrefix(err.Error(), "not applied") {
		logErr(r, err)
		jsonError(w, http.StatusConflict, "not_applied", "not applied: a restart failed and the old settings were put back (details in the panel log)")
		return
	}
	internal(w, r, err)
}

// apiPutSettings merges the body into the current settings (missing fields
// keep their values; an unknown field is 400), then validates and applies.
func (s *Server) apiPutSettings(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "bad_request", "could not read the body")
		return
	}
	cur, err := s.d.Store.Settings()
	if err != nil {
		internal(w, r, err)
		return
	}
	next, err := settings.Merge(cur, body)
	if err != nil {
		applyErr(w, r, err)
		return
	}
	s.shareDirs(&next)
	if err := s.d.Ops.ApplySettings(r.Context(), next, c.Name(), clientIP(r)); err != nil {
		applyErr(w, r, err)
		return
	}
	writeJSON(w, 200, next)
}

// Backup is one encrypted copy on OMV, or the local dump.
type Backup struct {
	Name string    `json:"name"`
	Size int64     `json:"size_bytes"`
	At   time.Time `json:"at"`
}

func (s *Server) backups() (onOMV []Backup, local *Backup, err error) {
	if fi, e := os.Stat(s.d.LocalDump); e == nil {
		local = &Backup{Name: filepath.Base(s.d.LocalDump), Size: fi.Size(), At: fi.ModTime()}
	}
	cur, err := s.d.Store.Settings()
	if err != nil {
		return nil, local, err
	}
	dir := path.Clean(cur.BackupDir)
	onOMV, err = withTimeout(2*time.Second, func() ([]Backup, error) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		var out []Backup
		for _, e := range ents {
			if !strings.HasPrefix(e.Name(), "glitchtip-") || !strings.HasSuffix(e.Name(), ".tar.age") {
				continue
			}
			if fi, err := e.Info(); err == nil {
				out = append(out, Backup{Name: e.Name(), Size: fi.Size(), At: fi.ModTime()})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
		return out, nil
	})
	return onOMV, local, err
}

func (s *Server) apiBackups(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	onOMV, local, err := s.backups()
	resp := map[string]any{"omv": onOMV, "local": local}
	if err != nil {
		logErr(r, err)
		resp["omv_error"] = "the OMV folder can't be read: is the share mounted?"
	}
	writeJSON(w, 200, resp)
}

func (s *Server) apiAudit(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 180 {
			jsonError(w, http.StatusBadRequest, "invalid", "days: must be between 1 and 180")
			return
		}
		days = n
	}
	rows, err := s.d.Store.AuditSince(s.d.Now().Add(-time.Duration(days) * 24 * time.Hour))
	if err != nil {
		internal(w, r, err)
		return
	}
	type row struct {
		At     time.Time `json:"at"`
		Actor  string    `json:"actor"`
		Action string    `json:"action"`
		Detail string    `json:"detail"`
		IP     string    `json:"ip"`
	}
	out := make([]row, 0, len(rows))
	for _, x := range rows {
		out = append(out, row{x.At, x.Actor, x.Action, x.Detail, x.IP})
	}
	writeJSON(w, 200, map[string]any{"audit": out})
}

// runAction runs an action: the long ones as a background job (202), the
// rest at once. busy=true when that job is already running.
func (s *Server) runAction(r *http.Request, c auth.Caller) (res ops.Result, started, busy bool, err error) {
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v1"), "/actions/")
	action, part, _ := strings.Cut(name, "/")
	actor, ip := c.Name(), clientIP(r)
	if background[action] {
		if !s.jobs.start(action, s.d.Now()) {
			return ops.Result{}, false, true, nil
		}
		go func() {
			defer s.jobs.done(action)
			_, _ = s.d.Ops.Do(context.Background(), action, "", actor, ip)
		}()
		return ops.Result{OK: true, Message: action + " started"}, true, false, nil
	}
	res, err = s.d.Ops.Do(r.Context(), action, part, actor, ip)
	return res, false, false, err
}

func (s *Server) apiAction(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	res, started, busy, err := s.runAction(r, c)
	switch {
	case busy:
		jsonError(w, http.StatusConflict, "busy", "that action is already running")
	case errors.Is(err, ops.ErrUnknownAction):
		jsonError(w, http.StatusNotFound, "not_found", "no such action or part")
	case err != nil:
		internal(w, r, err)
	case started:
		writeJSON(w, http.StatusAccepted, res)
	case !res.OK:
		writeJSON(w, http.StatusBadGateway, res)
	default:
		writeJSON(w, 200, res)
	}
}
