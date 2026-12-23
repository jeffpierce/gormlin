package fs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resultMap(t *testing.T, content string) map[string]interface{} {
	t.Helper()
	var result map[string]interface{}
	if err := json.Unmarshal([]byte(content), &result); err != nil {
		t.Fatalf("unmarshal result: %v; content=%q", err, content)
	}
	return result
}

func TestListBraceAlternativesAndBareBasenameSearchSubdirectories(t *testing.T) {
	directory := t.TempDir()
	for name, body := range map[string]string{
		filepath.Join(directory, "CLAUDE.md"):                                 "root",
		filepath.Join(directory, "internal", "tools", "AGENTS.md"):            "nested",
		filepath.Join(directory, "internal", "tools", "execution_context.go"): "nested",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	braced, err := List(context.Background(), map[string]interface{}{"pattern": "{CLAUDE.md,AGENTS.md}", "directory": directory})
	if err != nil {
		t.Fatal(err)
	}
	if got := int(resultMap(t, braced.Content)["count"].(float64)); got != 2 {
		t.Fatalf("brace alternatives matched %d files, want 2: %s", got, braced.Content)
	}
	bare, err := List(context.Background(), map[string]interface{}{"pattern": "execution_context.go", "directory": filepath.Join(directory, "internal")})
	if err != nil {
		t.Fatal(err)
	}
	if got := int(resultMap(t, bare.Content)["count"].(float64)); got != 1 {
		t.Fatalf("bare basename matched %d files, want 1: %s", got, bare.Content)
	}
}

func TestListAbsentPathIsCleanAndMalformedPatternNamesPatternCause(t *testing.T) {
	directory := t.TempDir()
	missing, err := List(context.Background(), map[string]interface{}{"pattern": "does-not-exist.txt", "directory": directory})
	if err != nil {
		t.Fatal(err)
	}
	decoded := resultMap(t, missing.Content)
	if decoded["count"] != float64(0) || decoded["complete"] != true || decoded["omitted"] != nil {
		t.Fatalf("absent file should be a clean zero result: %v", decoded)
	}
	_, err = List(context.Background(), map[string]interface{}{"pattern": "[", "directory": directory})
	if err == nil || !strings.Contains(err.Error(), "invalid pattern") {
		t.Fatalf("malformed glob should name invalid pattern, got %v", err)
	}
	_, err = List(context.Background(), map[string]interface{}{"pattern": "{one,two", "directory": directory})
	if err == nil || !strings.Contains(err.Error(), "brace groups must be closed") {
		t.Fatalf("malformed brace pattern should name brace syntax, got %v", err)
	}
}

// GORM-155: an absolute pattern must remain absolute. Joining it to directory
// created a hybrid path and returned a false clean zero.
func TestListAbsolutePatternIsNotJoinedToDirectory(t *testing.T) {
	directory := t.TempDir()
	other := t.TempDir()
	want := filepath.Join(other, "hit.go")
	if err := os.WriteFile(want, []byte("package hit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := List(context.Background(), map[string]interface{}{
		"pattern":   want,
		"directory": directory,
	})
	if err != nil {
		t.Fatalf("List returned error: %v", err)
	}
	decoded := resultMap(t, result.Content)
	if got := int(decoded["count"].(float64)); got != 1 {
		t.Fatalf("count = %d, want 1; result=%v", got, decoded)
	}
	if decoded["complete"] != true {
		t.Fatalf("complete = %v, want true; result=%v", decoded["complete"], decoded)
	}
}

// GORM-155: traversal changes the effective glob root. The implementation
// must evaluate and walk that root, rather than policing directory and then
// silently reading a different (hybrid) expression.
func TestListTraversalPatternRelocatesEffectiveRoot(t *testing.T) {
	parent := t.TempDir()
	directory := filepath.Join(parent, "inside")
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "hit.go"), []byte("package hit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := List(context.Background(), map[string]interface{}{
		"pattern":   "../outside/*.go",
		"directory": directory,
	})
	if err != nil {
		t.Fatalf("List returned error: %v", err)
	}
	decoded := resultMap(t, result.Content)
	if got := int(decoded["count"].(float64)); got != 1 {
		t.Fatalf("count = %d, want 1; result=%v", got, decoded)
	}
}

func TestSearchRegexAlternationMatchesBothBranches(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "values.txt")
	if err := os.WriteFile(file, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := Search(context.Background(), map[string]interface{}{
		"pattern":   "a|b",
		"directory": directory,
	})
	if err != nil {
		t.Fatalf("Search returned error: %v", err)
	}
	decoded := resultMap(t, result.Content)
	if got := int(decoded["count"].(float64)); got != 2 {
		t.Fatalf("count = %d, want 2; result=%v", got, decoded)
	}
}
