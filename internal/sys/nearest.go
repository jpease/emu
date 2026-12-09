package sys

// Nearest is the entry of names nearest to name, or "" when none is close: within one edit for a short name, two for
// a longer one. A swap of two neighbours counts as one edit.
func Nearest(name string, names []string) string {
	limit := 2
	if len(name) < 4 {
		limit = 1
	}
	best, bestD := "", limit+1
	for _, n := range names {
		if d := EditDistance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

// EditDistance is the optimal string alignment distance of a and b: insertions, deletions, substitutions and swaps
// of neighbours.
func EditDistance(a, b string) int {
	prev2, prev, cur := make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}
