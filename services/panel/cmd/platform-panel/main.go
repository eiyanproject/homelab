// platform-panel is the platform box's control panel (CT 117).
//
//	platform-panel serve  [--listen :8080] [--db /var/lib/platform/panel.db]
//	platform-panel adduser [--db ...] [--name owner]      reads the password on stdin
//	platform-panel addkey  --name command-center --actions read,backup_now,...
//
// adduser prints the TOTP setup key on its own line; addkey prints the key's
// token once. Neither value is stored in plain text anywhere.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/guard"
	"github.com/eiyanproject/homelab/services/panel/internal/ops"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
	"github.com/eiyanproject/homelab/services/panel/internal/store"
	"github.com/eiyanproject/homelab/services/panel/internal/system"
	"github.com/eiyanproject/homelab/services/panel/internal/web"
)

// Set at build time: -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

const defaultDB = "/var/lib/platform/panel.db"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "platform-panel:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: platform-panel serve|adduser|addkey [flags]")
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "adduser":
		return adduser(args[1:], stdin, stdout)
	case "addkey":
		return addkey(args[1:], stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, version, commit)
		return err
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// echo turns terminal echo off or on; it does nothing when stdin isn't a terminal.
func echo(on bool) {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	c := exec.Command("stty", arg)
	c.Stdin = os.Stdin
	_ = c.Run()
}

func adduser(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("adduser", flag.ContinueOnError)
	db := fs.String("db", defaultDB, "panel database")
	name := fs.String("name", "owner", "login name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "Password (12 characters or more): ")
	if stdin == os.Stdin {
		echo(false)
		defer echo(true)
	}
	pw, err := bufio.NewReader(stdin).ReadString('\n')
	fmt.Fprintln(os.Stderr)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	pw = strings.TrimRight(pw, "\r\n")
	if len(pw) < 12 {
		return errors.New("the password needs 12 characters or more")
	}
	st, _, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	secret, uri, err := auth.NewTOTPSecret("platform", *name)
	if err != nil {
		return err
	}
	if err := st.SetOwner(store.Owner{Name: *name, PasswordHash: hash, TOTPSecret: secret}); err != nil {
		return err
	}
	_ = st.Audit("cli", "adduser", *name, "")
	_, err = fmt.Fprintf(stdout, "Add this key to your authenticator app (or the otpauth link below):\n%s\n%s\n", secret, uri)
	return err
}

func addkey(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("addkey", flag.ContinueOnError)
	db := fs.String("db", defaultDB, "panel database")
	name := fs.String("name", "", "key name, e.g. command-center")
	acts := fs.String("actions", "", "comma-separated: read, runner_repos, or action names")
	if err := fs.Parse(args); err != nil {
		return err
	}
	allowed := append([]string{"read", "runner_repos", "dev_exec"}, ops.Actions...)
	var list []string
	for _, a := range strings.Split(*acts, ",") {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !slices.Contains(allowed, a) {
			return fmt.Errorf("unknown action %q (allowed: %s)", a, strings.Join(allowed, ", "))
		}
		list = append(list, a)
	}
	if *name == "" || len(list) == 0 {
		return errors.New("give --name and --actions")
	}
	st, _, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	tok, err := st.CreateKey(*name, list)
	if err != nil {
		return err
	}
	_ = st.Audit("cli", "addkey", *name+": "+strings.Join(list, ","), "")
	_, err = fmt.Fprintf(stdout, "Key %q (shown once; it is stored hashed):\n%s\n", *name, tok)
	return err
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", ":8080", "address to listen on")
	db := fs.String("db", defaultDB, "panel database")
	state := fs.String("state", "/var/lib/platform", "folder for the scripts' results and the pause flag")
	gtURL := fs.String("glitchtip-url", "http://127.0.0.1:8000/", "GlitchTip, for the health check")
	localDump := fs.String("local-dump", "/srv/glitchtip/backups/latest.dump", "the local unencrypted dump")
	devExec := fs.Bool("dev-exec", false, "development only: POST /api/v1/dev/exec runs commands for a dev_exec key")
	vmURLs := fs.String("vm-urls", ops.DefaultPaths().VMURLs, "VictoriaMetrics the backup reports to, comma or space separated; empty: none (a dev box)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, _, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	x := system.OSExec{}
	svc := system.OpenRC{X: x}
	files := system.OSFiles{}
	runners := system.OpenRCRunners{Svc: svc, X: x, Files: files, InitDir: "/etc/init.d", EnvDir: "/etc/gh-runner",
		Flag: filepath.Join(*state, "runners-paused")}
	docker := system.DockerCLI{X: x}
	mount := system.MountCheck{Root: settings.OMVRoot, Timeout: 2 * time.Second, Disk: system.Statfs{}}
	smb := &share.Manager{X: x, Root: settings.OMVRoot, RunDir: "/run/platform", Mounted: system.IsMountPoint}
	paths := ops.DefaultPaths()
	paths.VMURLs = strings.Join(strings.FieldsFunc(*vmURLs, func(r rune) bool { return r == ',' || r == ' ' }), " ")
	o := &ops.Ops{Store: st, Files: files, Services: svc, Runners: runners, X: x, P: paths,
		Share: smb, ShareConfig: st.Share}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := o.Sync(ctx); err != nil {
		slog.Warn("start-up: settings not fully written to the box", "err", err)
	}
	cfg := func() settings.Settings {
		s, err := st.Settings()
		if err != nil {
			slog.Error("guard: read settings", "err", err)
			return settings.Defaults()
		}
		return s
	}
	g := guard.New("/", system.Statfs{}, docker, runners, cfg, time.Now)
	g.Mark = filepath.Join(*state, "runners-paused-by-guard")
	mon := web.NewMonitor(docker, runners, *gtURL, time.Now)
	go g.Run(ctx, 30*time.Second)
	go mon.Run(ctx, 30*time.Second)
	go autoMount(ctx, o, st, smb)
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			if err := st.PruneAudit(180 * 24 * time.Hour); err != nil {
				slog.Warn("audit prune", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	deps := web.Deps{Store: st, Ops: o, Guard: g, Docker: docker, Mount: mount, Runners: runners,
		Sessions: auth.NewSessions(8*time.Hour, 24*time.Hour), Throttle: auth.NewThrottle(), Monitor: mon, Share: smb,
		GlitchtipURL: *gtURL, StateDir: *state, LocalDump: *localDump, Version: version, Commit: commit}
	if *devExec {
		deps.DevExec = web.ShellExec
		slog.Warn("development: POST /api/v1/dev/exec is on (serve --dev-exec)")
	}
	h, err := web.New(deps)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("panel listening", "addr", *listen, "version", version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

// autoMount tries the OMV share once at start when auto-mount is on and it
// is not mounted already. Once: there is no retry timer (see internal/share).
func autoMount(ctx context.Context, o *ops.Ops, st *store.Store, smb *share.Manager) {
	c, err := st.Share()
	if err != nil {
		slog.Warn("share: read settings", "err", err)
		return
	}
	if !c.Configured() || !c.AutoMount || smb.State().Mounted {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := o.Do(ctx, "share_mount", "", "panel", "")
	if err != nil || !res.OK {
		slog.Warn("share: auto-mount failed", "message", res.Message, "err", err)
	}
}
