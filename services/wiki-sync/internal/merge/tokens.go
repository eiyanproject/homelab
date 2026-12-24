package merge

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// token is a piece of Markdown. key is what it means, whatever the spelling:
// Outline writes "* a" for "- a", "\~" for "~" and pads tables.
type token struct {
	s, e  int
	key   string
	space bool
	link  string // a link's canonical address
}

var (
	linkRe  = regexp.MustCompile(`^(!?)\[((?:[^\]\n\\]|\\.)*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	bulletR = regexp.MustCompile(`^[-*+][ \t]`)
	numberR = regexp.MustCompile(`^\d{1,9}[.)][ \t]`)
	docURL  = regexp.MustCompile(`^(?:https?://[^/\s]+)?/doc/(?:[^/?#\s]*-)?([A-Za-z0-9]{8,})(?:[?#].*)?$`)
	docUUID = regexp.MustCompile(`/doc(?:ument)?/([0-9a-f]{8}-[0-9a-f-]{27})`)
)

// DocID is the page id in a link to an Outline page ("" for other links):
// the short id ending its address, or the long one a mention carries.
func DocID(url string) string {
	if m := docUUID.FindStringSubmatch(url); m != nil {
		return m[1]
	}
	if m := docURL.FindStringSubmatch(url); m != nil {
		return m[1]
	}
	return ""
}

func canonURL(u string) string {
	if id := DocID(u); id != "" {
		return "doc:" + id
	}
	return u
}

// hardBreak reports a `\n` that Outline wrote for a line break inside a
// paragraph, as opposed to a typed Windows path such as C:\new.
func hardBreak(s string, i int) bool {
	if !strings.HasPrefix(s[i:], `\n`) || i > 0 && s[i-1] == '\\' {
		return false
	}
	word := s[strings.LastIndexAny(s[:i], " \t\n")+1 : i]
	return word != "" && !strings.Contains(word, `:\`) && !strings.HasPrefix(word, `\`) && !strings.HasSuffix(word, ":")
}

func isPunct(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return false
	}
	return c < utf8.RuneSelf && c > ' '
}

// single is a letter of a script written without spaces: one token each.
func single(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai)
}

func tokens(s string) []token {
	var out []token
	add := func(t token) { out = append(out, t) }
	lineStart, table := true, false
	for i := 0; i < len(s); {
		if i == 0 || s[i-1] == '\n' {
			lineStart = true
			table = strings.HasPrefix(strings.TrimLeft(s[i:], " \t"), "|")
		}
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			j := i
			for j < len(s) && strings.IndexByte(" \t\r\n", s[j]) >= 0 {
				j++
			}
			ws := s[i:j]
			key := " "
			if n := strings.Count(ws, "\n"); n > 0 {
				key = strings.Repeat("\n", n)
				if j < len(s) {
					key += ws[strings.LastIndexByte(ws, '\n')+1:]
				}
				table = strings.HasPrefix(s[j:], "|")
				lineStart = true
			}
			add(token{s: i, e: j, key: key, space: true})
			i = j
			continue
		}
		if lineStart {
			if bulletR.MatchString(s[i:]) {
				add(token{s: i, e: i + 1, key: "(bullet)"})
				i++
				// "- [ ]" and "- - x": what follows is still a line's start
				// only for nested markers, which are rare enough to ignore.
				lineStart = false
				continue
			}
			if m := numberR.FindString(s[i:]); m != "" {
				add(token{s: i, e: i + len(m) - 1, key: "(number)"})
				i += len(m) - 1
				lineStart = false
				continue
			}
		}
		lineStart = false
		if hardBreak(s, i) {
			add(token{s: i, e: i + 2, key: "\n", space: true})
			i += 2
			continue
		}
		if c == '[' || c == '!' {
			if m := linkRe.FindStringSubmatch(s[i:]); m != nil {
				u := canonURL(m[3])
				label := strings.ReplaceAll(m[2], `\`, "")
				add(token{s: i, e: i + len(m[0]), key: m[1] + "[" + label + "](" + u + ")", link: u})
				i += len(m[0])
				continue
			}
		}
		if c == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			add(token{s: i, e: i + 2, key: s[i+1 : i+2]})
			i += 2
			continue
		}
		if c == '-' {
			j := i
			for j < len(s) && s[j] == '-' {
				j++
			}
			key := s[i:j]
			if table || j-i >= 3 {
				key = "---"
			}
			add(token{s: i, e: j, key: key})
			i = j
			continue
		}
		if isPunct(c) {
			key := s[i : i+1]
			if c == '_' {
				key = "*" // _emphasis_ becomes *emphasis*
			}
			add(token{s: i, e: i + 1, key: key})
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		j := i + n
		if !single(r) {
			for j < len(s) {
				r, n := utf8.DecodeRuneInString(s[j:])
				if strings.IndexByte(" \t\r\n", s[j]) >= 0 || isPunct(s[j]) || single(r) {
					break
				}
				j += n
			}
		}
		add(token{s: i, e: j, key: s[i:j]})
		i = j
	}
	return out
}

// words are the tokens that are not space.
func words(ts []token) []token {
	out := make([]token, 0, len(ts))
	for _, t := range ts {
		if !t.space {
			out = append(out, t)
		}
	}
	return out
}

func keys(ts []token) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.key
	}
	return out
}
