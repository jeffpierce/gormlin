package filestore

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// boundTestLimit stands in for MaxFileBytes so these tests reach the bound without writing 256 MiB.
const boundTestLimit = 4 << 10

// padded is a value whose indented JSON is exactly want bytes long.
func padded(t *testing.T, want int) map[string]string {
	t.Helper()
	empty, err := json.MarshalIndent(map[string]string{"pad": ""}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	v := map[string]string{"pad": strings.Repeat("x", want-len(empty))}
	if got, _ := json.MarshalIndent(v, "", "  "); len(got) != want {
		t.Fatalf("padded body is %d bytes, want %d", len(got), want)
	}
	return v
}

// WriteJSON ends the file with a newline, so the bound it checks is the body plus that newline: a body of exactly
// the bound (the largest the old check accepted) would be a file one byte over, which ReadJSON refuses. It is refused
// at write with the real on-disk size, nothing is left behind, and the old file stays. A body one byte under is a
// file of exactly the bound, and it reads back.
func TestWriteJSONNeverWritesAFileReadJSONRefuses(t *testing.T) {
	t.Cleanup(SetFileBoundForTest(boundTestLimit))
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	const rel = "a/doc.json"
	if err := s.WriteJSON(rel, map[string]string{"pad": "old"}); err != nil {
		t.Fatal(err)
	}

	err = s.WriteJSON(rel, padded(t, boundTestLimit))
	var got map[string]string
	if err == nil {
		// Written: then it must read back.
		if readErr := s.ReadJSON(rel, &got); readErr != nil {
			t.Fatalf("a body of exactly the old accepted maximum (%d bytes) was written and its reader refuses it: %v", boundTestLimit, readErr)
		}
	} else {
		var bound *FileBoundError
		if !errors.As(err, &bound) || !errors.Is(err, ErrOverFileBound) {
			t.Fatalf("refusal is not a typed size refusal: %T %v", err, err)
		}
		if bound.File != rel || bound.Bytes != boundTestLimit+1 || bound.Bound != boundTestLimit || bound.Read {
			t.Fatalf("refusal names %+v, want %s at %d bytes over %d", *bound, rel, boundTestLimit+1, boundTestLimit)
		}
		if !strings.Contains(err.Error(), "4097 bytes on disk") || !strings.Contains(err.Error(), "4096-byte file bound") {
			t.Fatalf("refusal text does not carry the measured size and the bound: %v", err)
		}
		if readErr := s.ReadJSON(rel, &got); readErr != nil || got["pad"] != "old" {
			t.Fatalf("refused write changed the old file: %v %v", got, readErr)
		}
		entries, _ := os.ReadDir(filepath.Join(s.Root(), "a"))
		if len(entries) != 1 {
			t.Fatalf("refused write left files behind: %v", entries)
		}
	}

	if err := s.WriteJSON(rel, padded(t, boundTestLimit-1)); err != nil {
		t.Fatalf("a body whose file is exactly the bound was refused: %v", err)
	}
	if info, err := os.Stat(filepath.Join(s.Root(), "a", "doc.json")); err != nil || info.Size() != boundTestLimit {
		t.Fatalf("file at the bound: %v %v", info, err)
	}
	if err := s.ReadJSON(rel, &got); err != nil {
		t.Fatalf("a file of exactly the bound does not read back: %v", err)
	}
}

// PrepareJSON is the same check: the size it records is the file on disk, and a refusal comes before any temp file.
func TestPrepareJSONRefusesTheBodyWhoseFileIsOverTheBound(t *testing.T) {
	t.Cleanup(SetFileBoundForTest(boundTestLimit))
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.PrepareJSON("b/doc.json", padded(t, boundTestLimit))
	if err == nil {
		prepared.Discard()
		t.Fatalf("PrepareJSON accepted a %d-byte body, a %d-byte file, over the %d-byte bound", boundTestLimit, boundTestLimit+1, boundTestLimit)
	}
	if !errors.Is(err, ErrOverFileBound) {
		t.Fatalf("refusal is not a typed size refusal: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Root(), "b")); len(entries) != 0 {
		t.Fatalf("refused prepare left files behind: %v", entries)
	}
	prepared, err = s.PrepareJSON("b/doc.json", padded(t, boundTestLimit-1))
	if err != nil {
		t.Fatal(err)
	}
	if prepared.size != boundTestLimit {
		t.Fatalf("prepared size %d, want the file's %d bytes", prepared.size, boundTestLimit)
	}
	prepared.Discard()
}

// ReadJSON's refusal of a file over the bound is the same typed error.
func TestReadJSONRefusalIsTyped(t *testing.T) {
	t.Cleanup(SetFileBoundForTest(boundTestLimit))
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Root(), "big.json")
	if err := os.WriteFile(path, []byte(`"`+strings.Repeat("x", boundTestLimit)+`"`), 0o600); err != nil {
		t.Fatal(err)
	}
	var v string
	err = s.ReadJSON("big.json", &v)
	var bound *FileBoundError
	if !errors.As(err, &bound) || !bound.Read || bound.Bound != boundTestLimit || bound.Bytes != boundTestLimit+1 {
		t.Fatalf("read refusal: %T %v", err, err)
	}
}
