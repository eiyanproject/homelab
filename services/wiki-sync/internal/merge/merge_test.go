package merge_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/merge"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

type links struct{}

func (links) DocURL(key string) (string, bool) {
	return map[string]string{"Hammer.md": "/doc/hammer-AAAAAAAAAA", "Tools/Saw.md": "/doc/saw-BBBBBBBBBB"}[key], true
}
func (links) FileURL(string) (string, error) { return "/api/attachments.redirect?id=1", nil }

func apply(t *testing.T, src, base, edited string) (string, error) {
	t.Helper()
	root := t.TempDir()
	v := vault.ForTest(root, "V", map[string]string{"Hammer.md": "h", "Tools/Saw.md": "s", "pic.png": "p"})
	render := func(s string) vault.Mapped {
		m, _ := v.RenderMapped(&vault.Doc{Key: "N.md", Title: "N", Src: "N.md", Raw: []byte(s)}, links{})
		return m
	}
	m := render(src)
	return merge.Apply(merge.Input{Source: src, Out: m.Text, At: m.At, End: m.End, Base: base, Edited: edited,
		Render: func(s string) string { return render(s).Text },
		Link: func(label, url string, table bool) (string, bool) {
			if merge.DocID(url) != "BBBBBBBBBB" {
				return "", false
			}
			bar := "|"
			if table {
				bar = `\|`
			}
			return "[[Tools/Saw" + bar + label + "]]", true
		}})
}

func TestApply(t *testing.T) {
	for _, c := range []struct{ name, src, base, edited, want string }{
		{"one word", "---\ntags: [a]\n---\n# N\n\nThe old word.\n", "The old word.", "The new word.", "---\ntags: [a]\n---\n# N\n\nThe new word.\n"},
		{"nothing", "a_b *c*\n", "a_b *c*", "a_b *c*", "a_b *c*\n"},
		{"a comment in the edited line", "one %% keep me %% two three\n", "one  two three", "one  2 three", "one %% keep me %% 2 three\n"},
		{"a comment inside what went", "one two %% keep %% three four\n", "one two  three four", "one four", "one %% keep %% four\n"},
		{"list markers", "Intro\n- a\n- b\n", "Intro\n\n* a\n* b", "Intro\n\n* a\n* new\n* b", "Intro\n- a\n- new\n- b\n"},
		{"item at the end", "- a\n- b\n", "* a\n* b", "* a\n* b\n* c", "- a\n- b\n- c\n"},
		{"item at the start", "- a\n- b\n", "* a\n* b", "* c\n* a\n* b", "- c\n- a\n- b\n"},
		{"item gone", "- a\n- b\n- c\n", "* a\n* b\n* c", "* a\n* c", "- a\n- c\n"},
		{"last item gone", "- a\n- b\n", "* a\n* b", "* a", "- a\n"},
		{"wiki link kept", "See [[Hammer]] and [[Tools/Saw|the saw]] now\n", "See [Hammer](/doc/hammer-AAAAAAAAAA) and [the saw](/doc/saw-BBBBBBBBBB) now",
			"See [Hammer](/doc/hammer-AAAAAAAAAA) or [the saw](/doc/saw-BBBBBBBBBB) later", "See [[Hammer]] or [[Tools/Saw|the saw]] later\n"},
		{"relabelled link", "[[Tools/Saw]]\n", "[Tools/Saw](/doc/saw-BBBBBBBBBB)", "[cutter](/doc/saw-BBBBBBBBBB)", "[[Tools/Saw|cutter]]\n"},
		{"new link", "Use it\n", "Use it", "Use [Saw](https://w.example/doc/saw-BBBBBBBBBB) it", "Use [[Tools/Saw|Saw]] it\n"},
		{"unresolved link untouched", "go [[Some Far Note]] end\n", "go Some Far Note end", "go Some Far Note finish", "go [[Some Far Note]] finish\n"},
		{"table cell", "| A | B |\n|---|---|\n| x | y |\n| z | w |\n", "| A   | B   |\n|-----|-----|\n| x   | y   |\n| z   | w   |",
			"| A   | B                |\n|-----|------------------|\n| x   | much longer cell |\n| z   | w                |", "| A | B |\n|---|---|\n| x | much longer cell |\n| z | w |\n"},
		{"new link in a table", "| A |\n|---|\n| x |\n", "| A   |\n|-----|\n| x   |", "| A   |\n|-----|\n| [Saw](/doc/saw-BBBBBBBBBB) |", "| A |\n|---|\n| [[Tools/Saw\\|Saw]] |\n"},
		{"soft wrapped", "long line\nwrapped here ~1 GB\n", `long line wrapped here \~1 GB`, `long line wrapped there \~1 GB`, "long line\nwrapped there ~1 GB\n"},
		{"CRLF", "a\r\n\r\nb\r\n", "a\n\nb", "a\n\nnew\n\nb", "a\r\n\r\nnew\r\n\r\nb\r\n"},
		{"new paragraph at the end", "a\n", "a", "a\n\nb", "a\n\nb\n"},
		{"text into an empty note", "---\nk: v\n---\n", "", "hello", "---\nk: v\n---\nhello\n"},
		{"all gone", "---\nk: v\n---\nhello\n", "hello", "", "---\nk: v\n---\n\n"},
		{"Japanese", "今日は雨です\n", "今日は雨です", "今日は晴れです", "今日は晴れです\n"},
		{"code untouched", "x\n```\n- a_b \\n\n```\ny\n", "x\n\n```\n- a_b \\n\n```\n\ny", "x\n\n```\n- a_b \\n\n```\n\nz", "x\n```\n- a_b \\n\n```\nz\n"},
		{"line break", "a b\n", "a b", `a.\nThen b`, "a.\nThen b\n"},
		{"Windows path", "a b\n", "a b", `a C:\new b`, "a C:\\new b\n"},
		{"picture stays", "![[pic.png]] text\n", " ![pic.png](/api/attachments.redirect?id=1) text", " ![pic.png](/api/attachments.redirect?id=1) words", "![[pic.png]] words\n"},
		{"callout", "> [!note] T\n> one two\n", "> [!note] T one two", "> [!note] T one three", "> [!note] T\n> one three\n"},
		{"task ticked", "- [ ] a\n- [ ] b\n", "- [ ] a\n- [ ] b", "- [x] a\n- [ ] b", "- [x] a\n- [ ] b\n"},
		{"paragraph split", "one two\n", "one two", "one\n\ntwo", "one\n\ntwo\n"},
		{"numbers", "1. a\n1. b\n", "1. a\n2. b", "1. a\n2. c\n3. b", "1. a\n1. c\n3. b\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := apply(t, c.src, c.base, c.edited)
			if err != nil || got != c.want {
				t.Errorf("\n got %q\nwant %q\n err %v", got, c.want, err)
			}
		})
	}
}

func TestApplyRefuses(t *testing.T) {
	if _, err := apply(t, "a\n", "a", "a ![x](/api/attachments.redirect?id=9)"); !errors.Is(err, merge.ErrFile) {
		t.Errorf("a new picture: %v", err)
	}
	// What Obsidian would hide cannot come back the same.
	if _, err := apply(t, "a b\n", "a b", "a %%x%% b"); !errors.Is(err, merge.ErrUnsure) {
		t.Errorf("a comment typed in Outline: %v", err)
	}
	long := func(w string) string { return strings.Repeat(w+" ", 4000) }
	if _, err := apply(t, long("a"), long("b"), long("c")); !errors.Is(err, merge.ErrTooMuch) {
		t.Errorf("a base that is another text: %v", err)
	}
}

func TestLines3(t *testing.T) {
	for _, c := range []struct {
		base, a, b, want string
		ok               bool
	}{
		{"1\n2\n3\n", "1x\n2\n3\n", "1\n2\n3y\n", "1x\n2\n3y\n", true},
		{"1\n2\n3\n", "1\n2x\n3\n", "1\n2y\n3\n", "", false},
		{"1\n2\n", "1\nz\n", "1\nz\n", "1\nz\n", true},
		{"1\n2\n3\n", "1\n3\n", "1\n2\n3\n4\n", "1\n3\n4\n", true},
		{"a", "a", "b", "b", true},
	} {
		got, ok := merge.Lines3(c.base, c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("%q %q %q: got %q %v", c.base, c.a, c.b, got, ok)
		}
	}
}

func TestDocID(t *testing.T) {
	for u, want := range map[string]string{
		"/doc/my-page-LVrWpTDGTA": "LVrWpTDGTA", "https://w.example/doc/x-LVrWpTDGTA#h": "LVrWpTDGTA",
		"/doc/3a17c1c8-d178-4350-9001-203a73070fcb": "3a17c1c8-d178-4350-9001-203a73070fcb",
		"https://example.com/a":                     "", "/api/attachments.redirect?id=1": "",
	} {
		if got := merge.DocID(u); got != want {
			t.Errorf("%s: %q", u, got)
		}
	}
}
