//go:build !windows

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Past its limit the comparison refuses with a typed cause; a link made after
// the call's index was built is still found.
func TestHardLinkComparisonLimitAndLateLink(t *testing.T) {
	base := t.TempDir()
	home, project := filepath.Join(base, "home"), filepath.Join(base, "project")
	t.Setenv("HOME", home)
	key := filepath.Join(home, ".ssh", "id_test")
	for _, path := range []string{key, filepath.Join(project, "a")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(from, to string) string {
		t.Helper()
		to = filepath.Join(project, to)
		if err := os.Link(from, to); err != nil {
			t.Fatal(err)
		}
		return to
	}
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})
	ordinary := link(filepath.Join(project, "a"), "b")
	file, verdict, err := b.Open(ordinary)
	if file == nil {
		t.Fatalf("ordinary file with two names: %+v %v", verdict, err)
	}
	file.Close()
	if file, verdict, _ = b.Open(link(key, "late")); file != nil || verdict.PathClass != ReadPathSSHKeys {
		t.Fatalf("a link made after the index was built: opened=%t %+v", file != nil, verdict)
	}

	limit := maxCredentialEntries
	defer func() { maxCredentialEntries = limit }()
	maxCredentialEntries = 1
	b = b.Renewed()
	file, verdict, err = b.Open(ordinary)
	if file != nil || err != nil || verdict.PathClass != ReadPathHardLinkUnproven || !strings.Contains(verdict.Cause, "limit (1 entries") {
		t.Fatalf("past the limit: opened=%t %+v %v", file != nil, verdict, err)
	}
	if text := verdict.RefusalText("fs"); !strings.Contains(text, ordinary) || !strings.Contains(text, ReadRuleCredential) || !strings.Contains(text, "separate copy") {
		t.Fatalf("refusal: %s", text)
	}
	// A file with one name never pays for the comparison.
	if file, verdict, err = b.Open(filepath.Join(home, "..", "project")); file == nil {
		t.Fatalf("a folder was compared: %+v %v", verdict, err)
	}
	file.Close()
}
