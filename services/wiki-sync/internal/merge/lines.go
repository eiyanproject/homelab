package merge

import (
	"slices"
	"strings"
)

// Lines3 merges two versions made from base, line by line. ok is false when
// both changed the same place differently.
func Lines3(base, a, b string) (merged string, ok bool) {
	split := func(s string) []string { return strings.SplitAfter(s, "\n") }
	lo, la, lb := split(base), split(a), split(b)
	ma, _ := match(lo, la)
	mb, _ := match(lo, lb)
	var out strings.Builder
	po, pa, pb := 0, 0, 0
	for i := 0; i <= len(lo); i++ {
		na, nb := len(la), len(lb)
		if i < len(lo) {
			if ma[i] < 0 || mb[i] < 0 {
				continue
			}
			na, nb = ma[i], mb[i]
		}
		o, ra, rb := lo[po:i], la[pa:na], lb[pb:nb]
		switch {
		case slices.Equal(ra, rb), slices.Equal(rb, o):
			out.WriteString(strings.Join(ra, ""))
		case slices.Equal(ra, o):
			out.WriteString(strings.Join(rb, ""))
		default:
			return "", false
		}
		if i < len(lo) {
			out.WriteString(lo[i])
			po, pa, pb = i+1, na+1, nb+1
		}
	}
	return out.String(), true
}
