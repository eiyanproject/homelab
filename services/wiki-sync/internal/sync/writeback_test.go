package sync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func wb(t *testing.T) *env {
	t.Helper()
	e := setup(t)
	e.s.WriteBack = func(string) bool { return true }
	e.s.Settle = time.Nanosecond
	return e
}

func (e *env) note(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (e *env) pending(t *testing.T) bool {
	t.Helper()
	p, err := e.s.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const src = "---\nk: v\n---\nfirst line\n\nsee [[b]] %% mine %%\n\nlast line\n"

func edited(e *env, old, repl string) {
	d := e.o.DocByTitle("a")
	e.o.Edit("a", strings.Replace(d.Text, old, repl, 1))
}

func TestEditIsSavedToTheNote(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/a.md", src)
	write(t, e.root, "V/b.md", "b")
	var wrote []string
	e.s.Wrote = func(v, rel string) { wrote = append(wrote, v+"/"+rel) }
	e.pass(t, false)
	if e.pending(t) {
		t.Error("pending with no edit")
	}
	edited(e, "last", "final")
	if !e.pending(t) {
		t.Error("edit not pending")
	}
	updates := e.o.Count("documents.update")
	if res := e.pass(t, false); res.Saved != 1 || res.Updated != 0 {
		t.Errorf("%+v", res)
	}
	want := strings.Replace(src, "last", "final", 1)
	if got := e.note(t, "V/a.md"); got != want {
		t.Errorf("note %q", got)
	}
	if e.o.Count("documents.update") != updates {
		t.Error("the page was written again under the reader")
	}
	if len(wrote) != 1 || wrote[0] != "V/a.md" {
		t.Errorf("wrote %v", wrote)
	}
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(e.s.StatePath), "backup", "V", "a.md.*"))
	if len(old) != 1 {
		t.Fatalf("backups %v", old)
	}
	if b, _ := os.ReadFile(old[0]); string(b) != src {
		t.Errorf("backup %q", b)
	}
	// Settled: nothing more to do, and the nightly rewrite keeps the edit.
	if e.pending(t) {
		t.Error("still pending")
	}
	e.pass(t, true)
	if !strings.Contains(e.o.DocByTitle("a").Text, "final line") || e.note(t, "V/a.md") != want {
		t.Error("the forced pass lost the edit")
	}
	// A second edit on top of the first.
	edited(e, "first", "1st")
	e.pass(t, false)
	if got := e.note(t, "V/a.md"); got != strings.Replace(want, "first", "1st", 1) {
		t.Errorf("second edit: %q", got)
	}
}

func TestFreshEditWaits(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/a.md", src)
	e.pass(t, false)
	e.s.Settle = time.Hour
	edited(e, "last", "final")
	if e.pending(t) {
		t.Error("pending while still typing")
	}
	write(t, e.root, "V/a.md", strings.Replace(src, "first", "1st", 1))
	e.pass(t, true) // even forced
	if !strings.Contains(e.o.DocByTitle("a").Text, "final") {
		t.Fatal("overwrote a page being edited")
	}
	e.s.Settle = time.Nanosecond
	e.pass(t, false)
	if got := e.note(t, "V/a.md"); !strings.Contains(got, "final line") || !strings.Contains(got, "1st line") {
		t.Errorf("merged note %q", got)
	}
}

func TestBothChanged(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/a.md", src)
	write(t, e.root, "V/b.md", "b")
	e.pass(t, false)
	edited(e, "last", "final")
	write(t, e.root, "V/a.md", strings.Replace(src, "first", "1st", 1))
	if res := e.pass(t, false); res.Saved != 1 || res.Conflict != 0 {
		t.Errorf("%+v", res)
	}
	merged := strings.NewReplacer("first", "1st", "last", "final").Replace(src)
	if got := e.note(t, "V/a.md"); got != merged {
		t.Errorf("merged %q", got)
	}
	if d := e.o.DocByTitle("a"); !strings.Contains(d.Text, "1st") || !strings.Contains(d.Text, "final") {
		t.Errorf("page %q", d.Text)
	}

	edited(e, "final", "outline's")
	theirs := strings.Replace(merged, "final", "obsidian's", 1)
	write(t, e.root, "V/a.md", theirs)
	if res := e.pass(t, false); res.Conflict != 1 || res.Saved != 0 {
		t.Errorf("%+v", res)
	}
	if e.note(t, "V/a.md") != theirs || !strings.Contains(e.o.DocByTitle("a").Text, "obsidian's") {
		t.Error("the vault's version should stay, in both")
	}
	c, _ := filepath.Glob(filepath.Join(e.root, "V", ConflictFolder, "a (Outline *).md"))
	if len(c) != 1 {
		t.Fatalf("conflict notes %v", c)
	}
	if b, _ := os.ReadFile(c[0]); string(b) != strings.Replace(merged, "final", "outline's", 1) {
		t.Errorf("conflict note %q", b)
	}
	e.pass(t, false)
	if e.pending(t) {
		t.Error("still pending")
	}
}

func TestHeldAndDiscarded(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/a.md", "text\n")
	e.pass(t, false)
	e.o.Edit("a", "text ![x](/api/attachments.redirect?id=zz)")
	res := e.pass(t, false)
	if len(res.Held) != 1 || !strings.Contains(res.Held[0].Reason, "picture") || e.note(t, "V/a.md") != "text\n" {
		t.Fatalf("%+v", res)
	}
	write(t, e.root, "V/a.md", "changed\n")
	e.pass(t, true)
	if !strings.Contains(e.o.DocByTitle("a").Text, "zz") {
		t.Fatal("a held page was overwritten")
	}
	if err := e.s.Discard(context.Background(), "nope"); err == nil {
		t.Error("discarded nothing")
	}
	if err := e.s.Discard(context.Background(), res.Held[0].ID); err != nil {
		t.Fatal(err)
	}
	if res := e.pass(t, false); len(res.Held) != 0 || e.o.DocByTitle("a").Text != "changed" {
		t.Errorf("%+v %q", res, e.o.DocByTitle("a").Text)
	}
}

func TestDeletedNoteWithAnEditIsKept(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/f/a.md", "text\n")
	write(t, e.root, "V/b.md", "b\n")
	e.pass(t, false)
	e.o.Edit("a", "text more")
	if err := os.RemoveAll(filepath.Join(e.root, "V", "f")); err != nil {
		t.Fatal(err)
	}
	res := e.pass(t, false)
	if e.o.DocByTitle("a") == nil || len(res.Held) != 1 {
		t.Fatalf("the edit went with the note: %+v", res)
	}
	if err := e.s.Discard(context.Background(), res.Held[0].ID); err != nil {
		t.Fatal(err)
	}
	e.pass(t, false)
	if e.o.DocByTitle("a") != nil || e.o.DocByTitle("f") != nil {
		t.Error("not deleted after the discard")
	}
}

func TestFolderPageWithoutNote(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/f/a.md", "x")
	e.pass(t, false)
	e.o.Edit("f", "hello")
	if res := e.pass(t, false); len(res.Held) != 1 {
		t.Errorf("%+v", res)
	}
}

func TestSwitchedOnLater(t *testing.T) {
	e := wb(t)
	on := false
	e.s.WriteBack = func(string) bool { return on }
	write(t, e.root, "V/a.md", src)
	write(t, e.root, "V/b.md", "plain\n")
	write(t, e.root, "V/c.md", "c\n")
	e.pass(t, false)
	if len(e.o.Collections) != 1 {
		t.Fatal()
	}
	edited(e, "last", "final") // before the switch
	e.o.Edit("c", "c ![x](/api/attachments.redirect?id=zz)")
	on = true
	if res := e.pass(t, false); res.Saved != 1 || len(res.Held) != 1 {
		t.Errorf("%+v", res)
	}
	if got := e.note(t, "V/a.md"); got != strings.Replace(src, "last", "final", 1) {
		t.Errorf("note %q", got)
	}
	e.pass(t, false)
	if !strings.Contains(e.o.DocByTitle("a").Text, "final") || !strings.Contains(e.o.DocByTitle("c").Text, "zz") {
		t.Error("an edit from before the switch was lost")
	}
	for _, c := range e.o.Collections {
		if !strings.Contains(c.Description, "are saved to the vault") {
			t.Errorf("description %q", c.Description)
		}
	}
	before := e.o.Count("documents.update")
	e.pass(t, false)
	if e.o.Count("documents.update") != before {
		t.Error("keeps writing")
	}
}

func TestEditBetweenListAndWrite(t *testing.T) {
	e := wb(t)
	write(t, e.root, "V/a.md", src)
	e.pass(t, false)
	st, _, _ := e.s.load()
	// The page is edited, but the listing did not show it (more than a page
	// of newer ones): the write must notice by itself.
	edited(e, "last", "final")
	write(t, e.root, "V/a.md", src+"more\n")
	d := e.o.DocByTitle("a")
	for range 100 {
		if _, err := e.s.API.CreateDoc(context.Background(), st.Vaults["V"].Collection, "", "other", ""); err != nil {
			t.Fatal(err)
		}
	}
	e.pass(t, false)
	if !strings.Contains(d.Text, "final") {
		t.Fatal("overwritten")
	}
}

func TestOffKeepsTheOldWay(t *testing.T) {
	e := setup(t)
	write(t, e.root, "V/a.md", "a\n")
	e.pass(t, false)
	e.o.Edit("a", "b")
	e.pass(t, true)
	if e.note(t, "V/a.md") != "a\n" || e.o.DocByTitle("a").Text != "a" || e.pending(t) {
		t.Error("write-back ran while off")
	}
}
