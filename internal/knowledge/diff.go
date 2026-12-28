package knowledge

import (
	"fmt"
	"strings"
)

const (
	maxDiff  = 32 << 10 // of one file
	maxDiffs = 1 << 20  // of one change
	context  = 3
	maxCells = 4 << 20
)

type edit struct {
	op   byte // ' ', '-' or '+'
	line string
	a, b int // line numbers before this line, from 0
}

// Diff is a unified diff without file names, cut at a whole line.
func Diff(a, b string, max int) (diff string, truncated bool) {
	if a == b {
		return "", false
	}
	edits := compare(textLines(a), textLines(b))
	var out strings.Builder
	for i := 0; i < len(edits); {
		if edits[i].op == ' ' {
			i++
			continue
		}
		start, end := i, i
		for j := i; j < len(edits) && j-end <= 2*context; j++ {
			if edits[j].op != ' ' {
				end = j
			}
		}
		if start -= context; start < 0 {
			start = 0
		}
		stop := min(len(edits), end+1+context)
		var h strings.Builder
		na, nb := 0, 0
		for _, e := range edits[start:stop] {
			if e.op != '+' {
				na++
			}
			if e.op != '-' {
				nb++
			}
			h.WriteByte(e.op)
			h.WriteString(e.line)
			h.WriteByte('\n')
		}
		from := func(n, count int) int {
			if count == 0 {
				return n
			}
			return n + 1
		}
		hunk := fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", from(edits[start].a, na), na, from(edits[start].b, nb), nb) + h.String()
		if left := max - out.Len(); len(hunk) > left {
			if left > 0 {
				hunk = hunk[:left]
				out.WriteString(strings.ToValidUTF8(hunk[:strings.LastIndexByte(hunk, '\n')+1], ""))
			}
			return out.String(), true
		}
		out.WriteString(hunk)
		i = stop
	}
	return out.String(), false
}

// compare finds the longest common lines. For very large changes it shows everything as
// replaced, which is right too, only longer.
func compare(a, b []string) (out []edit) {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < len(a)-pre && post < len(b)-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	i, j := 0, 0
	add := func(op byte) {
		e := edit{op: op, a: i, b: j}
		if op == '+' {
			e.line = b[j]
		} else {
			e.line = a[i]
		}
		if op != '+' {
			i++
		}
		if op != '-' {
			j++
		}
		out = append(out, e)
	}
	for range pre {
		add(' ')
	}
	x, y := a[pre:len(a)-post], b[pre:len(b)-post]
	if (len(x)+1)*(len(y)+1) <= maxCells {
		w := len(y) + 1
		lcs := make([]int32, (len(x)+1)*w)
		for p := len(x) - 1; p >= 0; p-- {
			for q := len(y) - 1; q >= 0; q-- {
				if x[p] == y[q] {
					lcs[p*w+q] = lcs[(p+1)*w+q+1] + 1
				} else {
					lcs[p*w+q] = max(lcs[(p+1)*w+q], lcs[p*w+q+1])
				}
			}
		}
		for p, q := 0, 0; p < len(x) || q < len(y); {
			switch {
			case p < len(x) && q < len(y) && x[p] == y[q]:
				add(' ')
				p, q = p+1, q+1
			case q == len(y) || p < len(x) && lcs[(p+1)*w+q] >= lcs[p*w+q+1]:
				add('-')
				p++
			default:
				add('+')
				q++
			}
		}
	} else {
		for range x {
			add('-')
		}
		for range y {
			add('+')
		}
	}
	for range post {
		add(' ')
	}
	return out
}
