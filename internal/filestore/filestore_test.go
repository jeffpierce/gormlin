package filestore

import (
	"os"
	"path/filepath"
	"testing"
)

// A crash mid-append leaves a line with no newline. The next append must cut
// it off, and readers must see only complete lines (shared contract for every
// JSONL file under the data root).
func TestAppendAfterTornLineKeepsOnlyCompleteLines(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendJSONL("log/a.jsonl", map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	path, _ := s.Path("log/a.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"n":`)
	_ = f.Close()
	if err := s.AppendJSONL("log/a.jsonl", map[string]int{"n": 2}); err != nil {
		t.Fatal(err)
	}
	var lines []string
	if err := s.ReadJSONL("log/a.jsonl", func(line []byte) error { lines = append(lines, string(line)); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0] != `{"n":1}` || lines[1] != `{"n":2}` {
		t.Fatalf("lines = %q", lines)
	}
}

func TestWriteJSONReplacesWholeFileAndRefusesEscape(t *testing.T) {
	root := t.TempDir()
	s, _ := New(root, nil)
	if err := s.WriteJSON("settings.json", map[string]string{"a": "1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteJSON("settings.json", map[string]string{"b": "2"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := s.ReadJSON("settings.json", &got); err != nil || got["b"] != "2" || got["a"] != "" {
		t.Fatalf("got %v, %v", got, err)
	}
	if names, _ := s.List(".", ".tmp"); len(names) != 0 {
		t.Fatalf("temp files left: %v", names)
	}
	if err := s.WriteJSON(filepath.Join("..", "x.json"), 1); err == nil {
		t.Fatal("a path outside the data root was accepted")
	}
}
