// wiki-sync keeps Outline matching the vaults Syncthing received
// (docs/WIKI.md).
//
//	wiki-sync serve [--dev-exec]   the loop and the LAN HTTP side (:8090)
//	wiki-sync once [--force]       one pass now, the result as JSON
//	wiki-sync setkey               save the Outline API key, read from stdin
//	wiki-sync devkey               make the dev exec key if missing, print it
//	wiki-sync version
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/web"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wiki-sync:", err)
		os.Exit(1)
	}
}

type paths struct {
	vaults, state, outline, key, syncthing, syncthingConfig, writeBack, devKey string
}

func common(fs *flag.FlagSet) *paths {
	p := &paths{}
	fs.StringVar(&p.vaults, "vaults", "/srv/vaults", "the received vaults, one folder each")
	fs.StringVar(&p.state, "state", "/var/lib/wiki-sync/state.json", "the sync's state file")
	fs.StringVar(&p.outline, "outline", "http://127.0.0.1:3000", "Outline's address")
	fs.StringVar(&p.key, "key-file", "/etc/wiki-sync/api-key", "the Outline API key")
	fs.StringVar(&p.syncthing, "syncthing", "http://127.0.0.1:8384", "Syncthing's address")
	fs.StringVar(&p.syncthingConfig, "syncthing-config", "/srv/wiki/syncthing/config/config.xml", "Syncthing's config file, for its API key")
	fs.StringVar(&p.writeBack, "write-back-file", "/etc/wiki-sync/write-back", "the vaults Outline edits are saved to")
	fs.StringVar(&p.devKey, "dev-key-file", "/etc/wiki-sync/dev-key", "the dev exec key")
	return p
}

func server(p *paths) *web.Server {
	return &web.Server{
		Version: version, Commit: commit,
		VaultRoot: p.vaults, StatePath: p.state, OutlineURL: p.outline,
		KeyFile: p.key, SyncthingURL: p.syncthing, DevKeyFile: p.devKey,
		SyncthingConfig: p.syncthingConfig, WriteBackFile: p.writeBack,
		Log: slog.New(slog.NewTextHandler(os.Stderr, nil)), ForceAt: 3,
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: wiki-sync serve|once|setkey|devkey|version")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	p := common(fs)
	switch args[0] {
	case "serve":
		listen := fs.String("listen", ":8090", "HTTP address")
		dev := fs.Bool("dev-exec", false, "development only: POST /api/v1/dev/exec for the dev key")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		s := server(p)
		if *dev {
			s.DevExec = web.ShellExec
		}
		h := s.Handler()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		go s.Loop(ctx)
		srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 90 * time.Second}
		go func() {
			<-ctx.Done()
			sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(sh)
		}()
		s.Log.Info("wiki-sync serving", "listen", *listen, "version", version, "commit", commit, "dev_exec", *dev)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case "once":
		force := fs.Bool("force", false, "rewrite every page")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		s := server(p)
		s.Handler()
		res, err := s.RunPass(context.Background(), *force)
		if res != nil {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(res)
		}
		return err
	case "setkey":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(os.Stderr, "Outline API key (Settings -> API, starts ol_api_): ")
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no key on stdin")
		}
		key := strings.TrimSpace(line)
		if key == "" {
			return errors.New("empty key")
		}
		return writeSecret(p.key, key)
	case "devkey":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if b, err := os.ReadFile(p.devKey); err == nil && strings.TrimSpace(string(b)) != "" {
			fmt.Println(strings.TrimSpace(string(b)))
			return nil
		}
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		key := "wsd_" + base64.RawURLEncoding.EncodeToString(raw)
		if err := writeSecret(p.devKey, key); err != nil {
			return err
		}
		fmt.Println(key)
		return nil
	case "version":
		fmt.Println(version, commit)
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func writeSecret(path, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(value+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
