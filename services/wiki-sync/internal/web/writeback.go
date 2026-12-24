package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	wsync "github.com/eiyanproject/homelab/services/wiki-sync/internal/sync"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/syncthing"
)

// writeBack is the vaults Outline edits are saved to; "*" is all of them.
func (s *Server) writeBack() map[string]bool {
	on := map[string]bool{}
	b, err := os.ReadFile(s.WriteBackFile)
	if err != nil {
		return on
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			on[l] = true
		}
	}
	return on
}

func (s *Server) saveWriteBack(on map[string]bool) error {
	names := make([]string, 0, len(on))
	for n := range on {
		names = append(names, n+"\n")
	}
	sort.Strings(names)
	tmp := s.WriteBackFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(names, "")), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.WriteBackFile)
}

// vaultNames is the vaults on the disk.
func (s *Server) vaultNames() []string {
	var out []string
	entries, _ := os.ReadDir(s.VaultRoot)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

type vaultRow struct {
	Name  string
	Pages int
	On    bool
}

// vaultRows is the status page's table; the caller holds s.mu.
func (s *Server) vaultRows(on map[string]bool) []vaultRow {
	var out []vaultRow
	for _, n := range s.vaultNames() {
		r := vaultRow{Name: n, On: on["*"] || on[n]}
		if s.last != nil {
			r.Pages = s.last.Docs[n]
		}
		out = append(out, r)
	}
	return out
}

func (s *Server) syncer(saves map[string]string) *wsync.Syncer {
	sy := &wsync.Syncer{Root: s.VaultRoot, StatePath: s.StatePath, API: s.client(), Log: s.Log, Settle: s.Settle}
	sy.WriteBack = func(v string) bool { _, ok := saves[v]; return ok }
	sy.Wrote = func(v, rel string) {
		c, err := s.syncthing()
		if err == nil {
			err = c.Scan(context.Background(), saves[v], rel)
		}
		if err != nil { // it notices by itself a little later
			s.Log.Warn("asking Syncthing to look at a note", "vault", v, "note", rel, "err", err)
		}
	}
	return sy
}

func (s *Server) syncthing() (*syncthing.Client, error) {
	key, err := syncthing.KeyFrom(s.SyncthingConfig)
	if err != nil {
		return nil, err
	}
	return &syncthing.Client{Base: s.SyncthingURL, Key: key, HTTP: s.HTTP}, nil
}

// prepareWriteBack makes Syncthing's folders match the switches. saves is the
// vaults (with their folder's id) whose edits can be saved now; skip is those
// that are on but not ready, which the pass must leave alone: treating them
// as off would write over their edits.
func (s *Server) prepareWriteBack(ctx context.Context) (saves map[string]string, skip map[string]bool, problems []string) {
	on := s.writeBack()
	saves, skip = map[string]string{}, map[string]bool{}
	c, err := s.syncthing()
	var folders map[string]syncthing.Folder
	if err == nil {
		folders, err = c.Folders(ctx)
	}
	if err != nil && len(on) > 0 {
		problems = append(problems, "Syncthing: "+err.Error())
	}
	for _, n := range s.vaultNames() {
		want := on["*"] || on[n]
		f, shared := folders[n]
		switch {
		case err != nil:
			skip[n] = want
		case !shared:
			if want {
				skip[n] = true
				problems = append(problems, n+": not a Syncthing folder, so its edits cannot be saved")
			}
		case want:
			if err := c.SetType(ctx, f, syncthing.Both); err != nil {
				skip[n] = true
				problems = append(problems, fmt.Sprintf("%s: %v", n, err))
			} else {
				saves[n] = f.ID
			}
		default:
			if err := c.SetType(ctx, f, syncthing.Receive); err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", n, err))
			}
		}
	}
	return saves, skip, problems
}

// editPending reports an Outline edit that is ready to be saved.
func (s *Server) editPending(ctx context.Context) bool {
	on := s.writeBack()
	if len(on) == 0 || s.key() == "" {
		return false
	}
	sy := s.syncer(nil)
	sy.WriteBack = func(v string) bool { return on["*"] || on[v] }
	p, err := sy.Pending(ctx)
	if err != nil {
		s.Log.Warn("looking for Outline edits", "err", err)
	}
	return p
}

// sameOrigin refuses a form another website makes the browser send.
func sameOrigin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" {
			if u, err := url.Parse(o); err != nil || u.Host != r.Host {
				jsonError(w, http.StatusForbidden, "from another site")
				return
			}
		}
		h(w, r)
	}
}

func (s *Server) apiWriteBack(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("vault")
	known := name == "*"
	for _, n := range s.vaultNames() {
		known = known || n == name
	}
	if !known {
		jsonError(w, http.StatusNotFound, "no such vault")
		return
	}
	s.mu.Lock()
	on := s.writeBack()
	if r.FormValue("on") == "1" {
		on[name] = true
	} else {
		delete(on, name)
	}
	err := s.saveWriteBack(on)
	s.mu.Unlock()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Log.Info("save edits switched", "vault", name, "on", on[name], "file", filepath.Base(s.WriteBackFile))
	s.Kick(false)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) apiDiscard(w http.ResponseWriter, r *http.Request) {
	if err := s.syncer(nil).Discard(r.Context(), r.FormValue("id")); err != nil {
		jsonError(w, http.StatusConflict, err.Error())
		return
	}
	s.Kick(false)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
