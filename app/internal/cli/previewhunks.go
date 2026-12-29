package cli

import (
	"slices"
	"strings"
)

// lineDiff is every changed line of a and b: `-` only in a, `+` only in b, in hunks of lines with no unchanged line
// between them, each with its parent: the nearest line of a above the hunk with a smaller indent.
func lineDiff(a, b []string) []diffHunk {
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		lo++
	}

	hi := 0
	for hi < len(a)-lo && hi < len(b)-lo && a[len(a)-1-hi] == b[len(b)-1-hi] {
		hi++
	}

	var hunks []diffHunk

	for _, op := range changedLines(a[lo:len(a)-hi], b[lo:len(b)-hi]) {
		if op.apart || len(hunks) == 0 {
			hunks = append(hunks, diffHunk{parent: parentLine(a, lo+op.at, op.text)})
		}

		last := &hunks[len(hunks)-1]
		last.lines = append(last.lines, op.sign+" "+op.text)
	}

	return hunks
}

// parentLine is the nearest line of a before index with a smaller indent than text, empty at the root.
func parentLine(a []string, before int, text string) string {
	indent := len(text) - len(strings.TrimLeft(text, " "))

	for i := min(before, len(a)) - 1; i >= 0 && indent > 0; i-- {
		if strings.TrimSpace(a[i]) != "" && len(a[i])-len(strings.TrimLeft(a[i], " ")) < indent {
			return a[i]
		}
	}

	return ""
}

// commonLengths holds at [x][y] the length of the longest common subsequence of a[x:] and b[y:].
func commonLengths(a, b []string) [][]int32 {
	common := make([][]int32, len(a)+1)
	for x := range common {
		common[x] = make([]int32, len(b)+1)
	}

	for x, line := range slices.Backward(a) {
		for y, other := range slices.Backward(b) {
			if line == other {
				common[x][y] = common[x+1][y+1] + 1
			} else {
				common[x][y] = max(common[x+1][y], common[x][y+1])
			}
		}
	}

	return common
}

// lineOp is a changed line: its sign, its text, where in a it stands and whether an unchanged line came before it.
type lineOp struct {
	sign, text string
	at         int
	apart      bool
}

// changedLines walks a longest common subsequence of a and b; past diffCells every line counts as changed, in one hunk.
func changedLines(a, b []string) []lineOp {
	var out []lineOp

	i, j := 0, 0
	apart := false
	add := func(sign, text string, at int) {
		out = append(out, lineOp{sign, text, at, apart})
		apart = false
	}

	if len(a)*len(b) <= diffCells {
		common := commonLengths(a, b)

		for i < len(a) && j < len(b) {
			switch {
			case a[i] == b[j]:
				i, j = i+1, j+1
				apart = len(out) > 0
			case common[i+1][j] >= common[i][j+1]:
				add("-", a[i], i)
				i++
			default:
				add("+", b[j], i)
				j++
			}
		}
	}

	for ; i < len(a); i++ {
		add("-", a[i], i)
	}

	for ; j < len(b); j++ {
		add("+", b[j], i)
	}

	return out
}
