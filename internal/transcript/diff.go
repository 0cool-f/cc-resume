package transcript

import "strings"

// diffContext is the number of unchanged lines shown around a change.
const diffContext = 2

// maxDiffCells bounds the table of the line diff, the product of the line
// counts left after the common head and tail are removed; a larger edit is
// shown as all removed lines then all added lines.
const maxDiffCells = 1 << 20

// Row kinds of a diff.
const (
	rowKeep = ' '
	rowDel  = '-'
	rowAdd  = '+'
	rowGap  = '…' // unchanged lines left out between two hunks
)

// diffRow is one line of a diff: a indexes the old lines for rowKeep and
// rowDel, b the new lines for rowKeep and rowAdd.
type diffRow struct {
	kind rune
	a, b int
}

// splitLines splits text into lines; empty text has none.
func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// lineDiff returns the shortest edit script from a to b as rows in order.
func lineDiff(a, b []string) []diffRow {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	n, m := len(a)-head-tail, len(b)-head-tail
	if n*m > maxDiffCells {
		return replaceAll(len(a), len(b))
	}
	rows := make([]diffRow, 0, len(a)+len(b))
	for i := 0; i < head; i++ {
		rows = append(rows, diffRow{rowKeep, i, i})
	}
	rows = append(rows, middleDiff(a[head:len(a)-tail], b[head:len(b)-tail], head)...)
	for i := 0; i < tail; i++ {
		rows = append(rows, diffRow{rowKeep, len(a) - tail + i, len(b) - tail + i})
	}
	return rows
}

// replaceAll is the diff that removes every old line then adds every new one.
func replaceAll(n, m int) []diffRow {
	rows := make([]diffRow, 0, n+m)
	for i := 0; i < n; i++ {
		rows = append(rows, diffRow{rowDel, i, 0})
	}
	for j := 0; j < m; j++ {
		rows = append(rows, diffRow{rowAdd, 0, j})
	}
	return rows
}

// middleDiff diffs the lines left after the common head with a longest common
// subsequence table; off is the head length, added to every row index.
func middleDiff(a, b []string, off int) []diffRow {
	n, m := len(a), len(b)
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	var rows []diffRow
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			rows = append(rows, diffRow{rowKeep, off + i, off + j})
			i++
			j++
		case i < n && (j == m || lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			rows = append(rows, diffRow{rowDel, off + i, 0})
			i++
		default:
			rows = append(rows, diffRow{rowAdd, 0, off + j})
			j++
		}
	}
	return rows
}

// withContext keeps the changed rows and the diffContext unchanged rows
// around them, replacing each run of left-out rows between two kept ones by a
// single rowGap.
func withContext(rows []diffRow) []diffRow {
	near := make([]bool, len(rows))
	for i, r := range rows {
		if r.kind == rowKeep {
			continue
		}
		for k := max(i-diffContext, 0); k <= min(i+diffContext, len(rows)-1); k++ {
			near[k] = true
		}
	}
	var out []diffRow
	seen, gap := false, false
	for i, r := range rows {
		if near[i] {
			if gap && seen {
				out = append(out, diffRow{kind: rowGap})
			}
			out = append(out, r)
			seen, gap = true, false
		} else {
			gap = true
		}
	}
	return out
}

// diffOf is the diff of two texts with context and gaps.
func diffOf(oldS, newS string) (rows []diffRow, a, b []string) {
	a, b = splitLines(oldS), splitLines(newS)
	return withContext(lineDiff(a, b)), a, b
}
