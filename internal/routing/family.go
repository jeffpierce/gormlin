package routing

import (
	"regexp"
	"strconv"
	"strings"
)

// ModelName is a listed model ID read the way the tier map names families:
// Family is the ID with its host prefix or suffix stripped, lowercased, and
// each run of version numbers replaced by * (a trailing * dropped), Version
// those numbers in order, and HostVendor the maker an aggregator's prefix
// names (OpenRouter's "anthropic/").
type ModelName struct {
	Family     string
	Version    []int
	HostVendor string
}

var (
	snapshotDate  = regexp.MustCompile(`-(\d{8}|\d{4}-\d{2}-\d{2})$`)
	versionNumber = regexp.MustCompile(`^\d+(\.\d+)*$`)
)

// ParseModel reads one model ID. Host forms stripped: OpenRouter
// "vendor/model", Fireworks "accounts/<x>/models/model", an Ollama ":tag",
// and a trailing snapshot date ("-20251001").
func ParseModel(id string) ModelName {
	var out ModelName
	id = strings.ToLower(strings.TrimSpace(id))
	if parts := strings.Split(id, "/"); len(parts) > 1 {
		if parts[0] != "accounts" {
			out.HostVendor = parts[0]
		}
		id = parts[len(parts)-1]
	}
	if cut := strings.IndexByte(id, ':'); cut >= 0 {
		id = id[:cut]
	}
	id = snapshotDate.ReplaceAllString(id, "")
	var family []string
	inVersion := false
	for _, token := range strings.Split(id, "-") {
		if versionNumber.MatchString(token) {
			for _, part := range strings.Split(token, ".") {
				n, _ := strconv.Atoi(part)
				out.Version = append(out.Version, n)
			}
			if !inVersion {
				family = append(family, "*")
			}
			inVersion = true
			continue
		}
		inVersion = false
		family = append(family, token)
	}
	for len(family) > 0 && family[len(family)-1] == "*" {
		family = family[:len(family)-1]
	}
	out.Family = strings.Join(family, "-")
	return out
}

// newerVersion reports whether a is a later version than b (missing parts are 0).
func newerVersion(a, b []int) bool {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// versionText is "5.5" for [5 5].
func versionText(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}
