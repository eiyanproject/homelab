// Package merge puts an edit made to a page in Outline into the vault note
// the page was made from, touching only what was edited.
package merge

import (
	"errors"
	"strings"
)

// Input is one edited page.
type Input struct {
	Source string // the note as it was when the page was last written
	Out    string // what was sent to Outline for it
	At     []int  // per byte of Out: the source range it came from
	End    []int
	Base   string // what Outline made of Out
	Edited string // the page now
	// Link turns a link to an Outline page into the vault's own; false when
	// the page is not one of the vault's.
	Link func(label, url string, inTable bool) (string, bool)
	// Render is what would be sent to Outline for a source.
	Render func(source string) string
}

// Reasons an edit is not placed.
var (
	ErrFile    = errors.New("a picture or file was added in Outline; add it in Obsidian instead")
	ErrTooMuch = errors.New("too much of the page differs to place the edit")
	ErrUnsure  = errors.New("the edit could not be placed safely in the note")
)

// piece is a stretch between two anchors, as token and byte ranges.
type piece struct{ o0, o1, b0, b1, e0, e1 int }

type merger struct {
	in         Input
	o, b, e    []token // words of Out; all tokens of Base and Edited
	links      map[string]string
	bullet, nl string
}

// Apply returns the source with the edit in it.
func Apply(in Input) (string, error) {
	m := &merger{in: in, o: words(tokens(in.Out)), b: tokens(in.Base), e: tokens(in.Edited),
		links: map[string]string{}, bullet: "-", nl: "\n"}
	if strings.Contains(in.Source, "\r\n") {
		m.nl = "\r\n"
	}
	bulletSet := false
	for _, t := range m.o {
		if t.link != "" {
			m.links[t.key] = m.source(t.s, t.e)
		}
		if t.key == "(bullet)" && !bulletSet {
			m.bullet, bulletSet = in.Out[t.s:t.e], true
		}
	}

	// b2o: Base's words in Out. b2e: Base's tokens in Edited.
	bw := words(m.b)
	bwo, ok := match(keys(bw), keys(m.o))
	if !ok {
		return "", ErrTooMuch
	}
	b2o := make([]int, len(m.b))
	w := 0
	for i, t := range m.b {
		b2o[i] = -1
		if !t.space {
			b2o[i] = bwo[w]
			w++
		}
	}
	b2e, _ := match(keys(m.b), keys(m.e))

	var out strings.Builder
	at := 0 // Source is written up to here
	p := piece{}
	flush := func(last bool) error {
		if last {
			p.o1, p.b1, p.e1 = len(m.o), len(m.b), len(m.e)
		}
		if same(m.b[p.b0:p.b1], m.e[p.e0:p.e1]) {
			return nil
		}
		s0, s1 := m.bounds(p)
		text, err := m.replace(p, s0, s1)
		if err != nil {
			return err
		}
		out.WriteString(in.Source[at:s0])
		out.WriteString(text)
		at = s1
		return nil
	}
	for i := 0; i < len(m.b); i++ {
		j := m.anchor(i, b2o, b2e)
		if j < 0 {
			continue
		}
		p.o1, p.b1, p.e1 = b2o[i], i, b2e[i]
		if err := flush(false); err != nil {
			return "", err
		}
		p.o0, p.b0, p.e0 = b2o[j]+1, j+1, b2e[j]+1
		i = j
	}
	if err := flush(true); err != nil {
		return "", err
	}
	out.WriteString(in.Source[at:])
	res := out.String()

	// The proof: the new note must match the edited page as closely as the old
	// note matched its own page.
	before, ok1 := unmatched(keys(m.o), keys(bw))
	after, ok2 := unmatched(keys(words(tokens(in.Render(res)))), keys(words(m.e)))
	if !ok1 || !ok2 || after > before {
		return "", ErrUnsure
	}
	return res, nil
}

func same(a, b []token) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key {
			return false
		}
	}
	return true
}

// anchor is the last token of the anchor that starts at Base's token i, or
// -1. It is one word that is the same in all three texts, or all the words of
// a rewritten link (an unresolved [[Some Note]] is plain words in Out).
func (m *merger) anchor(i int, b2o, b2e []int) int {
	if b2o[i] < 0 || b2e[i] < 0 || !m.cut(m.o[b2o[i]].s) {
		return -1
	}
	lastO := b2o[i]
	for j := i; j < len(m.b); j++ {
		if b2e[j] != b2e[i]+j-i {
			return -1
		}
		if m.b[j].space {
			continue
		}
		if j > i {
			if b2o[j] != lastO+1 {
				return -1
			}
			lastO = b2o[j]
		}
		if m.cut(m.o[lastO].e) {
			return j
		}
	}
	return -1
}

// cut reports that Out can be cut at i: not inside a rewritten link.
func (m *merger) cut(i int) bool {
	at, end := m.in.At, m.in.End
	return i <= 0 || i >= len(at) || at[i-1] != at[i] || end[i-1] != end[i]
}

// source is the note's text for Out[a:b].
func (m *merger) source(a, b int) string {
	if a >= b {
		return ""
	}
	return m.in.Source[m.in.At[a]:m.in.End[b-1]]
}

// outRange is the bytes of Out in p.
func (m *merger) outRange(p piece) (a, b int) {
	b = len(m.in.Out)
	if p.o0 > 0 {
		a = m.o[p.o0-1].e
	}
	if p.o1 < len(m.o) {
		b = m.o[p.o1].s
	}
	return a, b
}

// bounds is the part of Source p replaces.
func (m *merger) bounds(p piece) (int, int) {
	n := len(m.in.Out)
	if n == 0 {
		return len(m.in.Source), len(m.in.Source)
	}
	a, b := m.outRange(p)
	s0, s1 := m.in.At[0], m.in.End[n-1]
	if a > 0 {
		s0 = m.in.End[a-1]
	}
	if b < n {
		s1 = m.in.At[b]
	}
	return s0, s1
}

// dropped is the source inside Out[a:b] that Out does not show: comments.
func (m *merger) dropped(a, b int) string {
	var out strings.Builder
	for i := a + 1; i < b; i++ {
		if from, to := m.in.End[i-1], m.in.At[i]; from < to {
			out.WriteString(m.in.Source[from:to])
		}
	}
	return out.String()
}

// replace is the new source for p. The space next to an anchor keeps the
// note's own spelling when the edit left it alone.
func (m *merger) replace(p piece, s0, s1 int) (string, error) {
	src := m.in.Source[s0:s1]
	b, e := m.b[p.b0:p.b1], m.e[p.e0:p.e1]
	oa, ob := m.outRange(p)

	first, last := -1, -1 // Base's first and last word in p
	for i, t := range b {
		if !t.space {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if len(m.in.Out) == 0 {
		text, err := m.convert(e, p.e0)
		if err != nil {
			return "", err
		}
		if m.in.Source != "" && !strings.HasSuffix(m.in.Source, "\n") {
			text = m.nl + text
		}
		return text + m.nl, nil
	}

	if first < 0 { // only space there before: something was put in
		gap := func(t []token) string {
			if len(t) == 0 {
				return ""
			}
			return t[0].key
		}
		lead, tail := 0, len(e)
		pre, post := "", ""
		preOK := len(b) > 0 && len(e) > 0 && e[0].key == gap(b)
		postOK := len(b) > 0 && len(e) > 1 && e[len(e)-1].key == gap(b)
		if len(b) == 0 {
			// Nothing between the two in Base; the note may have space or a
			// final line end there. Keep it after the new text.
			postOK = true
		}
		if preOK {
			lead = 1
			pre = src
			if postOK {
				pre = m.in.Out[oa:ob] // the gap is used twice; comments once
			}
		}
		if postOK {
			post = src
			if len(b) > 0 {
				tail--
			}
		}
		text, err := m.convert(e[lead:tail], p.e0+lead)
		if err != nil {
			return "", err
		}
		if !preOK && !postOK {
			text += m.dropped(max(oa-1, 0), min(ob+1, len(m.in.Out)))
		}
		return pre + text + post, nil
	}

	// Words changed or went. Their place in Out bounds the kept space.
	pre, post := "", ""
	cutA, cutB := oa, ob
	lead, tail := 0, len(e)
	hasLead := first > 0 && len(e) > 0 && e[0].key == b[0].key && e[0].space
	hasTail := last < len(b)-1 && len(e) > 0 && e[len(e)-1].key == b[len(b)-1].key && e[len(e)-1].space
	if hasLead && hasTail && len(e) == 1 {
		hasTail = false
	}
	if hasLead {
		if x := oa + len(m.in.Out[oa:ob]) - len(strings.TrimLeft(m.in.Out[oa:ob], " \t\r\n")); x > oa && x < ob && m.cut(x) {
			pre, lead, cutA = m.in.Source[s0:m.in.At[x]], 1, x
		}
	}
	if hasTail {
		if x := oa + len(strings.TrimRight(m.in.Out[oa:ob], " \t\r\n")); x < ob && x > cutA && m.cut(x) {
			post, tail, cutB = m.in.Source[m.in.End[x-1]:s1], tail-1, x
		}
	}
	text, err := m.convert(e[lead:tail], p.e0+lead)
	if err != nil {
		return "", err
	}
	if p.b1 == len(m.b) && post == "" { // the page's end: keep the final line end
		if x := oa + len(strings.TrimRight(m.in.Out[oa:ob], " \t\r\n")); x < ob && x > cutA {
			post, cutB = m.in.Source[m.in.End[x-1]:s1], x
		}
	}
	kept := m.dropped(cutA, cutB)
	if kept != "" && post == "" && p.b1 < len(m.b) {
		kept += " "
	}
	return pre + text + kept + post, nil
}

// convert writes Outline's Markdown the vault's way. first is ts[0]'s index
// in Edited.
func (m *merger) convert(ts []token, first int) (string, error) {
	var out strings.Builder
	s := m.in.Edited
	for i, t := range ts {
		raw := s[t.s:t.e]
		switch {
		case t.space && raw == `\n`:
			out.WriteString(m.nl)
		case t.space:
			out.WriteString(strings.ReplaceAll(raw, "\n", m.nl))
		case t.key == "(bullet)":
			// "- [ ]" is written the same everywhere.
			out.WriteString(m.bullet)
		case t.link != "":
			text, err := m.link(t, raw)
			if err != nil {
				return "", err
			}
			out.WriteString(text)
		case raw == `\~`:
			out.WriteString("~")
		case raw == `\` && (first+i+1 >= len(m.e) || m.e[first+i+1].space):
			// Outline's mark for an empty line.
		default:
			out.WriteString(raw)
		}
	}
	return out.String(), nil
}

func (m *merger) link(t token, raw string) (string, error) {
	if s := m.links[t.key]; s != "" {
		return s, nil
	}
	sub := linkRe.FindStringSubmatch(raw)
	if DocID(sub[3]) != "" {
		line := m.in.Edited[strings.LastIndexByte(m.in.Edited[:t.s], '\n')+1 : t.s]
		if s, ok := m.in.Link(sub[2], sub[3], strings.HasPrefix(strings.TrimSpace(line), "|")); ok {
			return s, nil
		}
		return raw, nil
	}
	if strings.Contains(sub[3], "/api/attachments.redirect") || strings.Contains(sub[3], "/api/files.") {
		return "", ErrFile
	}
	return raw, nil
}
