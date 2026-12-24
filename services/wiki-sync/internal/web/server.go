// Package web is wiki-sync's LAN HTTP side and its loop: when to run a
// pass, /readyz, /metrics, /status, a manual sync and the dev exec route.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline"
	wsync "github.com/eiyanproject/homelab/services/wiki-sync/internal/sync"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

// Server holds the loop's state and serves HTTP.
type Server struct {
	Version, Commit string
	VaultRoot       string
	StatePath       string
	OutlineURL      string
	KeyFile         string // the Outline API key
	SyncthingURL    string
	DevKeyFile      string
	// Write-back (docs/WIKI.md): the vaults it is on for, one per line, "*"
	// for all; and Syncthing's config.xml, for its API key.
	WriteBackFile   string
	SyncthingConfig string
	Settle          time.Duration // 0 = a minute (tests)
	DevExec         DevExecFunc   // nil: no dev exec route
	Log             *slog.Logger
	HTTP            *http.Client

	// Loop timing (tests shorten these).
	ScanEvery time.Duration // look for changed files
	FullEvery time.Duration // a pass even when nothing changed
	ForceAt   int           // hour (local) of the nightly forced pass, -1 = never

	mu          sync.Mutex
	started     time.Time
	last        *wsync.Result
	lastErr     string
	lastAt      time.Time
	lastOK      time.Time
	lastForced  time.Time
	passes      map[string]int // ok, error, busy, nokey
	writes      map[string]int
	errorsTotal int
	kick        chan bool // true = forced
}

func (s *Server) init() {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.HTTP == nil {
		s.HTTP = &http.Client{Timeout: 10 * time.Second}
	}
	if s.ScanEvery == 0 {
		s.ScanEvery = 30 * time.Second
	}
	if s.FullEvery == 0 {
		s.FullEvery = 15 * time.Minute
	}
	s.passes = map[string]int{}
	s.writes = map[string]int{}
	s.kick = make(chan bool, 1)
	s.started = time.Now()
}

// key is the Outline API key, "" until the owner saved one.
func (s *Server) key() string {
	b, err := os.ReadFile(s.KeyFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Server) client() *outline.Client {
	return &outline.Client{Base: s.OutlineURL, Key: s.key()}
}

// RunPass runs one pass now and records it.
func (s *Server) RunPass(ctx context.Context, force bool) (*wsync.Result, error) {
	if s.key() == "" {
		s.record(nil, errors.New("no Outline API key yet (wiki-sync setkey)"), "nokey", force)
		return nil, errNoKey
	}
	saves, skip, problems := s.prepareWriteBack(ctx)
	sy := s.syncer(saves)
	sy.Skip = func(v string) bool { return skip[v] }
	start := time.Now()
	res, err := sy.Pass(ctx, force)
	if res != nil {
		res.Errors = append(res.Errors, problems...)
	}
	kind := "ok"
	switch {
	case errors.Is(err, vault.ErrBusy):
		kind = "busy"
	case err != nil || (res != nil && len(res.Errors) > 0):
		kind = "error"
	}
	s.record(res, err, kind, force)
	if err == nil {
		s.Log.Info("pass", "forced", force, "took", time.Since(start).Round(time.Millisecond).String(),
			"created", res.Created, "updated", res.Updated, "moved", res.Moved,
			"deleted", res.Deleted, "uploaded", res.Uploaded,
			"saved", res.Saved, "conflicts", res.Conflict, "held", len(res.Held), "errors", len(res.Errors))
	} else if kind != "busy" {
		s.Log.Error("pass failed", "err", err)
	}
	return res, err
}

var errNoKey = errors.New("no Outline API key yet")

func (s *Server) record(res *wsync.Result, err error, kind string, force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passes[kind]++
	if kind == "busy" {
		return
	}
	s.lastAt = time.Now()
	if res != nil {
		s.last = res
		s.writes["created"] += res.Created
		s.writes["updated"] += res.Updated
		s.writes["moved"] += res.Moved
		s.writes["deleted"] += res.Deleted
		s.writes["uploaded"] += res.Uploaded
		s.writes["saved"] += res.Saved
		s.writes["conflict"] += res.Conflict
		s.errorsTotal += len(res.Errors)
	}
	switch {
	case err != nil:
		s.lastErr = err.Error()
		s.errorsTotal++
	case res != nil && len(res.Errors) > 0:
		s.lastErr = fmt.Sprintf("%d problem(s), first: %s", len(res.Errors), res.Errors[0])
	default:
		s.lastErr = ""
		s.lastOK = s.lastAt
		if force {
			s.lastForced = s.lastAt
		}
	}
}

// Loop runs passes until ctx ends: when the files changed and then held
// still for one scan, when a page edited in Outline is ready to be saved,
// every FullEvery, nightly forced, and on a kick.
func (s *Server) Loop(ctx context.Context) {
	tick := time.NewTicker(s.ScanEvery)
	defer tick.Stop()
	var prev, synced string
	lastFull := time.Time{}
	for {
		force := false
		select {
		case <-ctx.Done():
			return
		case force = <-s.kick:
		case <-tick.C:
			fp, busy, err := vault.Fingerprint(s.VaultRoot)
			if err != nil {
				s.Log.Error("scan", "err", err)
				continue
			}
			stable := fp == prev
			prev = fp
			if busy || !stable {
				continue
			}
			now := time.Now()
			s.mu.Lock()
			forcedToday := s.lastForced.YearDay() == now.YearDay() && s.lastForced.Year() == now.Year()
			s.mu.Unlock()
			switch {
			case s.ForceAt >= 0 && now.Hour() == s.ForceAt && !forcedToday:
				force = true
			case fp != synced, now.Sub(lastFull) >= s.FullEvery, s.editPending(ctx):
			default:
				continue
			}
		}
		if _, err := s.RunPass(ctx, force); err == nil {
			synced = prev
			lastFull = time.Now()
		}
	}
}

// Kick asks the loop for a pass now.
func (s *Server) Kick(force bool) {
	select {
	case s.kick <- force:
	default:
	}
}

// Handler is the HTTP side. Call it once; it also sets the server up.
func (s *Server) Handler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /{$}", s.status)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("POST /api/v1/sync", func(w http.ResponseWriter, r *http.Request) {
		s.Kick(r.URL.Query().Get("force") == "1")
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
	})
	mux.HandleFunc("POST /api/v1/write-back", sameOrigin(s.apiWriteBack))
	mux.HandleFunc("POST /api/v1/held/discard", sameOrigin(s.apiDiscard))
	if s.DevExec != nil {
		mux.HandleFunc("POST /api/v1/dev/exec", s.apiDevExec)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// checks is what /readyz and /status report.
func (s *Server) checks(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.key() == "" {
		out["outline_key"] = "missing: wiki-sync setkey"
	} else if err := s.client().Check(ctx); err != nil {
		out["outline_key"] = err.Error()
	} else {
		out["outline_key"] = "ok"
	}
	out["outline"] = s.get(ctx, strings.TrimRight(s.OutlineURL, "/")+"/_health")
	out["syncthing"] = s.get(ctx, strings.TrimRight(s.SyncthingURL, "/")+"/rest/noauth/health")
	s.mu.Lock()
	switch {
	case s.lastErr != "":
		out["last_pass"] = s.lastErr
	case !s.lastOK.IsZero() && time.Since(s.lastOK) > time.Hour:
		out["last_pass"] = "no successful pass for " + wsync.Since(s.lastOK)
	case s.lastOK.IsZero() && time.Since(s.started) > time.Hour:
		out["last_pass"] = "no successful pass since the start, " + wsync.Since(s.started)
	default:
		out["last_pass"] = "ok"
	}
	s.mu.Unlock()
	return out
}

func (s *Server) get(ctx context.Context, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return err.Error()
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.Status
	}
	return "ok"
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	c := s.checks(ctx)
	code, status := http.StatusOK, "ok"
	for _, v := range c {
		if v != "ok" {
			code, status = http.StatusServiceUnavailable, "fail"
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "checks": c})
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP wiki_sync_build_info The running wiki-sync.\n# TYPE wiki_sync_build_info gauge\n")
	fmt.Fprintf(&b, "wiki_sync_build_info{version=%q,commit=%q} 1\n", s.Version, s.Commit)
	fmt.Fprintf(&b, "# HELP wiki_sync_passes_total Passes by result (ok, error, busy, nokey).\n# TYPE wiki_sync_passes_total counter\n")
	for _, k := range []string{"ok", "error", "busy", "nokey"} {
		fmt.Fprintf(&b, "wiki_sync_passes_total{result=%q} %d\n", k, s.passes[k])
	}
	fmt.Fprintf(&b, "# HELP wiki_sync_writes_total Outline writes by kind.\n# TYPE wiki_sync_writes_total counter\n")
	for _, k := range []string{"created", "updated", "moved", "deleted", "uploaded", "saved", "conflict"} {
		fmt.Fprintf(&b, "wiki_sync_writes_total{op=%q} %d\n", k, s.writes[k])
	}
	held := 0
	if s.last != nil {
		held = len(s.last.Held)
	}
	fmt.Fprintf(&b, "# HELP wiki_sync_held_pages Pages with an Outline edit that is not in the vault.\n# TYPE wiki_sync_held_pages gauge\n")
	fmt.Fprintf(&b, "wiki_sync_held_pages %d\n", held)
	fmt.Fprintf(&b, "# HELP wiki_sync_errors_total Failed passes and pages.\n# TYPE wiki_sync_errors_total counter\n")
	fmt.Fprintf(&b, "wiki_sync_errors_total %d\n", s.errorsTotal)
	fmt.Fprintf(&b, "# HELP wiki_sync_last_success_timestamp_seconds When the last pass with no errors ended.\n# TYPE wiki_sync_last_success_timestamp_seconds gauge\n")
	var ts float64
	if !s.lastOK.IsZero() {
		ts = float64(s.lastOK.Unix())
	}
	fmt.Fprintf(&b, "wiki_sync_last_success_timestamp_seconds %g\n", ts)
	if s.last != nil {
		fmt.Fprintf(&b, "# HELP wiki_sync_pages Pages per vault after the last pass.\n# TYPE wiki_sync_pages gauge\n")
		names := make([]string, 0, len(s.last.Docs))
		for n := range s.last.Docs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(&b, "wiki_sync_pages{vault=%q} %d\n", n, s.last.Docs[n])
		}
	}
	// nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter -- text/plain metrics, never HTML
	_, _ = w.Write([]byte(b.String()))
}

var statusPage = template.Must(template.New("s").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>wiki-sync</title>
<style>body{font:15px system-ui,sans-serif;margin:2rem;max-width:56rem}td,th{padding:.2rem .8rem;text-align:left}.bad{color:#b00}</style></head>
<body><h1>wiki-sync</h1>
<p>{{.Version}} ({{.Commit}}) · vaults in <code>{{.Root}}</code> · Outline at <code>{{.Outline}}</code></p>
<h2>Checks</h2><table>{{range $k, $v := .Checks}}<tr><th>{{$k}}</th><td{{if ne $v "ok"}} class="bad"{{end}}>{{$v}}</td></tr>{{end}}</table>
<h2>Last pass</h2><p>{{.LastAt}}; last with no errors {{.LastOK}}; last forced {{.LastForced}}</p>
{{with .Last}}<p>created {{.Created}}, updated {{.Updated}}, moved {{.Moved}}, deleted {{.Deleted}}, uploaded {{.Uploaded}}, Outline edits saved {{.Saved}}, conflicts {{.Conflict}}</p>
{{if .Held}}<h2>Outline edits not in the vault</h2>
<p>These pages are left alone until you edit them again in Outline or discard the edit.</p>
<table><tr><th>vault</th><th>note</th><th>why</th><th></th></tr>{{range .Held}}<tr><td>{{.Vault}}</td><td>{{.Note}}</td><td class="bad">{{.Reason}}</td>
<td><form method="post" action="/api/v1/held/discard"><input type="hidden" name="id" value="{{.ID}}"><button>Discard the edit</button></form></td></tr>{{end}}</table>{{end}}
{{if .Errors}}<h2>Errors</h2><ul>{{range .Errors}}<li class="bad">{{.}}</li>{{end}}</ul>{{end}}{{end}}
<h2>Vaults</h2>
<p>With <b>save edits</b> on, a text edit made in Outline is written into the vault note and syncs to your devices. Off, it is overwritten.</p>
<table><tr><th>vault</th><th>pages</th><th>save edits</th><th></th></tr>{{$all := .All}}{{range .Vaults}}<tr><td>{{.Name}}</td><td>{{.Pages}}</td><td>{{if .On}}on{{else}}off{{end}}</td>
<td>{{if not $all}}<form method="post" action="/api/v1/write-back"><input type="hidden" name="vault" value="{{.Name}}"><input type="hidden" name="on" value="{{if .On}}0{{else}}1{{end}}"><button>Turn {{if .On}}off{{else}}on{{end}}</button></form>{{end}}</td></tr>{{end}}
<tr><th>All vaults, new ones too</th><td></td><td>{{if .All}}on{{else}}off{{end}}</td><td><form method="post" action="/api/v1/write-back"><input type="hidden" name="vault" value="*"><input type="hidden" name="on" value="{{if .All}}0{{else}}1{{end}}"><button>Turn {{if .All}}off{{else}}on{{end}}</button></form></td></tr></table>
<h2>Sync</h2>
<form method="post" action="/api/v1/sync"><button>Sync now</button></form>
<form method="post" action="/api/v1/sync?force=1"><button>Rewrite every page</button></form>
</body></html>`))

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	c := s.checks(ctx)
	on := s.writeBack()
	s.mu.Lock()
	data := map[string]any{
		"All": on["*"], "Vaults": s.vaultRows(on),
		"Version": s.Version, "Commit": s.Commit, "Root": s.VaultRoot, "Outline": s.OutlineURL,
		"Checks": c, "Last": s.last, "LastAt": wsync.Since(s.lastAt), "LastOK": wsync.Since(s.lastOK),
		"LastForced": wsync.Since(s.lastForced),
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = statusPage.Execute(w, data)
}
