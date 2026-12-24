package merge_test

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/merge"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/vault"
)

type stateLinks struct{ url map[string]string }

func (l stateLinks) DocURL(k string) (string, bool) { u, ok := l.url[k]; return u, ok }
func (l stateLinks) FileURL(rel string) (string, error) {
	return "/api/attachments.redirect?id=" + rel, nil
}

// TestRealPages makes random edits to pages real Outline wrote, taken from a
// dev box: WIKI_REAL is a folder with its /srv/vaults, base/ and state.json
// (dev/README.md). Skipped without it.
func TestRealPages(t *testing.T) {
	root := os.Getenv("WIKI_REAL")
	if root == "" {
		t.Skip("WIKI_REAL not set")
	}
	var st struct {
		Vaults map[string]struct {
			Docs map[string]struct{ ID, URL string }
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	vaults, err := vault.Scan(filepath.Join(root, "vaults"))
	if err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	pages, tries, refused, wide := 0, 0, 0, 0
	for _, v := range vaults {
		l := stateLinks{map[string]string{}}
		for k, d := range st.Vaults[v.Name].Docs {
			l.url[k] = d.URL
		}
		for key, d := range v.Docs {
			var b struct{ Source, Text string }
			raw, err := os.ReadFile(filepath.Join(root, "base", st.Vaults[v.Name].Docs[key].ID+".json"))
			if err != nil || json.Unmarshal(raw, &b) != nil || b.Text == "" {
				continue
			}
			pages++
			render := func(s string) vault.Mapped {
				at := *d
				at.Raw = []byte(s)
				m, _ := v.RenderMapped(&at, l)
				return m
			}
			m := render(b.Source)
			in := merge.Input{Source: b.Source, Out: m.Text, At: m.At, End: m.End, Base: b.Text,
				Render: func(s string) string { return render(s).Text },
				Link:   func(string, string, bool) (string, bool) { return "", false }}
			in.Edited = b.Text
			if got, err := merge.Apply(in); err != nil || got != b.Source {
				t.Errorf("%s/%s: no edit, but %v", v.Name, key, err)
			}
			for range 6 {
				tries++
				in.Edited = mutate(rnd, b.Text)
				got, err := merge.Apply(in)
				if err != nil {
					refused++
					if refused <= 15 {
						t.Logf("refused %s/%s: %v\n   %s", v.Name, key, err, change(b.Text, in.Edited))
					}
					continue
				}
				if c := change(b.Source, got); strings.Count(c, "\n") > 8 {
					wide++
					if wide <= 5 {
						t.Logf("wide %s/%s\n%s\nfor\n%s", v.Name, key, c, change(b.Text, in.Edited))
					}
				}
			}
		}
	}
	t.Logf("%d pages, %d edits, %d refused, %d touched more than expected", pages, tries, refused, wide)
	if pages == 0 || refused*50 > tries {
		t.Errorf("too many refused")
	}
}

// change is what differs between a and b, whole lines.
func change(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for len(la) > 0 && len(lb) > 0 && la[0] == lb[0] {
		la, lb = la[1:], lb[1:]
	}
	for len(la) > 0 && len(lb) > 0 && la[len(la)-1] == lb[len(lb)-1] {
		la, lb = la[:len(la)-1], lb[:len(lb)-1]
	}
	return "-" + strings.Join(la, "\n-") + "\n+" + strings.Join(lb, "\n+")
}

func mutate(r *rand.Rand, s string) string {
	lines := strings.Split(s, "\n")
	i := r.IntN(len(lines))
	for range 50 {
		if strings.TrimSpace(lines[i]) != "" && !strings.HasPrefix(lines[i], "|--") && !strings.HasPrefix(lines[i], "```") {
			break
		}
		i = r.IntN(len(lines))
	}
	words := strings.Split(lines[i], " ")
	w := r.IntN(len(words))
	plain := func(s string) bool { return s != "" && !strings.ContainsAny(s, "|[]()`*_\\<>#!~$-+.:%") }
	switch r.IntN(4) {
	case 0: // another word
		if plain(words[w]) {
			words[w] = "changed"
		} else {
			words = append(words[:w:w], append([]string{words[w]}, words[w+1:]...)...)
		}
	case 1: // one more word
		if strings.HasPrefix(lines[i], "|") {
			break
		}
		words = append(words, "added words")
	case 2: // a paragraph at the end
		return s + "\n\nA new paragraph."
	case 3: // a line gone
		if strings.HasPrefix(lines[i], "* ") {
			return strings.Join(append(lines[:i:i], lines[i+1:]...), "\n")
		}
	}
	lines[i] = strings.Join(words, " ")
	return strings.Join(lines, "\n")
}
