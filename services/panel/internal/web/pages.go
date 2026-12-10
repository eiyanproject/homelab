package web

import (
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/ops"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
)

func logErr(r *http.Request, err error) { slog.Warn("request", "path", r.URL.Path, "err", err) }

func gib(b uint64) string { return fmt.Sprintf("%.1f GiB", float64(b)/(1<<30)) }

func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return t.Format("2006-01-02")
}

var funcs = template.FuncMap{
	"gib":     gib,
	"ago":     ago,
	"join":    strings.Join,
	"onShare": settings.OnShare,
	"label": func(a string) string {
		return map[string]string{
			"backup_now": "Back up now", "restore_test": "Test restore", "cleanup_now": "Clean up now",
			"runner_pause": "Pause runners", "runner_resume": "Resume runners",
			"share_mount": "Mount / Reconnect",
		}[a]
	},
}

func parseTemplates() (map[string]*template.Template, error) {
	out := map[string]*template.Template{}
	for _, page := range []string{"login", "status", "settings", "message"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, err
		}
		out[page] = t
	}
	return out, nil
}

type pageData struct {
	Title   string
	Tab     string
	CSRF    string
	Version string
	Flash   string
	Error   string
	Data    any
}

func (s *Server) render(w http.ResponseWriter, code int, page string, d pageData) {
	d.Version = s.d.Version
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := s.tpl[page].Execute(w, d); err != nil {
		slog.Error("template", "page", page, "err", err)
	}
}

func (s *Server) message(w http.ResponseWriter, code int, msg string) {
	s.render(w, code, "message", pageData{Title: http.StatusText(code), Error: msg})
}

// ---- login ----

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	if c, _ := s.resolve(r); c != nil && c.Owner {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, 200, "login", pageData{Title: "Log in"})
}

// login checks the password and the TOTP code together; any failure says the
// same thing, counts against the throttle, and takes as long.
func (s *Server) login(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	ip := clientIP(r)
	if !s.d.Throttle.Allowed(ip) {
		s.render(w, http.StatusTooManyRequests, "login", pageData{Title: "Log in", Error: "Too many tries. Wait 15 minutes."})
		return
	}
	pw, code := r.PostFormValue("password"), strings.TrimSpace(r.PostFormValue("code"))
	o, ok, err := s.d.Store.Owner()
	if err != nil {
		logErr(r, err)
		s.message(w, 500, "Something went wrong; it is in the panel log.")
		return
	}
	good := false
	if !ok {
		auth.DummyVerify(pw)
	} else if auth.CheckPassword(o.PasswordHash, pw) {
		if step, valid := auth.VerifyTOTP(o.TOTPSecret, code, s.d.Now()); valid {
			fresh, err := s.d.Store.UseTOTPStep(step)
			good = err == nil && fresh
		}
	}
	if !good {
		s.d.Throttle.Fail(ip)
		_ = s.d.Store.Audit("anonymous", "login failed", "", ip)
		s.render(w, http.StatusUnauthorized, "login", pageData{Title: "Log in", Error: "Wrong password or code."})
		return
	}
	s.d.Throttle.Success(ip)
	ss := s.d.Sessions.Create(o.Name, 1, ip)
	http.SetCookie(w, sessionCookie(r, ss.ID, 0))
	_ = s.d.Store.Audit("owner", "login", "", ip)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// sessionCookie is the owner's session cookie. The panel is served over plain
// HTTP on the LAN, where a Secure cookie would never be sent back, so Secure
// follows the request: set whenever the panel is reached over TLS.
func sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure -- LAN HTTP; Secure is set under TLS
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	if c.Owner {
		s.d.Sessions.Destroy(c.SessionID)
	}
	http.SetCookie(w, sessionCookie(r, "", -1))
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// stepUp unlocks changes for 5 minutes with a fresh TOTP code.
func (s *Server) stepUp(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	if !c.Owner {
		s.deny(w, r, http.StatusForbidden)
		return
	}
	ip := clientIP(r)
	if !s.d.Throttle.Allowed(ip) {
		http.Redirect(w, r, "/settings?e=throttled", http.StatusSeeOther)
		return
	}
	o, _, err := s.d.Store.Owner()
	if err != nil {
		logErr(r, err)
		s.message(w, 500, "Something went wrong; it is in the panel log.")
		return
	}
	step, ok := auth.VerifyTOTP(o.TOTPSecret, strings.TrimSpace(r.PostFormValue("code")), s.d.Now())
	if ok {
		ok, _ = s.d.Store.UseTOTPStep(step)
	}
	if !ok {
		s.d.Throttle.Fail(ip)
		http.Redirect(w, r, "/settings?e=code", http.StatusSeeOther)
		return
	}
	s.d.Sessions.StepUp(c.SessionID, stepUpFor)
	_ = s.d.Store.Audit("owner", "unlock changes", "", ip)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// ---- status ----

var flashes = map[string]string{
	"backup_now":   "Backup started. The result shows here when it ends.",
	"restore_test": "Restore test started.", "cleanup_now": "Clean-up started.",
	"runner_pause": "Runners paused.", "runner_resume": "Runners resumed.",
	"restart": "Restarted.", "busy": "That is already running.", "failed": "That failed; see the audit log.",
	"saved":       "Saved and applied.",
	"share_mount": "Share mounted.", "share_saved": "Share saved. Mount it to use it.",
}

func (s *Server) statusPage(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	s.render(w, 200, "status", pageData{Title: "Status", Tab: "status", CSRF: c.CSRF,
		Flash: flashes[r.URL.Query().Get("done")],
		Data: struct {
			Status
			Actions []string
			Parts   []string
		}{s.status(r.Context()), []string{"backup_now", "restore_test", "cleanup_now", "runner_pause", "runner_resume"}, ops.RestartParts}})
}

func (s *Server) formAction(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	action := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/actions/"), "/", 2)[0]
	res, _, busy, err := s.runAction(r, c)
	switch {
	case busy:
		action = "busy"
	case errors.Is(err, ops.ErrUnknownAction):
		s.deny(w, r, http.StatusNotFound)
		return
	case err != nil || !res.OK:
		if err != nil {
			logErr(r, err)
		}
		action = "failed"
	}
	back := "/"
	if r.PostFormValue("back") == "settings" {
		back = "/settings"
	}
	// nosemgrep: go.lang.security.injection.open-redirect.open-redirect -- a same-site path; action is a known action name or busy/failed
	http.Redirect(w, r, back+"?done="+url.QueryEscape(action), http.StatusSeeOther)
}

// ---- settings ----

var settingErrors = map[string]string{
	"code": "Wrong code.", "throttled": "Too many tries. Wait 15 minutes.",
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	cur, err := s.d.Store.Settings()
	if err != nil {
		logErr(r, err)
		s.message(w, 500, "Something went wrong; it is in the panel log.")
		return
	}
	s.renderSettings(w, http.StatusOK, c, cur, flashes[r.URL.Query().Get("done")], settingErrors[r.URL.Query().Get("e")],
		r.URL.Query().Get("share"))
}

func (s *Server) renderSettings(w http.ResponseWriter, code int, c auth.Caller, cur settings.Settings, flash, errMsg, shareMsg string) {
	sh, err := s.sharePublic()
	if err != nil {
		slog.Warn("settings page: share", "err", err)
	}
	s.render(w, code, "settings", pageData{Title: "Settings", Tab: "settings", CSRF: c.CSRF, Flash: flash, Error: errMsg,
		Data: struct {
			S        settings.Settings
			Share    SharePublic
			ShareMsg string
			Unlocked bool
		}{cur, sh, shareMsg, c.SteppedUp}})
}

// formSettings reads the form over the current settings.
func formSettings(r *http.Request, cur settings.Settings) (settings.Settings, error) {
	n := cur
	ints := map[string]*int{"event_days": &n.EventDays, "backups_kept": &n.BackupsKept,
		"cleanup_unused_days": &n.CleanupUnusedDays, "job_memory_mib": &n.JobMemoryMiB, "job_cpus": &n.JobCPUs}
	for k, p := range ints {
		v, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue(k)))
		if err != nil {
			return cur, &settings.FieldError{Field: k, Message: "must be a whole number"}
		}
		*p = v
	}
	floats := map[string]*float64{"guard_upper_gb": &n.GuardUpperGB, "guard_lower_gb": &n.GuardLowerGB}
	for k, p := range floats {
		v, err := strconv.ParseFloat(strings.TrimSpace(r.PostFormValue(k)), 64)
		if err != nil {
			return cur, &settings.FieldError{Field: k, Message: "must be a number"}
		}
		*p = v
	}
	n.BackupTime = strings.TrimSpace(r.PostFormValue("backup_time"))
	n.CleanupTime = strings.TrimSpace(r.PostFormValue("cleanup_time"))
	n.AgeRecipient = strings.TrimSpace(r.PostFormValue("age_recipient"))
	n.BackupDir = strings.TrimSpace(r.PostFormValue("backup_dir"))
	n.UploadsDir = strings.TrimSpace(r.PostFormValue("uploads_dir"))
	n.Repos = nil
	for _, line := range strings.Split(r.PostFormValue("repos"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			n.Repos = append(n.Repos, line)
		}
	}
	return n, nil
}

func (s *Server) saveSettingsForm(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	cur, err := s.d.Store.Settings()
	if err != nil {
		logErr(r, err)
		s.message(w, 500, "Something went wrong; it is in the panel log.")
		return
	}
	next, err := formSettings(r, cur)
	s.shareDirs(&next)
	if err == nil {
		err = s.d.Ops.ApplySettings(r.Context(), next, c.Name(), clientIP(r))
	}
	if err != nil {
		var fe *settings.FieldError
		msg := "Not applied: a restart failed and the old settings were put back. Details are in the panel log."
		if errors.As(err, &fe) {
			msg = "Not saved: " + fe.Error()
		} else {
			logErr(r, err)
		}
		s.renderSettings(w, http.StatusBadRequest, c, next, "", msg, "")
		return
	}
	http.Redirect(w, r, "/settings?done=saved", http.StatusSeeOther)
}
