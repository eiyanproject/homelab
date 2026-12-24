package vault

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Links turns a vault link into an Outline address. DocURL is the page of a
// doc key; FileURL uploads (or reuses) a vault file and gives its address.
type Links interface {
	DocURL(key string) (string, bool)
	FileURL(rel string) (string, error)
}

var (
	frontmatter = regexp.MustCompile(`(?s)\A---\r?\n.*?\r?\n---[ \t]*(\r?\n|\z)`)
	comment     = regexp.MustCompile(`(?s)%%.*?%%`)
	wikiLink    = regexp.MustCompile(`(!?)\[\[([^\]]{1,400}?)\]\]`)
	mdLink      = regexp.MustCompile(`(!?)\[([^\]\n]*)\]\(([^)\s]+)(\s+"[^"]*")?\)`)
	fence       = regexp.MustCompile("^\\s*(```|~~~)")
	external    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// Mapped is rendered text that knows where it came from: byte i of Text was
// made from Src[At[i]:End[i]]. A copied byte maps to itself; every byte of a
// rewritten link maps to the whole link. Source that was dropped (properties,
// comments, the repeated title) lies in no byte's range.
type Mapped struct {
	Text    string
	At, End []int
}

func identity(src string) Mapped {
	m := Mapped{Text: src, At: make([]int, len(src)), End: make([]int, len(src))}
	for i := range m.At {
		m.At[i], m.End[i] = i, i+1
	}
	return m
}

func (m Mapped) slice(a, b int) Mapped {
	return Mapped{Text: m.Text[a:b], At: m.At[a:b], End: m.End[a:b]}
}

// mapBuilder joins pieces.
type mapBuilder struct {
	text    strings.Builder
	at, end []int
}

func (b *mapBuilder) add(m Mapped) {
	b.text.WriteString(m.Text)
	b.at = append(b.at, m.At...)
	b.end = append(b.end, m.End...)
}

func (b *mapBuilder) made(text string, at, end int) {
	b.text.WriteString(text)
	for range len(text) {
		b.at = append(b.at, at)
		b.end = append(b.end, end)
	}
}

func (b *mapBuilder) done() Mapped { return Mapped{Text: b.text.String(), At: b.at, End: b.end} }

// replace is regexp.ReplaceAllStringFunc that keeps the map; f gets the
// submatches. A match f returns unchanged keeps its bytes' own ranges.
func (m Mapped) replace(re *regexp.Regexp, f func(sub []string) string) Mapped {
	locs := re.FindAllStringSubmatchIndex(m.Text, -1)
	if locs == nil {
		return m
	}
	var b mapBuilder
	last := 0
	for _, loc := range locs {
		b.add(m.slice(last, loc[0]))
		last = loc[1]
		sub := make([]string, len(loc)/2)
		for i := range sub {
			if loc[2*i] >= 0 {
				sub[i] = m.Text[loc[2*i]:loc[2*i+1]]
			}
		}
		if r := f(sub); r == sub[0] {
			b.add(m.slice(loc[0], loc[1]))
		} else {
			b.made(r, m.At[loc[0]], m.End[loc[1]-1])
		}
	}
	b.add(m.slice(last, len(m.Text)))
	return b.done()
}

// Render is the Outline text of d: frontmatter and %% comments dropped,
// Obsidian links and embeds turned into Outline links and uploads. Code
// (fenced and inline) is left as it is.
func (v *Vault) Render(d *Doc, l Links) (string, []error) {
	m, errs := v.RenderMapped(d, l)
	return m.Text, errs
}

// RenderMapped is Render, with the map back to the source.
func (v *Vault) RenderMapped(d *Doc, l Links) (Mapped, []error) {
	if d.Src == "" {
		return Mapped{}, nil
	}
	m := identity(string(d.Raw))
	if loc := frontmatter.FindStringIndex(m.Text); loc != nil {
		m = m.slice(loc[1], len(m.Text))
	}
	m = m.slice(titleEnd(m.Text, d.Title), len(m.Text))
	var errs []error
	var out mapBuilder
	prose := -1 // where the prose not yet written starts
	flush := func(end int) {
		if prose < 0 {
			return
		}
		chunk := m.slice(prose, end).replace(comment, func([]string) string { return "" })
		// Inline code may run over a line break inside a paragraph, so
		// backticks are paired per paragraph, not per line.
		for at := 0; at < len(chunk.Text); {
			next := len(chunk.Text)
			if i := strings.Index(chunk.Text[at:], "\n\n"); i >= 0 {
				next = at + i + 2
			}
			out.add(v.renderText(d, chunk.slice(at, next), l, &errs))
			at = next
		}
		prose = -1
	}
	inFence := ""
	for at := 0; at < len(m.Text); {
		end := len(m.Text)
		if i := strings.IndexByte(m.Text[at:], '\n'); i >= 0 {
			end = at + i + 1
		}
		f := fence.FindStringSubmatch(m.Text[at:end])
		switch {
		case f == nil && inFence == "":
			if prose < 0 {
				prose = at
			}
		default:
			flush(at)
			if f != nil && inFence == "" {
				inFence = f[1]
			} else if f != nil && inFence == f[1] {
				inFence = ""
			}
			out.add(m.slice(at, end))
		}
		at = end
	}
	flush(len(m.Text))
	r := out.done()
	return r.slice(len(r.Text)-len(strings.TrimLeft(r.Text, "\r\n")), len(r.Text)), errs
}

// titleEnd is where the text starts after a first line "# Title" that only
// repeats the page title (Outline shows the title above the text already);
// 0 when there is none.
func titleEnd(text, title string) int {
	trimmed := strings.TrimLeft(text, "\r\n")
	first, rest, _ := strings.Cut(trimmed, "\n")
	if h, ok := strings.CutPrefix(strings.TrimSpace(first), "# "); ok && strings.EqualFold(strings.TrimSpace(h), title) {
		return len(text) - len(rest)
	}
	return 0
}

// renderText rewrites links outside `inline code` spans. A backtick with no
// partner is plain text (as in Markdown), so what follows it is prose too.
func (v *Vault) renderText(d *Doc, m Mapped, l Links, errs *[]error) Mapped {
	var out mapBuilder
	n := strings.Count(m.Text, "`")
	at := 0
	for i := 0; i <= n; i++ {
		end := len(m.Text)
		if i < n {
			end = at + strings.IndexByte(m.Text[at:], '`')
		}
		part := m.slice(at, end)
		if i%2 == 0 || i == n {
			part = part.replace(wikiLink, func(s []string) string {
				// A link may wrap onto the next line of a paragraph.
				return v.wiki(d, s[1] == "!", strings.Join(strings.Fields(s[2]), " "), l, errs)
			}).replace(mdLink, func(s []string) string {
				return v.markdown(d, s[1] == "!", s[2], s[3], s[0], l, errs)
			})
		}
		out.add(part)
		if i < n {
			out.add(m.slice(end, end+1))
		}
		at = end + 1
	}
	return out.done()
}

// wiki handles [[target#heading|alias]] and ![[file|size]].
func (v *Vault) wiki(d *Doc, embed bool, inner string, l Links, errs *[]error) string {
	target, alias, _ := strings.Cut(inner, "|")
	// In a table the bar is escaped: [[Note\|alias]].
	target = strings.TrimSpace(strings.TrimSuffix(target, "\\"))
	label := strings.TrimSpace(alias)
	note, heading, _ := strings.Cut(target, "#")
	if label == "" || embed {
		label = note
		if note == "" {
			label = heading
		}
	}
	if ext := strings.ToLower(path.Ext(note)); ext != "" && ext != ".md" {
		rel, ok := v.findFile(d, note)
		if !ok {
			return label
		}
		u, err := l.FileURL(rel)
		if err != nil {
			*errs = append(*errs, err)
			return label
		}
		if embed && isImage(ext) {
			return "![" + path.Base(note) + "](" + u + ")"
		}
		return "[" + path.Base(note) + "](" + u + ")"
	}
	if note == "" { // [[#Heading]] inside the same note
		return label
	}
	key, ok := v.findNote(d, note)
	if !ok {
		return label
	}
	u, ok := l.DocURL(key)
	if !ok {
		return label
	}
	return "[" + label + "](" + u + ")"
}

// markdown handles [text](relative/path.md) and ![alt](image.png); web
// links stay as they are.
func (v *Vault) markdown(d *Doc, embed bool, text, target, whole string, l Links, errs *[]error) string {
	if external.MatchString(target) || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") {
		return whole
	}
	t, err := url.PathUnescape(target)
	if err != nil {
		t = target
	}
	t, _, _ = strings.Cut(t, "#")
	ext := strings.ToLower(path.Ext(t))
	if ext == ".md" || ext == "" {
		key, ok := v.findNote(d, strings.TrimSuffix(t, path.Ext(t)))
		if !ok {
			return text
		}
		if u, ok := l.DocURL(key); ok {
			return "[" + text + "](" + u + ")"
		}
		return text
	}
	rel, ok := v.findFile(d, t)
	if !ok {
		return text
	}
	u, err := l.FileURL(rel)
	if err != nil {
		*errs = append(*errs, err)
		return text
	}
	if embed {
		return "![" + text + "](" + u + ")"
	}
	return "[" + text + "](" + u + ")"
}

func isImage(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp":
		return true
	}
	return false
}

// findNote resolves a link the way Obsidian does: relative to the note,
// then from the vault root, then the shortest path ending in the name.
func (v *Vault) findNote(d *Doc, name string) (string, bool) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	if name == "" {
		return "", false
	}
	dir := path.Dir(d.Src)
	for _, c := range []string{path.Clean(path.Join(dir, name)), path.Clean(name)} {
		if k, ok := v.notes[c]; ok {
			return k, true
		}
	}
	return pick(v.notes, name)
}

// findFile resolves a file the same way.
func (v *Vault) findFile(d *Doc, name string) (string, bool) {
	dir := path.Dir(d.Src)
	for _, c := range []string{path.Clean(path.Join(dir, name)), path.Clean(name)} {
		if v.Files[c] {
			return c, true
		}
	}
	files := make(map[string]string, len(v.Files))
	for f := range v.Files {
		files[f] = f
	}
	return pick(files, name)
}

// pick: among keys equal to name or ending in "/"+name (case-insensitive),
// the shortest, then the first by name.
func pick(m map[string]string, name string) (string, bool) {
	lname := strings.ToLower(name)
	var hits []string
	for k := range m {
		lk := strings.ToLower(k)
		if lk == lname || strings.HasSuffix(lk, "/"+lname) {
			hits = append(hits, k)
		}
	}
	if len(hits) == 0 {
		return "", false
	}
	sort.Slice(hits, func(i, j int) bool {
		if len(hits[i]) != len(hits[j]) {
			return len(hits[i]) < len(hits[j])
		}
		return hits[i] < hits[j]
	})
	return m[hits[0]], true
}

// NoteKey is the doc key a note path (without .md) belongs to.
func (v *Vault) NoteKey(from *Doc, name string) (string, bool) { return v.findNote(from, name) }
