package routing

import (
	"regexp"
	"strconv"
	"strings"
)

// ModelName is a listed model ID read the way the tier map names models:
//   - Name is the canonical name: host prefix and suffix stripped (OpenRouter
//     "vendor/", Fireworks "accounts/<x>/models/", an Ollama or OpenRouter
//     ":tag"), a trailing snapshot date dropped ("-20251001", "-0731"),
//     lowercased, and dash-joined version numbers written with dots
//     ("claude-opus-4-5" is "claude-opus-4.5", as OpenRouter writes it).
//   - Family is Name with each version replaced by * and a trailing * dropped
//     ("claude-opus-4.5" is "claude-opus", "deepseek-v4.1-flash" is
//     "deepseek-v*-flash", "kimi-k3" is "kimi-k*"); it is what "newer
//     version" compares within.
//   - Version is those numbers in order; HostVendor is the maker an
//     aggregator's prefix names.
type ModelName struct {
	Name       string
	Family     string
	Version    []int
	HostVendor string
}

var (
	snapshotDate  = regexp.MustCompile(`-(\d{8}|\d{4}-\d{2}-\d{2}|\d{4})$`)
	versionNumber = regexp.MustCompile(`^\d+(\.\d+)*$`)
	// taggedVersion is a version written onto a name token: "v4.1", "k3", "qwen3.8".
	taggedVersion = regexp.MustCompile(`^([a-z]+)(\d+(?:\.\d+)*)$`)
)

// ParseModel reads one model ID.
func ParseModel(id string) ModelName {
	var out ModelName
	id = strings.ToLower(strings.TrimSpace(id))
	if parts := strings.Split(id, "/"); len(parts) > 1 {
		if parts[0] != "accounts" {
			out.HostVendor = strings.TrimPrefix(parts[0], "~") // OpenRouter's "~vendor/x-latest" aliases
		}
		id = parts[len(parts)-1]
	}
	if cut := strings.IndexByte(id, ':'); cut >= 0 {
		id = id[:cut]
	}
	id = snapshotDate.ReplaceAllString(id, "")
	var name, family []string
	prevNumber := false
	for _, token := range strings.Split(id, "-") {
		switch m := taggedVersion.FindStringSubmatch(token); {
		case versionNumber.MatchString(token):
			out.Version = append(out.Version, numbers(token)...)
			if prevNumber {
				name[len(name)-1] += "." + token
				continue
			}
			name, family, prevNumber = append(name, token), append(family, "*"), true
			continue
		case m != nil:
			out.Version = append(out.Version, numbers(m[2])...)
			family = append(family, m[1]+"*")
		default:
			family = append(family, token)
		}
		name, prevNumber = append(name, token), false
	}
	for len(family) > 0 && family[len(family)-1] == "*" {
		family = family[:len(family)-1]
	}
	out.Name, out.Family = strings.Join(name, "-"), strings.Join(family, "-")
	return out
}

func numbers(dotted string) []int {
	var out []int
	for _, part := range strings.Split(dotted, ".") {
		n, _ := strconv.Atoi(part)
		out = append(out, n)
	}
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
