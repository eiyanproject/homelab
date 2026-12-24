// Package vault reads the vaults Syncthing received (one folder per vault
// under the root) and turns each into the pages Outline should have.
package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ErrBusy means Syncthing is still writing somewhere under the root.
var ErrBusy = errors.New("syncthing is still writing")

// Doc is one Outline page: a note, or a folder (key ends in "/"). A folder's
// page text is its folder note (X/X.md) when it has one.
type Doc struct {
	Key    string // "a/b/Note.md" or "a/b/"
	Title  string
	Parent string // key of the parent folder, "" for the collection root
	Src    string // vault-relative .md file, "" for a folder without a note
	Raw    []byte
	Hash   string // of Raw, "" when there is no source
}

// Folder reports whether the doc is a folder page.
func (d *Doc) Folder() bool { return strings.HasSuffix(d.Key, "/") }

// Depth is how deep the doc sits (0 = top of the collection).
func (d *Doc) Depth() int { return strings.Count(strings.TrimSuffix(d.Key, "/"), "/") }

// Vault is one received vault.
type Vault struct {
	Name  string
	Root  string
	Docs  map[string]*Doc
	Files map[string]bool // every non-note file, vault-relative
	// note path without ".md" -> doc key (a folder note maps to its folder)
	notes map[string]string
}

// Ordered returns the docs parent-first, then by key.
func (v *Vault) Ordered() []*Doc {
	out := make([]*Doc, 0, len(v.Docs))
	for _, d := range v.Docs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].Depth(), out[j].Depth(); a != b {
			return a < b
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// skipName is what never becomes a page: hidden and tool folders, Syncthing's
// own files.
func skipName(name string) bool {
	return strings.HasPrefix(name, ".") || name == "_tools" || strings.HasPrefix(name, "~")
}

// busyName is a file Syncthing is still writing.
func busyName(name string) bool {
	return strings.HasPrefix(name, ".syncthing.") && strings.HasSuffix(name, ".tmp")
}

// Scan reads every vault under root. ErrBusy if Syncthing is mid-write.
func Scan(root string) ([]*Vault, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []*Vault
	for _, e := range entries {
		if !e.IsDir() || skipName(e.Name()) {
			continue
		}
		v, err := scanVault(e.Name(), filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func scanVault(name, root string) (*Vault, error) {
	v := &Vault{Name: name, Root: root, Docs: map[string]*Doc{}, Files: map[string]bool{}, notes: map[string]string{}}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if busyName(d.Name()) {
			return ErrBusy
		}
		if p == root {
			return nil
		}
		if skipName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			key := rel + "/"
			v.Docs[key] = &Doc{Key: key, Title: d.Name(), Parent: parentKey(rel)}
			return nil
		}
		if !strings.EqualFold(path.Ext(rel), ".md") {
			v.Files[rel] = true
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		title := strings.TrimSuffix(d.Name(), path.Ext(d.Name()))
		v.Docs[rel] = &Doc{Key: rel, Title: title, Parent: parentKey(rel), Src: rel, Raw: raw, Hash: Sum(raw)}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrBusy) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("vault %s: %w", name, err)
	}
	// A folder note (X/X.md) becomes folder X's page.
	for key, d := range v.Docs {
		if d.Folder() || d.Parent == "" {
			continue
		}
		folder := v.Docs[d.Parent]
		if folder != nil && folder.Src == "" && strings.EqualFold(folder.Title, d.Title) {
			folder.Src, folder.Raw, folder.Hash = d.Src, d.Raw, d.Hash
			delete(v.Docs, key)
		}
	}
	// A folder with no note anywhere under it (pictures only) gets no page.
	used := map[string]bool{}
	for _, d := range v.Docs {
		if d.Src == "" {
			continue
		}
		for p := d.Key; p != ""; p = v.Docs[p].Parent {
			used[p] = true
			if v.Docs[p] == nil || v.Docs[p].Parent == "" {
				break
			}
		}
	}
	for key, d := range v.Docs {
		if d.Folder() && !used[key] {
			delete(v.Docs, key)
		}
	}
	for key, d := range v.Docs {
		if d.Src != "" {
			v.notes[strings.TrimSuffix(d.Src, path.Ext(d.Src))] = key
		}
	}
	return v, nil
}

// parentKey is the folder key holding rel, "" at the vault's top.
func parentKey(rel string) string {
	dir := path.Dir(rel)
	if dir == "." {
		return ""
	}
	return dir + "/"
}

// Fingerprint sums every file's path, size and time under root, so a change
// anywhere changes it. busy is true while Syncthing is writing.
func Fingerprint(root string) (fp string, busy bool, err error) {
	h := sha256.New()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if busyName(d.Name()) {
			busy = true
			return nil
		}
		if d.IsDir() {
			if p != root && skipName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone since the listing: the next scan sees it
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), busy, err
}

// ForTest writes files (path -> text) as a vault under root and scans it.
func ForTest(root, name string, files map[string]string) *Vault {
	for rel, body := range files {
		p := filepath.Join(root, name, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			panic(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			panic(err)
		}
	}
	v, err := scanVault(name, filepath.Join(root, name))
	if err != nil {
		panic(err)
	}
	return v
}

// Sum is a note's Hash.
func Sum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
