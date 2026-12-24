package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/merge"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

// Write-back: an edit made to a page in Outline is put into its vault note
// (docs/WIKI.md). After each write the sync keeps the note and the text
// Outline made of it; what differs from that text later is the edit.

// ConflictFolder holds the Outline version of a page when the note changed in
// the same place. It is at the vault's top, never beside the note: vault-loop
// files a ticket for every note that appears in its ticket folders.
const ConflictFolder = "Outline conflicts"

// keepBackups is how long a note's version from before a write is kept.
const keepBackups = 30 * 24 * time.Hour

// Held is a page with an edit that is not in the vault.
type Held struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Vault  string `json:"vault"`
	Note   string `json:"note"`
	Reason string `json:"reason"`
}

// base is what the sync last knew a page and its note to be.
type base struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

var errChanged = errors.New("the note changed on disk meanwhile")

func (s *Syncer) saves(name string) bool { return s.WriteBack != nil && s.WriteBack(name) }

func (s *Syncer) dir(name string) string { return filepath.Join(filepath.Dir(s.StatePath), name) }

func (s *Syncer) basePath(id string) string { return filepath.Join(s.dir("base"), id+".json") }

func (s *Syncer) readBase(id string) (base, error) {
	var b base
	raw, err := os.ReadFile(s.basePath(id))
	if err != nil {
		return b, err
	}
	return b, json.Unmarshal(raw, &b)
}

func (s *Syncer) writeBase(id string, b base) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return replaceFile(s.basePath(id), s.basePath(id)+".tmp", raw, 0o600)
}

func replaceFile(p, tmp string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Syncer) unsettled(d outline.Document) bool {
	wait := s.Settle
	if wait == 0 {
		wait = time.Minute
	}
	return time.Since(d.UpdatedAt) < wait
}

// byID is every page whose edits are saved, by its id in Outline.
func (s *Syncer) byID(st *State) map[string]*DocState {
	out := map[string]*DocState{}
	for name, vs := range st.Vaults {
		if !s.saves(name) {
			continue
		}
		for _, ds := range vs.Docs {
			if !ds.Updated.IsZero() {
				out[ds.ID] = ds
			}
		}
	}
	return out
}

// recent lists the pages changed since the sync last knew them. It reads
// back until a whole answer holds none; a page it misses that way is still
// compared before it is ever written to.
func (s *Syncer) recent(ctx context.Context, st *State) (map[string]outline.Document, error) {
	known := s.byID(st)
	out := map[string]outline.Document{}
	for offset := 0; len(known) > 0; offset += outline.RecentPage {
		docs, err := s.API.RecentDocs(ctx, offset)
		if err != nil {
			return nil, err
		}
		found := false
		for _, d := range docs {
			if ds := known[d.ID]; ds != nil && !d.UpdatedAt.Equal(ds.Updated) {
				out[d.ID] = d
				found = true
			}
		}
		if !found || len(docs) < outline.RecentPage {
			break
		}
	}
	return out, nil
}

// Pending reports an edit in Outline that is ready to be saved.
func (s *Syncer) Pending(ctx context.Context) (bool, error) {
	st, _, err := s.load()
	if err != nil {
		return false, err
	}
	known := s.byID(st)
	if len(known) == 0 {
		return false, nil
	}
	docs, err := s.API.RecentDocs(ctx, 0)
	if err != nil {
		return false, err
	}
	for _, d := range docs {
		if ds := known[d.ID]; ds != nil && !d.UpdatedAt.Equal(ds.Updated) && !s.unsettled(d) {
			return true, nil
		}
	}
	return false, nil
}

// pull saves the edits made to v's pages into its notes.
func (s *Syncer) pull(ctx context.Context, v *vault.Vault, vs *VaultState, recent map[string]outline.Document, res *Result) {
	names := make([]string, 0, len(vs.Docs))
	for key, ds := range vs.Docs {
		if _, ok := recent[ds.ID]; ok {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	for _, key := range names {
		ds := vs.Docs[key]
		page := recent[ds.ID]
		b, err := s.readBase(ds.ID)
		if err != nil {
			s.hold(v, key, ds, page, errors.New("the sync's copy of the page is missing"))
			continue
		}
		if b.Text == page.Text { // moved, renamed, or the edit was undone
			ds.Updated, ds.Held = page.UpdatedAt, ""
			continue
		}
		if s.unsettled(page) {
			ds.wait = true
			continue
		}
		s.save1(ctx, v, vs, key, b, page, res)
	}
}

// hold leaves a page alone until it is edited again or its edit discarded.
func (s *Syncer) hold(v *vault.Vault, key string, ds *DocState, page outline.Document, why error) {
	ds.Updated, ds.Held = page.UpdatedAt, why.Error()
	s.log().Warn("Outline edit held", "vault", v.Name, "doc", key, "why", why)
}

// adopt saves an edit found when write-back was switched on. The page was
// just written over, so the edited text is put back, saved or not.
func (s *Syncer) adopt(ctx context.Context, v *vault.Vault, vs *VaultState, d *vault.Doc, page outline.Document, res *Result) {
	ds := vs.Docs[d.Key]
	b, err := s.readBase(ds.ID)
	if err != nil {
		s.fail(res, v, d.Key, err)
		return
	}
	s.save1(ctx, v, vs, d.Key, b, page, res)
	put, err := s.API.UpdateDoc(ctx, ds.ID, d.Title, page.Text)
	if err != nil {
		s.fail(res, v, d.Key, err)
		return
	}
	if ds.wait {
		return // not saved yet: the next pass sees it as a new edit
	}
	ds.Updated = put.UpdatedAt
	if ds.Held == "" {
		b, err := s.readBase(ds.ID)
		if err == nil {
			b.Text = put.Text
			err = s.writeBase(ds.ID, b)
		}
		if err != nil {
			s.fail(res, v, d.Key, err)
		}
	}
}

// save1 saves one page's edit: into the note, or as a conflict note when the
// note changed in the same place, or not at all (held).
func (s *Syncer) save1(ctx context.Context, v *vault.Vault, vs *VaultState, key string, b base, page outline.Document, res *Result) {
	ds := vs.Docs[key]
	d := v.Docs[key]
	switch {
	case d == nil:
		s.hold(v, key, ds, page, errors.New("the note was deleted in the vault"))
		return
	case d.Src == "":
		s.hold(v, key, ds, page, errors.New("this page is a folder without a note of its own"))
		return
	}
	render := func(src string) (vault.Mapped, error) {
		at := *d
		at.Raw = []byte(src)
		m, errs := v.RenderMapped(&at, &links{ctx: ctx, s: s, v: v, vs: vs, docID: ds.ID, res: res})
		return m, errors.Join(errs...)
	}
	was, err := render(b.Source)
	if err != nil {
		s.fail(res, v, key, err)
		ds.wait = true
		return
	}
	mine, err := merge.Apply(merge.Input{
		Source: b.Source, Out: was.Text, At: was.At, End: was.End,
		Base: b.Text, Edited: page.Text,
		Render: func(src string) string { m, _ := render(src); return m.Text },
		Link:   func(label, url string, inTable bool) (string, bool) { return wikiLink(v, vs, d, label, url, inTable) },
	})
	if err != nil {
		s.hold(v, key, ds, page, err)
		return
	}

	theirs := string(d.Raw)
	final, clean := mine, true
	if theirs != b.Source {
		final, clean = merge.Lines3(b.Source, mine, theirs)
	}
	if !clean {
		rel := path.Join(ConflictFolder, fmt.Sprintf("%s (Outline %s).md", d.Title, page.UpdatedAt.Local().Format("2006-01-02 150405")))
		if err := s.put(v, rel, []byte(mine)); err != nil {
			s.fail(res, v, key, err)
			ds.wait = true
			return
		}
		s.log().Warn("changed in Outline and in the vault: the vault's version stays", "vault", v.Name, "doc", key, "outline_version", rel)
		final = theirs
		res.Conflict++
	} else if final != theirs {
		if err := s.replaceNote(v, d, []byte(final)); err != nil {
			if !errors.Is(err, errChanged) {
				s.fail(res, v, key, err)
			}
			ds.wait = true
			return
		}
		s.log().Info("Outline edit saved to the vault", "vault", v.Name, "note", d.Src)
		res.Saved++
	}
	if err := s.writeBase(ds.ID, base{Source: final, Text: page.Text}); err != nil {
		s.fail(res, v, key, err)
		ds.wait = true
		return
	}
	ds.Updated, ds.Held, ds.TextHash, ds.SrcHash = page.UpdatedAt, "", "", d.Hash
	if final == mine {
		// The page already shows the note: writing it again would only disturb
		// whoever still has it open.
		if m, err := render(final); err == nil {
			ds.TextHash = hash(d.Title, m.Text)
		}
	}
}

// replaceNote writes a note's new text, if the file is still what was read,
// and keeps the old one.
func (s *Syncer) replaceNote(v *vault.Vault, d *vault.Doc, data []byte) error {
	p := filepath.Join(v.Root, filepath.FromSlash(d.Src))
	now, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if string(now) != string(d.Raw) {
		return errChanged
	}
	old := filepath.Join(s.dir("backup"), v.Name, filepath.FromSlash(d.Src)+"."+time.Now().Format("20060102-150405.000"))
	if err := replaceFile(old, old+".tmp", now, 0o600); err != nil {
		return err
	}
	if err := s.put(v, d.Src, data); err != nil {
		return err
	}
	d.Raw, d.Hash = data, vault.Sum(data)
	return nil
}

// put writes a file in a vault under the name Syncthing gives its own
// half-written files, then renames it, so nobody syncs half a note.
func (s *Syncer) put(v *vault.Vault, rel string, data []byte) error {
	p := filepath.Join(v.Root, filepath.FromSlash(rel))
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(p); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := replaceFile(p, filepath.Join(filepath.Dir(p), ".syncthing."+filepath.Base(p)+".tmp"), data, mode); err != nil {
		return err
	}
	if s.Wrote != nil {
		s.Wrote(v.Name, rel)
	}
	return nil
}

// wikiLink is a link to an Outline page as Obsidian writes it.
func wikiLink(v *vault.Vault, vs *VaultState, from *vault.Doc, label, url string, inTable bool) (string, bool) {
	id := merge.DocID(url)
	for key, ds := range vs.Docs {
		if id != ds.ID && id != merge.DocID(ds.URL) {
			continue
		}
		d := v.Docs[key]
		if d == nil || d.Src == "" {
			return "", false
		}
		target := strings.TrimSuffix(d.Src, path.Ext(d.Src))
		if k, ok := v.NoteKey(from, path.Base(target)); ok && k == key {
			target = path.Base(target)
		}
		switch {
		case label == target:
			return "[[" + target + "]]", true
		case inTable:
			return "[[" + target + `\|` + label + "]]", true
		}
		return "[[" + target + "|" + label + "]]", true
	}
	return "", false
}

// keepsEdit reports that key, or a page under it, has an edit the vault does
// not have: deleting it would lose the edit.
func keepsEdit(vs *VaultState, key string) bool {
	for k, ds := range vs.Docs {
		if (ds.wait || ds.Held != "") && (k == key || strings.HasSuffix(key, "/") && strings.HasPrefix(k, key)) {
			return true
		}
	}
	return false
}

func heldPages(st *State) []Held {
	var out []Held
	for name, vs := range st.Vaults {
		for key, ds := range vs.Docs {
			if ds.Held != "" {
				out = append(out, Held{ID: ds.ID, URL: ds.URL, Vault: name, Note: key, Reason: ds.Held})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Vault+"/"+out[i].Note < out[j].Vault+"/"+out[j].Note })
	return out
}

// Discard gives up a held edit: the next pass writes the note's text again.
func (s *Syncer) Discard(ctx context.Context, id string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, _, err := s.load()
	if err != nil {
		return err
	}
	for _, vs := range st.Vaults {
		for _, ds := range vs.Docs {
			if ds.ID != id || ds.Held == "" {
				continue
			}
			page, err := s.API.DocInfo(ctx, id)
			if err != nil && !outline.NotFound(err) {
				return err
			}
			b, _ := s.readBase(id)
			b.Text = page.Text
			if err := s.writeBase(id, b); err != nil {
				return err
			}
			ds.Held, ds.TextHash = "", "discarded"
			if !page.UpdatedAt.IsZero() {
				ds.Updated = page.UpdatedAt
			}
			return s.save(st)
		}
	}
	return errors.New("no such held page")
}

// tidy removes what is no longer needed: copies of pages that are gone, and
// old notes past their time.
func (s *Syncer) tidy(st *State) {
	live := map[string]bool{}
	for _, vs := range st.Vaults {
		for _, ds := range vs.Docs {
			live[ds.ID+".json"] = true
		}
	}
	files, _ := os.ReadDir(s.dir("base"))
	for _, f := range files {
		if !live[f.Name()] {
			_ = os.Remove(filepath.Join(s.dir("base"), f.Name()))
		}
	}
	_ = filepath.WalkDir(s.dir("backup"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > keepBackups {
			_ = os.Remove(p)
		}
		return nil
	})
}
