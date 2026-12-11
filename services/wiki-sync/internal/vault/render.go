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

// Render is the Outline text of d: frontmatter and %% comments dropped,
// Obsidian links and embeds turned into Outline links and uploads. Code
// (fenced and inline) is left as it is.
func (v *Vault) Render(d *Doc, l Links) (string, []error) {
	if d.Src == "" {
		return "", nil
	}
	text := dropTitle(frontmatter.ReplaceAllString(string(d.Raw), ""), d.Title)
	var errs []error
	var out []string
	var prose []string
	flush := func() {
		if len(prose) == 0 {
			return
		}
		chunk := comment.ReplaceAllString(strings.Join(prose, "\n"), "")
		// Inline code may run over a line break inside a paragraph, so
		// backticks are paired per paragraph, not per line.
		paras := strings.Split(chunk, "\n\n")
		for i, p := range paras {
			paras[i] = v.renderText(d, p, l, &errs)
		}
		out = append(out, strings.Join(paras, "\n\n"))
		prose = nil
	}
	inFence := ""
	for _, line := range strings.Split(text, "\n") {
		if m := fence.FindStringSubmatch(line); m != nil {
			switch inFence {
			case "":
				flush()
				inFence = m[1]
			case m[1]:
				inFence = ""
			}
			out = append(out, line)
			continue
		}
		if inFence != "" {
			out = append(out, line)
		} else {
			prose = append(prose, line)
		}
	}
	flush()
	return strings.TrimLeft(strings.Join(out, "\n"), "\r\n"), errs
}

// dropTitle removes a first line "# Title" that only repeats the page title
// (Outline shows the title above the text already).
func dropTitle(text, title string) string {
	trimmed := strings.TrimLeft(text, "\r\n")
	first, rest, _ := strings.Cut(trimmed, "\n")
	if h, ok := strings.CutPrefix(strings.TrimSpace(first), "# "); ok && strings.EqualFold(strings.TrimSpace(h), title) {
		return rest
	}
	return text
}

// renderText rewrites links outside `inline code` spans. A backtick with no
// partner is plain text (as in Markdown), so what follows it is prose too.
func (v *Vault) renderText(d *Doc, text string, l Links, errs *[]error) string {
	parts := strings.Split(text, "`")
	for i := 0; i < len(parts); i++ {
		if i%2 == 1 && i != len(parts)-1 {
			continue
		}
		parts[i] = wikiLink.ReplaceAllStringFunc(parts[i], func(m string) string {
			s := wikiLink.FindStringSubmatch(m)
			// A link may wrap onto the next line of a paragraph.
			return v.wiki(d, s[1] == "!", strings.Join(strings.Fields(s[2]), " "), l, errs)
		})
		parts[i] = mdLink.ReplaceAllStringFunc(parts[i], func(m string) string {
			s := mdLink.FindStringSubmatch(m)
			return v.markdown(d, s[1] == "!", s[2], s[3], m, l, errs)
		})
	}
	return strings.Join(parts, "`")
}

// wiki handles [[target#heading|alias]] and ![[file|size]].
func (v *Vault) wiki(d *Doc, embed bool, inner string, l Links, errs *[]error) string {
	target, alias, _ := strings.Cut(inner, "|")
	target = strings.TrimSpace(target)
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
