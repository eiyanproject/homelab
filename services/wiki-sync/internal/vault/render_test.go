package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeLinks struct{ fail bool }

func (fakeLinks) DocURL(key string) (string, bool) { return "/doc/" + key, true }
func (f fakeLinks) FileURL(rel string) (string, error) {
	if f.fail {
		return "", errors.New("upload failed")
	}
	return "/file/" + rel, nil
}

func vaultWith(t *testing.T, files map[string]string) *Vault {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, "V", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := Scan(root)
	if err != nil || len(vs) != 1 {
		t.Fatalf("scan: %v %d", err, len(vs))
	}
	return vs[0]
}

func render(t *testing.T, v *Vault, key string, l Links) string {
	t.Helper()
	d := v.Docs[key]
	if d == nil {
		t.Fatalf("no doc %s in %v", key, v.Docs)
	}
	out, _ := v.Render(d, l)
	return out
}

func TestRenderLinks(t *testing.T) {
	v := vaultWith(t, map[string]string{
		"a.md":             "[[b|Bee]] [[sub/b]] [[b#Part]] [[#Local]] [[missing]] [x](sub/b.md) [y](https://e.com) [z](b%20c.md)",
		"b c.md":           "space",
		"sub/b.md":         "deep",
		"img/p.png":        "png",
		"img/doc.pdf":      "pdf",
		"x.md":             "![[p.png|300]] ![[doc.pdf]] ![alt](img/p.png) ![[gone.png]]",
		"code.md":          "```\n[[b]]\n```\n`[[b]]` [[b]]\n%%hidden\nlines%% shown",
		"unclosed.md":      "a ` [[b]]",
		"wrap.md":          "see [[b|the\nbee]] here",
		"span.md":          "a `code\nstill code [[b]]` [[b]]\n\nnew ` para [[b]]",
		"Folder/Folder.md": "folder page",
		"to-folder.md":     "[[Folder]]",
	})
	got := render(t, v, "a.md", fakeLinks{})
	for _, want := range []string{"[Bee](/doc/sub/b.md)", "[sub/b](/doc/sub/b.md)", "[b](/doc/sub/b.md)", "Local", " missing ", "[x](/doc/sub/b.md)", "[y](https://e.com)", "[z](/doc/b c.md)"} {
		if !strings.Contains(got, want) {
			t.Errorf("a.md: missing %q in %q", want, got)
		}
	}
	got = render(t, v, "x.md", fakeLinks{})
	for _, want := range []string{"![p.png](/file/img/p.png)", "[doc.pdf](/file/img/doc.pdf)", "![alt](/file/img/p.png)", "gone.png"} {
		if !strings.Contains(got, want) {
			t.Errorf("x.md: missing %q in %q", want, got)
		}
	}
	got = render(t, v, "code.md", fakeLinks{})
	if !strings.Contains(got, "```\n[[b]]\n```") || !strings.Contains(got, "`[[b]]` [b](") || strings.Contains(got, "hidden") || !strings.Contains(got, "shown") {
		t.Errorf("code.md: %q", got)
	}
	if got := render(t, v, "unclosed.md", fakeLinks{}); got != "a ` [b](/doc/sub/b.md)" {
		t.Errorf("unclosed: %q", got)
	}
	if got := render(t, v, "wrap.md", fakeLinks{}); got != "see [the\nbee](/doc/sub/b.md) here" && got != "see [the bee](/doc/sub/b.md) here" {
		t.Errorf("wrapped link: %q", got)
	}
	if got := render(t, v, "span.md", fakeLinks{}); got != "a `code\nstill code [[b]]` [b](/doc/sub/b.md)\n\nnew ` para [b](/doc/sub/b.md)" {
		t.Errorf("multi-line code span: %q", got)
	}
	if got := render(t, v, "to-folder.md", fakeLinks{}); got != "[Folder](/doc/Folder/)" {
		t.Errorf("folder link: %q", got)
	}
	if _, errs := v.Render(v.Docs["x.md"], fakeLinks{fail: true}); len(errs) != 3 {
		t.Errorf("upload errors: %v", errs)
	}
}

func TestTitleHeadingAndEmptyFolders(t *testing.T) {
	v := vaultWith(t, map[string]string{"Note.md": "---\na: 1\n---\n# note\n\nbody", "Other.md": "# Different\nx", "pics/p.png": "png", "deep/er/n.md": "n"})
	if got := render(t, v, "Note.md", fakeLinks{}); got != "body" {
		t.Errorf("title heading kept: %q", got)
	}
	if got := render(t, v, "Other.md", fakeLinks{}); got != "# Different\nx" {
		t.Errorf("other heading dropped: %q", got)
	}
	if _, ok := v.Docs["pics/"]; ok {
		t.Error("a folder with only pictures got a page")
	}
	if _, ok := v.Docs["deep/"]; !ok {
		t.Error("a folder whose notes are deeper lost its page")
	}
}

func TestScanSkipsAndBusy(t *testing.T) {
	v := vaultWith(t, map[string]string{"a.md": "a", ".obsidian/x.md": "x", "_tools/y.md": "y", "~tmp.md": "t"})
	if len(v.Docs) != 1 {
		t.Errorf("docs: %v", v.Docs)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "V"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "V", ".syncthing.a.md.tmp"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(root); !errors.Is(err, ErrBusy) {
		t.Errorf("want ErrBusy, got %v", err)
	}
	fp1, busy, err := Fingerprint(root)
	if err != nil || !busy {
		t.Errorf("fingerprint busy=%v err=%v", busy, err)
	}
	if err := os.WriteFile(filepath.Join(root, "V", "n.md"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fp2, _, _ := Fingerprint(root); fp2 == fp1 {
		t.Error("fingerprint did not change")
	}
}

func TestOrderedParentsFirst(t *testing.T) {
	v := vaultWith(t, map[string]string{"z.md": "", "a/b/c.md": "", "a/x.md": ""})
	var keys []string
	for _, d := range v.Ordered() {
		keys = append(keys, d.Key)
	}
	if strings.Join(keys, ",") != "a/,z.md,a/b/,a/x.md,a/b/c.md" {
		t.Errorf("order: %v", keys)
	}
}
