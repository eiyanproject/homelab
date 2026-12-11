package sync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline/fake"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	root string
	o    *fake.Outline
	s    *Syncer
}

func setup(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	o := fake.New("k")
	t.Cleanup(o.Close)
	s := &Syncer{Root: root, StatePath: filepath.Join(t.TempDir(), "state.json"),
		API: &outline.Client{Base: o.URL, Key: "k"}}
	return &env{root: root, o: o, s: s}
}

func (e *env) pass(t *testing.T, force bool) *Result {
	t.Helper()
	res, err := e.s.Pass(context.Background(), force)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) > 0 {
		t.Fatalf("errors: %v", res.Errors)
	}
	return res
}

func TestFirstPassMakesCollectionsAndPages(t *testing.T) {
	e := setup(t)
	write(t, e.root, "Home/Index.md", "---\ntags: [a]\n---\n# Index\nSee [[Tools/Hammer]] and [[Nope]].\n")
	write(t, e.root, "Home/Tools/Tools.md", "All the tools.")
	write(t, e.root, "Home/Tools/Hammer.md", "Hits nails. ![[pic.png]]")
	write(t, e.root, "Home/Tools/pic.png", "PNG")
	write(t, e.root, "Home/.obsidian/app.json", "{}")
	write(t, e.root, "Other/Note.md", "x")
	res := e.pass(t, false)
	if res.Vaults != 2 || len(e.o.Collections) != 2 {
		t.Fatalf("collections: %+v", e.o.Collections)
	}
	// Index, Tools (folder with its folder note), Hammer, Note
	if len(e.o.Docs) != 4 {
		t.Fatalf("docs: %d", len(e.o.Docs))
	}
	idx := e.o.DocByTitle("Index")
	hammer := e.o.DocByTitle("Hammer")
	tools := e.o.DocByTitle("Tools")
	if idx == nil || hammer == nil || tools == nil {
		t.Fatal("missing pages")
	}
	if strings.Contains(idx.Text, "tags:") {
		t.Error("frontmatter kept")
	}
	if !strings.Contains(idx.Text, "[Tools/Hammer](/doc/x-"+hammer.ID+")") {
		t.Errorf("link not resolved: %q", idx.Text)
	}
	if !strings.Contains(idx.Text, "and Nope.") {
		t.Errorf("unresolved link should be plain text: %q", idx.Text)
	}
	if tools.Text != "All the tools." || hammer.Parent != tools.ID {
		t.Errorf("folder note: %+v hammer parent %s", tools, hammer.Parent)
	}
	if !strings.Contains(hammer.Text, "![pic.png](/api/attachments.redirect?id=") || len(e.o.Files) != 1 {
		t.Errorf("image: %q files %d", hammer.Text, len(e.o.Files))
	}
	for _, c := range e.o.Collections {
		if !strings.Contains(c.Description, Marker) {
			t.Error("collection without the marker")
		}
	}
}

func TestSecondPassWritesNothing(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "[[b]]")
	write(t, e.root, "V/b.md", "![[p.png]]")
	write(t, e.root, "V/p.png", "x")
	e.pass(t, false)
	before := len(e.o.Calls)
	res := e.pass(t, false)
	if res.Created+res.Updated+res.Moved+res.Deleted+res.Uploaded != 0 {
		t.Fatalf("second pass wrote: %+v", res)
	}
	for _, c := range e.o.Calls[before:] {
		if c != "collections.list" {
			t.Errorf("unexpected call %s", c)
		}
	}
	if res := e.pass(t, true); res.Updated != 2 {
		t.Errorf("forced pass should rewrite both: %+v", res)
	}
}

func TestRenameKeepsThePage(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/Old name.md", "same body")
	write(t, e.root, "V/Folder/keep.md", "k")
	e.pass(t, false)
	id := e.o.DocByTitle("Old name").ID
	if err := os.MkdirAll(filepath.Join(e.root, "V", "Folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(e.root, "V", "Old name.md"), filepath.Join(e.root, "V", "Folder", "New name.md")); err != nil {
		t.Fatal(err)
	}
	res := e.pass(t, false)
	d := e.o.DocByTitle("New name")
	if d == nil || d.ID != id {
		t.Fatalf("renamed note got a new page: %+v (old id %s)", d, id)
	}
	if d.Parent != e.o.DocByTitle("Folder").ID || res.Moved != 1 || res.Created != 0 {
		t.Errorf("not moved under Folder: %+v %+v", d, res)
	}
}

func TestDeletedNoteAndVault(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a")
	write(t, e.root, "V/sub/b.md", "b")
	write(t, e.root, "W/c.md", "c")
	e.pass(t, false)
	if err := os.RemoveAll(filepath.Join(e.root, "V", "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(e.root, "W")); err != nil {
		t.Fatal(err)
	}
	res := e.pass(t, false)
	if len(e.o.Docs) != 1 || len(e.o.Collections) != 1 {
		t.Fatalf("left: docs %d colls %d (%+v)", len(e.o.Docs), len(e.o.Collections), res)
	}
}

func TestLostStateRebuildsOnlyOurCollections(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a")
	e.pass(t, false)
	mine, _ := e.s.API.CreateCollection(context.Background(), "Owner's own", "made by hand")
	if err := os.Remove(e.s.StatePath); err != nil {
		t.Fatal(err)
	}
	res := e.pass(t, false)
	if !res.Rebuilt {
		t.Error("not marked rebuilt")
	}
	if e.o.Collections[mine.ID] == nil {
		t.Error("deleted a collection the sync did not make")
	}
	if len(e.o.Collections) != 2 || len(e.o.Docs) != 1 {
		t.Errorf("colls %d docs %d", len(e.o.Collections), len(e.o.Docs))
	}
}

func TestPageDeletedInOutlineComesBack(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a")
	e.pass(t, false)
	for id := range e.o.Docs {
		delete(e.o.Docs, id)
	}
	write(t, e.root, "V/a.md", "a changed")
	e.pass(t, false) // update hits 404: forgotten
	e.pass(t, false) // made again
	if d := e.o.DocByTitle("a"); d == nil || d.Text != "a changed" {
		t.Fatalf("page not made again: %+v", d)
	}
}

func TestCollectionDeletedInOutlineComesBack(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a")
	e.pass(t, false)
	for id := range e.o.Collections {
		delete(e.o.Collections, id)
	}
	e.pass(t, false)
	if len(e.o.Collections) != 1 || e.o.DocByTitle("a") == nil {
		t.Fatal("collection not made again")
	}
}

func TestBusyWaits(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/.syncthing.a.md.tmp", "half")
	if _, err := e.s.Pass(context.Background(), false); err != vault.ErrBusy {
		t.Fatalf("want ErrBusy, got %v", err)
	}
}

func TestFailedPageIsReportedAndOthersGoOn(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a")
	e.o.FailOn = "documents.update"
	res, err := e.s.Pass(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 {
		t.Fatalf("errors: %v", res.Errors)
	}
	e.o.FailOn = ""
	if res := e.pass(t, false); res.Updated != 1 {
		t.Errorf("retry: %+v", res)
	}
}
