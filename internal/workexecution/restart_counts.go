package workexecution

import (
	"fmt"
	"sort"
	"strings"
)

// countTotal adds up a breakdown of counts.
func countTotal(counts map[string]int) int {
	total := 0
	for _, n := range counts {
		total += n
	}
	return total
}

// countText writes a breakdown as name=count pairs in name order, so the same
// counts always read the same in the log.
func countText(counts map[string]int) string {
	names := make([]string, 0, len(counts))
	for name, n := range counts {
		if n > 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s=%d", name, counts[name])
	}
	return strings.Join(parts, ",")
}
