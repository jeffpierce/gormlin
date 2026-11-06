package systemone

import (
	"strconv"
	"strings"
)

// versionAtLeast compares dotted release versions ("0.40.4"); a pre-release
// or build suffix ("0.40.4-rc1") is ignored. An unreadable version is too old.
func versionAtLeast(have, want string) bool {
	a, okA := versionParts(have)
	b, okB := versionParts(want)
	if !okA || !okB {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return true
}

func versionParts(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if cut := strings.IndexAny(v, "-+ "); cut >= 0 {
		v = v[:cut]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
