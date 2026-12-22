package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The profile keeps the folders above a protected place at their names, closes
// a place that is not there yet, and gives no terminal. No test runs it: that
// needs a Mac.
func TestSeatbeltKeepsProtectedPlacesInPlace(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "secrets", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	secret, later, vendor := filepath.Join(root, "secrets", "deep", "sa.json"), filepath.Join(root, "La.ter", "x", "sa.json"), filepath.Join(root, "vendor")
	if err := os.WriteFile(secret, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(vendor, 0o700); err != nil {
		t.Fatal(err)
	}
	launch := launchSpec{workspace: root, temp: "/private/temp", cache: "/cache", project: &projectLaunch{
		denied: []seam.ProjectDeniedPath{{Path: secret, Class: "cloud"}, {Path: later, Class: "cloud"}}, noWrite: []string{vendor}}}
	profile := sbplProfile(launch)
	last := -1
	for _, rule := range []string{
		"(allow file-write* (subpath " + sbplQuote(root) + ")",
		"(deny file-write* (subpath " + sbplQuote(vendor) + "))",
		"(deny file-write-unlink (literal " + sbplQuote(filepath.Join(root, "secrets")) + "))",
		"(deny file-write-unlink (literal " + sbplQuote(filepath.Join(root, "secrets", "deep")) + "))",
		"(deny file* (subpath " + sbplQuote(secret) + "))",
		"(deny file* (subpath " + sbplQuote(filepath.Join(root, "La.ter")) + ") (regex #\"^",
		"(deny file* (regex #\"^/dev/tty\"))",
	} {
		at := strings.Index(profile, rule)
		if at <= last {
			t.Errorf("%s is missing or out of order in\n%s", rule, profile)
		}
		last = at
	}
	for _, full := range []bool{false, true} {
		older := sbplProfile(launchSpec{full: full, workspace: root, temp: "/private/temp", cache: "/cache"})
		if !strings.HasSuffix(older, "(deny file* (regex #\"^/dev/tty\"))\n") || strings.Contains(older, "(literal \"/dev/tty\")") {
			t.Errorf("full=%v leaves the terminal open:\n%s", full, older)
		}
	}
	pattern := strings.TrimSuffix(strings.TrimPrefix(sbplAnyCase("/p/a+b/La.ter"), " (regex #\""), "\")")
	matcher := regexp.MustCompile(pattern)
	for path, want := range map[string]bool{"/p/a+b/La.ter": true, "/p/a+b/LA.TER/x": true, "/p/a+b/la.terrace": false, "/p/a+b/laxter": false, "/p/aab/La.ter": false} {
		if matcher.MatchString(path) != want {
			t.Errorf("%s matches %s: want %v", pattern, path, want)
		}
	}
}
