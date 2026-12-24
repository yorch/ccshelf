package names

import (
	"slices"
	"strings"
)

// Nearest returns the candidate that name most likely means, or "" when none is
// close. A candidate is close when at most a quarter of the characters differ
// (at least 1 and at most 3 edits). Upper and lower case count as equal. For
// equal distances the first candidate in sorted order wins.
func Nearest(name string, candidates []string) string {
	return nearest(name, candidates, distance)
}

// NearestPluginID is Nearest for plugin ids. The name and the marketplace must
// each be close, so that the length of one does not hide a difference in the
// other.
func NearestPluginID(id string, candidates []string) string {
	return nearest(id, candidates, func(a, b string) int {
		aName, aMkt, _ := strings.Cut(a, "@")
		bName, bMkt, _ := strings.Cut(b, "@")
		n, m := distance(aName, bName), distance(aMkt, bMkt)
		if n < 0 || m < 0 {
			return -1
		}
		return n + m
	})
}

func nearest(name string, candidates []string, dist func(a, b string) int) string {
	best, at := "", -1
	for _, c := range slices.Sorted(slices.Values(candidates)) {
		if d := dist(name, c); c != name && d >= 0 && (at < 0 || d < at) {
			best, at = c, d
		}
	}
	return best
}

// distance returns the number of single edits (insert, delete, replace, or
// swap two neighbors) between a and b, or -1 when it is above the limit for a.
func distance(a, b string) int {
	x, y := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	limit := min(max(len(x)/4, 1), 3)
	if len(x)-len(y) > limit || len(y)-len(x) > limit {
		return -1
	}
	// Three rows of the edit matrix: the current one and the two before it.
	var before []int
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(x); i++ {
		next := make([]int, len(y)+1)
		next[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			next[j] = min(row[j]+1, next[j-1]+1, row[j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				next[j] = min(next[j], before[j-2]+1)
			}
		}
		before, row = row, next
	}
	if row[len(y)] > limit {
		return -1
	}
	return row[len(y)]
}
