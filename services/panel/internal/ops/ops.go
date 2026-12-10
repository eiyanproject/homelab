// Package ops changes the box: it applies settings to the files the services
// read (rolling back when a restart fails) and runs the named actions.
package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// Store is the part of the store ops needs.
type Store interface {
	Settings() (settings.Settings, error)
	PutSettings(settings.Settings, string) error
	Audit(actor, action, detail, ip string) error
}

// Paths are the files the panel renders and the scripts it runs.
type Paths struct {
	GlitchtipEnv string // /etc/glitchtip/env (a block in it)
	ComposeEnv   string // /opt/glitchtip/.env (compose interpolation)
	Crontab      string // /etc/crontabs/root (a block in it)
	BackupEnv    string // /etc/platform/backup.env
	CleanupEnv   string // /etc/platform/cleanup.env
	Scripts      string // /opt/platform
	VMURLs       string // VictoriaMetrics on both mon LXCs, for the backup metric
}

func DefaultPaths() Paths {
	return Paths{
		GlitchtipEnv: "/etc/glitchtip/env",
		ComposeEnv:   "/opt/glitchtip/.env",
		Crontab:      "/etc/crontabs/root",
		BackupEnv:    "/etc/platform/backup.env",
		CleanupEnv:   "/etc/platform/cleanup.env",
		Scripts:      "/opt/platform",
		VMURLs:       "http://192.168.0.200:8428 http://192.168.0.201:8428",
	}
}

// Actions a caller can run, by name. restart takes a part.
var Actions = []string{"backup_now", "restore_test", "cleanup_now", "runner_pause", "runner_resume", "restart", "share_mount"}

// RestartParts are the parts "restart" accepts.
var RestartParts = []string{"glitchtip", "runners", "panel"}

type Ops struct {
	Store    Store
	Files    system.Files
	Services system.Services
	Runners  system.Runners
	X        system.Exec
	P        Paths
	// ScriptTimeout bounds backup, restore test and clean-up.
	ScriptTimeout time.Duration
	// after runs f later (the panel restarting itself answers first).
	After func(d time.Duration, f func())
	// Share mounts the OMV share (share_mount); ShareConfig reads its setup.
	Share       Mounter
	ShareConfig func() (share.Config, error)
	// MkdirAll makes the folders on the share (os.MkdirAll when nil).
	MkdirAll func(path string, perm os.FileMode) error
}

// Mounter mounts the OMV share (internal/share.Manager).
type Mounter interface {
	Mount(ctx context.Context, c share.Config) error
}

const (
	blockBegin = "# BEGIN platform panel - edit in the panel, not here"
	blockEnd   = "# END platform panel"
)

// spliceBlock replaces the panel's block in cur, or appends it.
func spliceBlock(cur, body string) string {
	block := blockBegin + "\n" + body + blockEnd + "\n"
	i := strings.Index(cur, blockBegin)
	j := strings.Index(cur, blockEnd)
	if i >= 0 && j > i {
		return cur[:i] + block + strings.TrimPrefix(cur[j+len(blockEnd):], "\n")
	}
	if cur != "" && !strings.HasSuffix(cur, "\n") {
		cur += "\n"
	}
	return cur + block
}

func cronLine(hhmm, cmd string) string {
	h, m, _ := strings.Cut(hhmm, ":")
	hi, _ := strconv.Atoi(h)
	mi, _ := strconv.Atoi(m)
	return fmt.Sprintf("%d %d * * * %s\n", mi, hi, cmd)
}

type file struct {
	path  string
	mode  uint32
	block bool // the content is a block inside the file
	body  string
	part  string // what to restart when it changes: "glitchtip" or ""
}

func (o *Ops) files(s settings.Settings) []file {
	scripts := o.P.Scripts
	return []file{
		{o.P.GlitchtipEnv, 0o600, true, fmt.Sprintf("GLITCHTIP_MAX_EVENT_LIFE_DAYS=%d\n", s.EventDays), "glitchtip"},
		{o.P.ComposeEnv, 0o644, false, fmt.Sprintf("GLITCHTIP_UPLOADS=%s\n", s.UploadsDir), "glitchtip"},
		{o.P.Crontab, 0o600, true,
			cronLine(s.BackupTime, filepath.Join(scripts, "backup.sh")+" 2>&1 | logger -t platform-backup") +
				cronLine(s.CleanupTime, filepath.Join(scripts, "cleanup.sh")+" 2>&1 | logger -t platform-cleanup"), ""},
		{o.P.BackupEnv, 0o644, false, fmt.Sprintf("AGE_RECIPIENT=%s\nBACKUP_DIR=%s\nBACKUPS_KEPT=%d\nVM_URLS=%q\n",
			s.AgeRecipient, s.BackupDir, s.BackupsKept, o.P.VMURLs), ""},
		{o.P.CleanupEnv, 0o644, false, fmt.Sprintf("CLEANUP_UNUSED_HOURS=%d\nKEEP_CACHE_BYTES=%d\n",
			s.CleanupUnusedDays*24, int64(2)<<30), ""},
	}
}

type undo struct {
	path    string
	old     []byte
	existed bool
	mode    uint32
}

// ApplySettings validates next, writes what changed, restarts what needs it
// and records next. If a restart fails, every file goes back, the old runner
// set is restored, and the store keeps the old settings (fails closed).
func (o *Ops) ApplySettings(ctx context.Context, next settings.Settings, actor, ip string) error {
	if err := next.Validate(); err != nil {
		return err
	}
	cur, err := o.Store.Settings()
	if err != nil {
		return err
	}
	if err := o.apply(ctx, cur, next, false); err != nil {
		_ = o.Store.Audit(actor, "settings", "refused: "+err.Error(), ip)
		return err
	}
	if err := o.Store.PutSettings(next, actor); err != nil {
		return err
	}
	return o.Store.Audit(actor, "settings", diff(cur, next), ip)
}

// Sync writes the stored settings to the files at start-up, so a fresh box
// (or one Ansible just seeded) matches the database.
func (o *Ops) Sync(ctx context.Context) error {
	cur, err := o.Store.Settings()
	if err != nil {
		return err
	}
	return o.apply(ctx, cur, cur, true)
}

func (o *Ops) apply(ctx context.Context, cur, next settings.Settings, force bool) error {
	var undos []undo
	restart := map[string]bool{}
	rollback := func(cause error) error {
		for i := len(undos) - 1; i >= 0; i-- {
			u := undos[i]
			if u.existed {
				_ = o.Files.WriteAtomic(u.path, u.old, fsMode(u.mode))
			} else {
				_ = o.Files.Remove(u.path)
			}
		}
		if restart["runners"] {
			_ = o.Runners.Set(ctx, cur.Repos, cur.JobMemoryMiB, cur.JobCPUs)
		}
		if restart["glitchtip"] {
			_ = o.Services.Restart(ctx, "glitchtip")
		}
		slog.Warn("settings rolled back", "cause", cause)
		return fmt.Errorf("not applied, rolled back: %w", cause)
	}
	for _, f := range o.files(next) {
		old, existed, err := o.Files.Read(f.path)
		if err != nil {
			return rollback(err)
		}
		content := f.body
		if f.block {
			content = spliceBlock(string(old), f.body)
		}
		if existed && bytes.Equal(old, []byte(content)) {
			continue
		}
		if err := o.Files.WriteAtomic(f.path, []byte(content), fsMode(f.mode)); err != nil {
			return rollback(err)
		}
		undos = append(undos, undo{f.path, old, existed, f.mode})
		if f.part != "" {
			restart[f.part] = true
		}
	}
	if force || !reflect.DeepEqual(cur.Repos, next.Repos) || cur.JobMemoryMiB != next.JobMemoryMiB || cur.JobCPUs != next.JobCPUs {
		restart["runners"] = true
		if err := o.Runners.Set(ctx, next.Repos, next.JobMemoryMiB, next.JobCPUs); err != nil {
			return rollback(err)
		}
	}
	if restart["glitchtip"] && !force {
		if err := o.Services.Restart(ctx, "glitchtip"); err != nil {
			return rollback(err)
		}
	}
	return nil
}

func diff(a, b settings.Settings) string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	t := va.Type()
	var out []string
	for i := 0; i < t.NumField(); i++ {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			name := t.Field(i).Tag.Get("json")
			out = append(out, fmt.Sprintf("%s: %v -> %v", name, va.Field(i).Interface(), vb.Field(i).Interface()))
		}
	}
	if len(out) == 0 {
		return "no change"
	}
	return strings.Join(out, "; ")
}

// Result is what an action reports back.
type Result struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// ErrUnknownAction is returned for an action or part not in the lists.
var ErrUnknownAction = errors.New("unknown action")

// Do runs one action and audits it. part is only for "restart".
func (o *Ops) Do(ctx context.Context, action, part, actor, ip string) (Result, error) {
	res, err := o.do(ctx, action, part)
	if errors.Is(err, ErrUnknownAction) {
		return res, err
	}
	name := action
	if part != "" {
		name += " " + part
	}
	if err != nil {
		res = Result{OK: false, Message: err.Error()}
	}
	_ = o.Store.Audit(actor, name, res.Message, ip)
	return res, nil
}

func (o *Ops) script(ctx context.Context, name string) (Result, error) {
	timeout := o.ScriptTimeout
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := o.X.Run(ctx, filepath.Join(o.P.Scripts, name))
	msg := lastLine(out)
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		return Result{OK: false, Message: msg}, nil
	}
	return Result{OK: true, Message: msg}, nil
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if len(l) > 300 {
		l = l[:300]
	}
	return l
}

func (o *Ops) do(ctx context.Context, action, part string) (Result, error) {
	switch action {
	case "backup_now":
		return o.script(ctx, "backup.sh")
	case "restore_test":
		return o.script(ctx, "restore-test.sh")
	case "cleanup_now":
		return o.script(ctx, "cleanup.sh")
	case "share_mount":
		if o.Share != nil && o.ShareConfig != nil {
			return o.mountShare(ctx)
		}
	case "runner_pause":
		return Result{true, "runners paused"}, o.Runners.Pause(ctx)
	case "runner_resume":
		return Result{true, "runners resumed"}, o.Runners.Resume(ctx)
	case "restart":
		switch part {
		case "glitchtip":
			return Result{true, "GlitchTip restarted"}, o.Services.Restart(ctx, "glitchtip")
		case "runners":
			cur, err := o.Store.Settings()
			if err != nil {
				return Result{}, err
			}
			return Result{true, "runners restarted"}, o.Runners.Set(ctx, cur.Repos, cur.JobMemoryMiB, cur.JobCPUs)
		case "panel":
			after := o.After
			if after == nil {
				after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
			}
			after(time.Second, func() { _ = o.Services.Restart(context.Background(), "platform-panel") })
			return Result{true, "panel restarting"}, nil
		}
	}
	return Result{}, ErrUnknownAction
}

// mountShare mounts (or reconnects) the OMV share, makes the backup and
// uploads folders on it, and restarts GlitchTip so its uploads folder is the
// one on the share, not the empty folder underneath.
func (o *Ops) mountShare(ctx context.Context) (Result, error) {
	c, err := o.ShareConfig()
	if err != nil {
		return Result{}, err
	}
	if err := o.Share.Mount(ctx, c); err != nil {
		return Result{OK: false, Message: "not mounted: " + err.Error()}, nil
	}
	cur, err := o.Store.Settings()
	if err != nil {
		return Result{}, err
	}
	mkdir := o.MkdirAll
	if mkdir == nil {
		mkdir = os.MkdirAll
	}
	for _, d := range []string{cur.BackupDir, cur.UploadsDir} {
		if err := mkdir(d, 0o770); err != nil {
			return Result{OK: false, Message: "mounted, but could not make " + d + ": " + err.Error()}, nil
		}
	}
	if err := o.Services.Restart(ctx, "glitchtip"); err != nil {
		return Result{OK: false, Message: "mounted, but GlitchTip did not restart: " + err.Error()}, nil
	}
	return Result{OK: true, Message: "share mounted at " + settings.OMVRoot + "; GlitchTip restarted"}, nil
}
