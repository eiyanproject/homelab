// Package web is the panel's HTTP side: the pages, the JSON API, health
// checks and metrics, all behind the one access check in internal/auth.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/guard"
	"github.com/eiyanproject/homelab/services/panel/internal/ops"
	"github.com/eiyanproject/homelab/services/panel/internal/store"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

//go:embed templates static
var assets embed.FS

const (
	cookieName = "panel_session"
	stepUpFor  = 5 * time.Minute
)

// Deps is everything the server uses. Fields left nil get no default:
// main wires the real ones, tests the fakes.
type Deps struct {
	Store    *store.Store
	Ops      *ops.Ops
	Guard    *guard.Guard
	Docker   system.Docker
	Mount    system.Mount
	Runners  system.Runners
	Sessions *auth.Sessions
	Throttle *auth.Throttle
	Monitor  *Monitor
	Share    ShareManager
	// DevExec, when set, adds POST /api/v1/dev/exec (development only).
	DevExec DevExecFunc

	// GlitchtipURL is checked by /readyz and the monitor (any answer below 500).
	GlitchtipURL string
	// StateDir holds the scripts' last results (/var/lib/platform).
	StateDir string
	// LocalDump is the unencrypted local copy (/srv/glitchtip/backups/latest.dump).
	LocalDump string

	Version, Commit string
	Now             func() time.Time
}

type handler func(w http.ResponseWriter, r *http.Request, c auth.Caller)

type route struct {
	auth.Route
	h handler
}

// Server is the panel's http.Handler.
type Server struct {
	d       Deps
	routes  []route
	table   []auth.Route
	tpl     map[string]*template.Template
	metrics *metrics
	jobs    *jobs
	static  http.Handler
}

// jobs tracks the long actions (backup, restore test, clean-up), which run in
// the background so a page or an API call answers at once.
type jobs struct {
	mu      sync.Mutex
	running map[string]time.Time
}

func (j *jobs) start(name string, now time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, busy := j.running[name]; busy {
		return false
	}
	j.running[name] = now
	return true
}

func (j *jobs) done(name string) { j.mu.Lock(); delete(j.running, name); j.mu.Unlock() }

func (j *jobs) list() map[string]time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := map[string]time.Time{}
	for k, v := range j.running {
		out[k] = v
	}
	return out
}

// background are the actions that run as a job.
var background = map[string]bool{"backup_now": true, "restore_test": true, "cleanup_now": true}

func New(d Deps) (*Server, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &Server{d: d, metrics: newMetrics(), jobs: &jobs{running: map[string]time.Time{}}}
	pub, read, change := auth.LevelPublic, auth.LevelRead, auth.LevelChange
	add := func(method, pattern string, lvl auth.Level, action string, h handler) {
		s.routes = append(s.routes, route{auth.Route{Method: method, Pattern: pattern, Level: lvl, Action: action}, h})
	}
	add("GET", "/healthz", pub, "", s.healthz)
	add("GET", "/readyz", pub, "", s.readyz)
	add("GET", "/metrics", pub, "", s.serveMetrics)
	add("GET", "/login", pub, "", s.loginPage)
	add("POST", "/login", pub, "", s.login)
	add("GET", "/static/*", pub, "", s.serveStatic)

	add("GET", "/", read, "", s.statusPage)
	add("GET", "/settings", read, "", s.settingsPage)
	add("POST", "/settings", change, "", s.saveSettingsForm)
	add("POST", "/settings/share", change, "", s.saveShareForm)
	add("POST", "/settings/share/test", change, "", s.testShareForm)
	add("POST", "/stepup", read, "", s.stepUp)
	add("POST", "/logout", read, "", s.logout)

	add("GET", "/api/v1/status", read, "", s.apiStatus)
	add("GET", "/api/v1/settings", read, "", s.apiSettings)
	add("PUT", "/api/v1/settings", change, "", s.apiPutSettings)
	add("GET", "/api/v1/runner/repos", read, "runner_repos", s.apiRepos)
	add("GET", "/api/v1/backups", read, "", s.apiBackups)
	add("GET", "/api/v1/audit", read, "", s.apiAudit)
	add("GET", "/api/v1/share", read, "", s.apiShare)
	add("PUT", "/api/v1/share", change, "", s.apiPutShare)
	add("POST", "/api/v1/share/test", change, "", s.apiTestShare)
	for _, a := range ops.Actions {
		if a == "restart" {
			add("POST", "/api/v1/actions/restart/{part}", auth.LevelOperate, a, s.apiAction)
			add("POST", "/actions/restart/{part}", auth.LevelOperate, a, s.formAction)
			continue
		}
		add("POST", "/api/v1/actions/"+a, auth.LevelOperate, a, s.apiAction)
		add("POST", "/actions/"+a, auth.LevelOperate, a, s.formAction)
	}
	if d.DevExec != nil {
		add("POST", "/api/v1/dev/exec", auth.LevelOperate, devExecAction, s.apiDevExec)
	}
	for _, r := range s.routes {
		s.table = append(s.table, r.Route)
	}

	tpl, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	s.tpl = tpl
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	s.static = http.StripPrefix("/static/", http.FileServer(http.FS(sub)))
	return s, nil
}

func (s *Server) find(method, path string) (route, bool) {
	for _, r := range s.routes {
		if r.Method == method {
			if _, ok := auth.Find([]auth.Route{r.Route}, method, path); ok {
				return r, true
			}
		}
	}
	return route{}, false
}

// ServeHTTP: panic guard -> metrics -> access check -> CSRF -> handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := s.d.Now()
	label := "other"
	if rt, ok := s.find(r.Method, r.URL.Path); ok {
		label = rt.Pattern
	}
	rec := &statusRecorder{ResponseWriter: w, code: 200}
	defer func() {
		if p := recover(); p != nil {
			slog.Error("panic", "path", r.URL.Path, "panic", p)
			if !rec.wrote {
				jsonError(rec, http.StatusInternalServerError, "internal", "internal error")
			}
		}
		s.metrics.observe(label, rec.code, time.Since(start))
	}()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	auth.Middleware(s.table, s.resolve, s.deny, http.HandlerFunc(s.dispatch)).ServeHTTP(rec, r)
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	rt, ok := s.find(r.Method, r.URL.Path)
	if !ok {
		s.deny(w, r, http.StatusNotFound)
		return
	}
	c, _ := auth.CallerFrom(r.Context())
	if rt.Level != auth.LevelPublic && c.Owner && r.Method != http.MethodGet {
		tok := r.Header.Get("X-CSRF-Token")
		if tok == "" {
			tok = r.PostFormValue("csrf")
		}
		if subtle.ConstantTimeCompare([]byte(tok), []byte(c.CSRF)) != 1 || c.CSRF == "" {
			s.deny(w, r, http.StatusForbidden)
			return
		}
	}
	rt.h(w, r, c)
}

// resolve finds the caller: an API key in Authorization, or the session
// cookie. No caller is (nil, nil); the middleware turns that into 401.
func (s *Server) resolve(r *http.Request) (*auth.Caller, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || tok == "" {
			return nil, nil
		}
		k, err := s.d.Store.KeyByToken(tok)
		if errors.Is(err, store.ErrNoKey) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &auth.Caller{Key: k.Name, Actions: k.Actions}, nil
	}
	ck, err := r.Cookie(cookieName)
	if err != nil {
		return nil, nil
	}
	ss, ok := s.d.Sessions.Get(ck.Value)
	if !ok {
		return nil, nil
	}
	return &auth.Caller{Owner: true, SteppedUp: ss.SteppedUp(s.d.Now()), SessionID: ss.ID, CSRF: ss.CSRF}, nil
}

func isAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }

func (s *Server) deny(w http.ResponseWriter, r *http.Request, code int) {
	if isAPI(r) {
		msg := map[int][2]string{
			401: {"unauthorized", "log in or send an API key"},
			403: {"forbidden", "not allowed for this caller"},
			404: {"not_found", "no such route"},
		}[code]
		jsonError(w, code, msg[0], msg[1])
		return
	}
	switch code {
	case http.StatusUnauthorized:
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	case http.StatusForbidden:
		s.message(w, code, "Not allowed. Changes need a fresh code: unlock them on the Settings page.")
	default:
		s.message(w, code, "Not found.")
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type statusRecorder struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (s *statusRecorder) WriteHeader(c int) {
	if !s.wrote {
		s.code, s.wrote = c, true
	}
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// jsonError is the one error shape: {"error":{"code":...,"message":...}}.
func jsonError(w http.ResponseWriter, code int, c, msg string) {
	writeJSON(w, code, map[string]map[string]string{"error": {"code": c, "message": msg}})
}

// internal logs the detail and answers a generic 500.
func internal(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "path", r.URL.Path, "err", err)
	jsonError(w, http.StatusInternalServerError, "internal", "internal error")
}

// withTimeout runs f and gives up after d (a dead NFS mount can block for good).
func withTimeout[T any](d time.Duration, f func() (T, error)) (T, error) {
	type res struct {
		v   T
		err error
	}
	ch := make(chan res, 1)
	go func() { v, err := f(); ch <- res{v, err} }()
	select {
	case x := <-ch:
		return x.v, x.err
	case <-time.After(d):
		var zero T
		return zero, errors.New("timed out")
	}
}

// ---- health ----

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request, _ auth.Caller) {
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// glitchtipUp: any answer below 500 within 2 s.
func glitchtipUp(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode < 500
}

// readyz: 200 when Docker and GlitchTip answer, 503 otherwise. OMV missing
// is 200 "degraded": a NAS restart must not fail the box.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{}
	ready := true
	if err := s.d.Docker.Ping(ctx); err != nil {
		checks["docker"], ready = "down", false
	} else {
		checks["docker"] = "ok"
	}
	if glitchtipUp(ctx, s.d.GlitchtipURL) {
		checks["glitchtip"] = "ok"
	} else {
		checks["glitchtip"], ready = "down", false
	}
	status := "ok"
	if m := s.d.Mount.Check(ctx); !m.Present || !m.Writable {
		checks["omv"], status = "missing", "degraded"
	} else {
		checks["omv"] = "ok"
	}
	if !ready {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "down", "checks": checks})
		return
	}
	writeJSON(w, 200, map[string]any{"status": status, "checks": checks})
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	w.Header().Set("Cache-Control", "max-age=3600")
	s.static.ServeHTTP(w, r)
}
