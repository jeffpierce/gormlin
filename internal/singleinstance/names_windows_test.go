package singleinstance

import (
	"strings"
	"testing"
)

// Windows opens one directory under several spellings. Two spellings producing
// two primaries would put two hosts on one data root. These spellings require the
// Windows filepath implementation; Unix treats backslashes as filename bytes.
func TestRootKeyFoldsEquivalentSpellings(t *testing.T) {
	want := RootKey(`C:\Users\someone\.gormlin-clean`)
	for _, spelling := range []string{
		`c:\users\someone\.gormlin-clean`,
		`C:\Users\someone\.gormlin-clean\`,
		`C:\Users\someone\foo\..\.gormlin-clean`,
		`  C:\Users\someone\.gormlin-clean  `,
	} {
		if got := RootKey(spelling); got != want {
			t.Fatalf("RootKey(%q) = %q, want %q", spelling, got, want)
		}
	}
}

// The names are a cross-process contract and a safety boundary at once. A
// collision would let one host's activation reach a process that owns entirely
// different state - including another application that happens to be running -
// so the data root has to be inside both names and two roots must never agree.
func TestNamesEmbedTheDataRootAndStayDistinct(t *testing.T) {
	clean := NamesFor(`C:\Users\someone\.gormlin-clean`)
	other := NamesFor(`C:\Users\someone\.gormlin`)
	if clean.Key == other.Key {
		t.Fatalf("two data roots share the key %q", clean.Key)
	}
	if clean.Mutex == other.Mutex || clean.Pipe == other.Pipe {
		t.Fatalf("two data roots share an OS object name: %q / %q", clean.Mutex, clean.Pipe)
	}
	for _, name := range []string{clean.Mutex, clean.Pipe} {
		if !strings.Contains(name, clean.Key) {
			t.Fatalf("%q does not carry the data-root key", name)
		}
	}
	if !strings.HasPrefix(clean.Mutex, `Local\`) {
		t.Fatalf("mutex %q is not session-local; a global name reaches other sessions", clean.Mutex)
	}
	if !strings.HasPrefix(clean.Pipe, `\\.\pipe\`) {
		t.Fatalf("pipe %q is not a local pipe name", clean.Pipe)
	}
}

// The key is a digest, never a truncation: a truncated long path would collide
// with every sibling directory under it.
func TestRootKeyIsADigestNotATruncation(t *testing.T) {
	base := `C:\Users\someone\a\very\long\data\root\path\that\keeps\going`
	first, second := RootKey(base+`\one`), RootKey(base+`\two`)
	if first == second {
		t.Fatal("two long roots sharing a prefix produced one key")
	}
	if strings.Contains(first, "Users") || len(first) != 16 {
		t.Fatalf("key %q is not a bounded digest", first)
	}
}
