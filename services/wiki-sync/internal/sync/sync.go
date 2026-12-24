// Package sync makes Outline match the vaults: one collection per vault,
// one page per note or folder, kept by vault path in a state file so a
// renamed note keeps its page and URL.
package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

// Marker is in the description of every collection the sync made, so a
// rebuild after a lost state removes only those.
const Marker = "wiki-sync"

// Describe is a collection's description.
func Describe(name string, writeBack bool) string {
	if writeBack {
		return fmt.Sprintf("Synced with the %s vault by %s. Text edits made here are saved to the vault.", name, Marker)
	}
	return fmt.Sprintf("Synced from the %s vault by %s. Edits made here are overwritten.", name, Marker)
}

// API is the Outline the sync writes to (outline.Client in production).
type API interface {
	Collections(ctx context.Context) ([]outline.Collection, error)
	CreateCollection(ctx context.Context, name, description string) (outline.Collection, error)
	DeleteCollection(ctx context.Context, id string) error
	UpdateCollection(ctx context.Context, id, description string) error
	DocInfo(ctx context.Context, id string) (outline.Document, error)
	RecentDocs(ctx context.Context, offset int) ([]outline.Document, error)
	CreateDoc(ctx context.Context, collectionID, parentID, title, text string) (outline.Document, error)
	UpdateDoc(ctx context.Context, id, title, text string) (outline.Document, error)
	MoveDoc(ctx context.Context, id, collectionID, parentID string) error
	DeleteDoc(ctx context.Context, id string) error
	Upload(ctx context.Context, docID, name, contentType string, data []byte) (string, error)
}

// DocState is what the sync knows of one page.
type DocState struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Parent   string `json:"parent"`
	SrcHash  string `json:"src_hash,omitempty"`
	TextHash string `json:"text_hash,omitempty"`
	// Write-back (writeback.go): when Outline last had what the sync knows,
	// and why an edit made since is not in the vault.
	Updated time.Time `json:"updated,omitzero"`
	Held    string    `json:"held,omitempty"`

	wait bool // edited moments ago: leave the page alone in this pass
}

// FileState is one uploaded file.
type FileState struct {
	Hash string `json:"hash"`
	URL  string `json:"url"`
}

// VaultState is one vault's collection and pages.
type VaultState struct {
	Collection string               `json:"collection"`
	Docs       map[string]*DocState `json:"docs"`
	Files      map[string]FileState `json:"files"`
}

// State is the whole state file.
type State struct {
	Vaults map[string]*VaultState `json:"vaults"`
}

// Result counts what one pass did.
type Result struct {
	Vaults   int            `json:"vaults"`
	Docs     map[string]int `json:"docs"`
	Created  int            `json:"created"`
	Updated  int            `json:"updated"`
	Moved    int            `json:"moved"`
	Deleted  int            `json:"deleted"`
	Uploaded int            `json:"uploaded"`
	Saved    int            `json:"saved"`     // Outline edits written to the vault
	Conflict int            `json:"conflicts"` // of which the vault's version stayed
	Held     []Held         `json:"held,omitempty"`
	Errors   []string       `json:"errors,omitempty"`
	Rebuilt  bool           `json:"rebuilt,omitempty"`
}

// Syncer runs passes. Not safe for two passes at once: the caller serialises.
type Syncer struct {
	Root      string // the received vaults, one folder each
	StatePath string
	API       API
	Log       *slog.Logger

	// WriteBack reports a vault whose pages' edits are saved to it (nil: none).
	WriteBack func(vault string) bool
	// Skip reports a vault to leave alone in this pass (nil: none).
	Skip func(vault string) bool
	// Wrote is told of a file written into a vault (nil: nobody).
	Wrote func(vault, rel string)
	// Settle is how long an edited page must have been left alone; 0 = a minute.
	Settle time.Duration
}

func (s *Syncer) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// load reads the state; missing reports a state file that was never written
// or was lost.
func (s *Syncer) load() (st *State, missing bool, err error) {
	st = &State{Vaults: map[string]*VaultState{}}
	raw, err := os.ReadFile(s.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return st, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, false, fmt.Errorf("state %s: %w", s.StatePath, err)
	}
	if st.Vaults == nil {
		st.Vaults = map[string]*VaultState{}
	}
	return st, false, nil
}

// lock takes an exclusive lock next to the state file, waiting for it.
func (s *Syncer) lock() (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.StatePath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.StatePath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}

// save writes the state atomically.
func (s *Syncer) save(st *State) error {
	raw, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.StatePath), 0o700); err != nil {
		return err
	}
	tmp := s.StatePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.StatePath)
}

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Pass makes Outline match the vaults once. force rewrites every page,
// undoing edits made in Outline. vault.ErrBusy: try again later.
func (s *Syncer) Pass(ctx context.Context, force bool) (*Result, error) {
	// One pass at a time, also across processes (serve's loop and a manual
	// wiki-sync once): they share the state file.
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	vaults, err := vault.Scan(s.Root)
	if err != nil {
		return nil, err
	}
	st, missing, err := s.load()
	if err != nil {
		return nil, err
	}
	res := &Result{Vaults: len(vaults), Docs: map[string]int{}}
	colls, err := s.API.Collections(ctx)
	if err != nil {
		return nil, err
	}
	if missing {
		// No state: whatever the sync made before is unknown, so remove its
		// collections and build them again.
		for _, c := range colls {
			if strings.Contains(c.Description, Marker) {
				if err := s.API.DeleteCollection(ctx, c.ID); err != nil && !outline.NotFound(err) {
					return nil, err
				}
				res.Rebuilt = true
			}
		}
		colls = nil
		if err := s.save(st); err != nil {
			return nil, err
		}
	}
	have := map[string]string{}
	for _, c := range colls {
		have[c.ID] = c.Description
	}
	recent, err := s.recent(ctx, st)
	if err != nil {
		return nil, err
	}

	want := map[string]bool{}
	for _, v := range vaults {
		want[v.Name] = true
		vs := st.Vaults[v.Name]
		if s.Skip != nil && s.Skip(v.Name) {
			if vs != nil {
				res.Docs[v.Name] = len(vs.Docs)
			}
			continue
		}
		if vs != nil {
			switch about, ok := have[vs.Collection]; {
			case !ok:
				s.log().Warn("collection gone from Outline, making it again", "vault", v.Name)
				vs = nil
			case about != Describe(v.Name, s.saves(v.Name)):
				if err := s.API.UpdateCollection(ctx, vs.Collection, Describe(v.Name, s.saves(v.Name))); err != nil {
					s.fail(res, v, "", err)
				}
			}
		}
		if vs == nil {
			c, err := s.API.CreateCollection(ctx, v.Name, Describe(v.Name, s.saves(v.Name)))
			if err != nil {
				return res, err
			}
			vs = &VaultState{Collection: c.ID}
			st.Vaults[v.Name] = vs
		}
		if vs.Docs == nil {
			vs.Docs = map[string]*DocState{}
		}
		if vs.Files == nil {
			vs.Files = map[string]FileState{}
		}
		s.vault(ctx, v, vs, recent, force, res)
		res.Docs[v.Name] = len(vs.Docs)
		if err := s.save(st); err != nil {
			return res, err
		}
	}
	res.Held = heldPages(st)
	if force {
		s.tidy(st)
	}
	for name, vs := range st.Vaults {
		if want[name] {
			continue
		}
		if err := s.API.DeleteCollection(ctx, vs.Collection); err != nil && !outline.NotFound(err) {
			res.Errors = append(res.Errors, err.Error())
			continue
		}
		delete(st.Vaults, name)
		res.Deleted++
	}
	return res, s.save(st)
}

// links resolves a vault's links to its pages and uploads.
type links struct {
	ctx   context.Context
	s     *Syncer
	v     *vault.Vault
	vs    *VaultState
	docID string // the page being rendered: uploads attach to it
	res   *Result
}

func (l *links) DocURL(key string) (string, bool) {
	d := l.vs.Docs[key]
	if d == nil || d.URL == "" {
		return "", false
	}
	return d.URL, true
}

func (l *links) FileURL(rel string) (string, error) {
	data, err := os.ReadFile(filepath.Join(l.v.Root, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	h := hash(string(data))
	if f, ok := l.vs.Files[rel]; ok && f.Hash == h {
		return f.URL, nil
	}
	ct := mime.TypeByExtension(strings.ToLower(path.Ext(rel)))
	if ct == "" {
		ct = "application/octet-stream"
	}
	u, err := l.s.API.Upload(l.ctx, l.docID, path.Base(rel), ct, data)
	if err != nil {
		return "", fmt.Errorf("upload %s: %w", rel, err)
	}
	l.vs.Files[rel] = FileState{Hash: h, URL: u}
	l.res.Uploaded++
	return u, nil
}

func (s *Syncer) fail(res *Result, v *vault.Vault, key string, err error) {
	msg := fmt.Sprintf("%s/%s: %v", v.Name, key, err)
	res.Errors = append(res.Errors, msg)
	s.log().Error("sync", "vault", v.Name, "doc", key, "err", err)
}

func (s *Syncer) vault(ctx context.Context, v *vault.Vault, vs *VaultState, recent map[string]outline.Document, force bool, res *Result) {
	// Renames: a page whose source is gone but whose content now sits at a
	// new path keeps its page (and URL); only its place and title change.
	byHash := map[string][]string{}
	for key, d := range v.Docs {
		if _, known := vs.Docs[key]; !known && d.Hash != "" {
			byHash[d.Hash] = append(byHash[d.Hash], key)
		}
	}
	for old, ds := range vs.Docs {
		if _, still := v.Docs[old]; still || ds.SrcHash == "" {
			continue
		}
		for i, nk := range byHash[ds.SrcHash] {
			if strings.HasSuffix(nk, "/") != strings.HasSuffix(old, "/") {
				continue
			}
			vs.Docs[nk] = ds
			delete(vs.Docs, old)
			byHash[ds.SrcHash] = append(byHash[ds.SrcHash][:i], byHash[ds.SrcHash][i+1:]...)
			ds.TextHash = "" // the title changes with the name
			break
		}
	}

	wb := s.saves(v.Name)
	if wb {
		s.pull(ctx, v, vs, recent, res)
	}

	ordered := v.Ordered()
	// New pages, parents first, empty for now: the text is written below,
	// once every page has an address to link to.
	for _, d := range ordered {
		if _, ok := vs.Docs[d.Key]; ok {
			continue
		}
		parentID := ""
		if d.Parent != "" {
			p := vs.Docs[d.Parent]
			if p == nil {
				s.fail(res, v, d.Key, errors.New("parent page missing"))
				continue
			}
			parentID = p.ID
		}
		doc, err := s.API.CreateDoc(ctx, vs.Collection, parentID, d.Title, "")
		if err != nil {
			s.fail(res, v, d.Key, err)
			continue
		}
		vs.Docs[d.Key] = &DocState{ID: doc.ID, URL: doc.URL, Parent: d.Parent}
		res.Created++
	}

	// Moved pages (renamed folders, renamed notes in another folder).
	for _, d := range ordered {
		ds := vs.Docs[d.Key]
		if ds == nil || ds.Parent == d.Parent {
			continue
		}
		parentID := ""
		if d.Parent != "" {
			p := vs.Docs[d.Parent]
			if p == nil {
				continue
			}
			parentID = p.ID
		}
		if err := s.API.MoveDoc(ctx, ds.ID, vs.Collection, parentID); err != nil {
			s.gone(ctx, res, v, vs, d.Key, err)
			continue
		}
		ds.Parent = d.Parent
		res.Moved++
	}

	// Pages whose source is gone, deepest first.
	var gone []string
	for key := range vs.Docs {
		if _, ok := v.Docs[key]; ok || wb && keepsEdit(vs, key) {
			continue
		}
		gone = append(gone, key)
	}
	sort.Slice(gone, func(i, j int) bool {
		di, dj := strings.Count(strings.TrimSuffix(gone[i], "/"), "/"), strings.Count(strings.TrimSuffix(gone[j], "/"), "/")
		if di != dj {
			return di > dj
		}
		return gone[i] < gone[j]
	})
	for _, key := range gone {
		if err := s.API.DeleteDoc(ctx, vs.Docs[key].ID); err != nil && !outline.NotFound(err) {
			s.fail(res, v, key, err)
			continue
		}
		delete(vs.Docs, key)
		res.Deleted++
	}
	for rel := range vs.Files {
		if !v.Files[rel] {
			delete(vs.Files, rel)
		}
	}

	// Text: written when it differs from what was last sent (or always, forced).
	for _, d := range ordered {
		ds := vs.Docs[d.Key]
		if ds == nil {
			continue
		}
		l := &links{ctx: ctx, s: s, v: v, vs: vs, docID: ds.ID, res: res}
		text, errs := v.Render(d, l)
		for _, e := range errs {
			s.fail(res, v, d.Key, e)
		}
		th := hash(d.Title, text)
		if wb && (ds.wait || ds.Held != "") {
			continue // the page has an edit the vault does not
		}
		if !force && th == ds.TextHash && (!wb || !ds.Updated.IsZero()) {
			ds.SrcHash = d.Hash
			continue
		}
		var before *outline.Document
		if wb && ds.TextHash != "" {
			// Never write over an edit made since the pages were listed.
			now, err := s.API.DocInfo(ctx, ds.ID)
			if err != nil {
				s.gone(ctx, res, v, vs, d.Key, err)
				continue
			}
			if ds.Updated.IsZero() {
				if s.unsettled(now) {
					continue
				}
				before = &now
			} else if !now.UpdatedAt.Equal(ds.Updated) {
				if b, err := s.readBase(ds.ID); err != nil || b.Text != now.Text {
					continue // the next pass saves it first
				}
			}
		}
		doc, err := s.API.UpdateDoc(ctx, ds.ID, d.Title, text)
		if err != nil {
			s.gone(ctx, res, v, vs, d.Key, err)
			continue
		}
		if wb {
			if err := s.writeBase(ds.ID, base{Source: string(d.Raw), Text: doc.Text}); err != nil {
				s.fail(res, v, d.Key, err)
				continue
			}
			ds.Updated = doc.UpdatedAt
			if before != nil && th == ds.TextHash && before.Text != doc.Text {
				// The first pass with write-back on: the note did not change, so
				// what differs is an edit made before it was switched on.
				ds.TextHash, ds.SrcHash = "", d.Hash
				s.adopt(ctx, v, vs, d, *before, res)
				continue
			}
		} else {
			ds.Updated, ds.Held = time.Time{}, ""
		}
		if doc.URL != "" {
			ds.URL = doc.URL
		}
		ds.TextHash, ds.SrcHash = th, d.Hash
		res.Updated++
	}
}

// gone handles a failed write: a page deleted in Outline by hand is
// forgotten, so the next pass makes it again.
func (s *Syncer) gone(_ context.Context, res *Result, v *vault.Vault, vs *VaultState, key string, err error) {
	if outline.NotFound(err) {
		s.log().Warn("page gone from Outline, making it again next pass", "vault", v.Name, "doc", key)
		for k := range vs.Docs {
			if k == key || strings.HasPrefix(k, key) && strings.HasSuffix(key, "/") {
				delete(vs.Docs, k)
			}
		}
		return
	}
	s.fail(res, v, key, err)
}

// Since is a helper for the status page: how long ago t was, rounded.
func Since(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return time.Since(t).Round(time.Second).String() + " ago"
}
