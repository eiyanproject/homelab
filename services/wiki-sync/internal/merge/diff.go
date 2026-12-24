package merge

// maxEdits bounds the work of match (and its memory, its square).
const maxEdits = 3000

// match pairs the equal elements of a and b in a shortest edit script
// (Myers): out[i] is a[i]'s partner in b, or -1. ok is false when they differ
// by more than maxEdits: only the common start and end are paired then.
func match(a, b []string) (out []int, ok bool) {
	out = make([]int, len(a))
	for i := range out {
		out[i] = -1
	}
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		out[lo] = lo
		lo++
	}
	ea, eb := len(a), len(b)
	for ea > lo && eb > lo && a[ea-1] == b[eb-1] {
		ea--
		eb--
		out[ea] = eb
	}
	x, y := a[lo:ea], b[lo:eb]
	n, m := len(x), len(y)
	if n == 0 || m == 0 {
		return out, true
	}
	limit := min(n+m, maxEdits)
	v := make([]int32, 2*limit+3)
	off := limit + 1
	var trace [][]int32
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int32(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var i int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				i = int(v[off+k+1])
			} else {
				i = int(v[off+k-1]) + 1
			}
			j := i - k
			for i < n && j < m && x[i] == y[j] {
				i++
				j++
			}
			v[off+k] = int32(i)
			if i < n || j < m {
				continue
			}
			// Walk back through the saved rows.
			for ; d >= 0; d-- {
				row := trace[d] // row[k+d+1] is v[k] before round d
				k := i - j
				pk := k - 1
				if k == -d || k != d && row[k-1+d+1] < row[k+1+d+1] {
					pk = k + 1
				}
				pi := 0
				if d > 0 {
					pi = int(row[pk+d+1])
				}
				pj := pi - pk
				si, sj := pi, pj // after the one edit
				if d == 0 {
					si, sj = 0, 0
				} else if pk == k-1 {
					si++
				} else {
					sj++
				}
				for i > si && j > sj {
					i--
					j--
					out[lo+i] = lo + j
				}
				i, j = pi, pj
			}
			return out, true
		}
	}
	return out, false
}

// unmatched counts the elements of a and b without a partner.
func unmatched(a, b []string) (int, bool) {
	m, ok := match(a, b)
	same := 0
	for _, j := range m {
		if j >= 0 {
			same++
		}
	}
	return len(a) + len(b) - 2*same, ok
}
