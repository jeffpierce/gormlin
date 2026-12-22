package sandbox

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// linkFixture is a project with a protected folder s and one file k in it.
func linkFixture(t *testing.T) (project, base string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project = filepath.Join(base, "project")
	writeFixture(t, filepath.Join(project, "s", "k"))
	return project, base
}

func writeFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func refusalCause(t *testing.T, reach Reach, denied ...string) string {
	t.Helper()
	var places []seam.ProjectDeniedPath
	for _, path := range denied {
		places = append(places, seam.ProjectDeniedPath{Path: path, Class: "test"})
	}
	err := RefuseOtherNames(slog.Default(), places, nil, reach)
	var refusal *LinkRefusal
	if err != nil && !errors.As(err, &refusal) {
		t.Fatal(err)
	}
	if refusal == nil {
		return ""
	}
	t.Log(refusal.Message)
	return refusal.Cause
}

// Past its limit the check refuses in its own words. A large place outside
// what commands may read does not end Project mode when nothing there can be a
// name of a file in it.
func TestOtherNamesLimit(t *testing.T) {
	limit := maxLinkEntries
	defer func() { maxLinkEntries = limit }()
	project, base := linkFixture(t)
	large := filepath.Join(base, "large")
	for i := range 40 {
		writeFixture(t, filepath.Join(large, strconv.Itoa(i)))
	}
	reach := Reach{Write: []string{project}}
	maxLinkEntries = 20
	if cause := refusalCause(t, reach, filepath.Join(project, "s"), large); cause != "" {
		t.Errorf("a large place out of reach: %s", cause)
	}
	alias := filepath.Join(project, "alias")
	if err := os.Link(filepath.Join(large, "39"), alias); err != nil {
		t.Fatal(err)
	}
	if cause := refusalCause(t, reach, large); cause == "" {
		t.Error("a name of a file in a large place was let through")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(project, "inside")
	if err := os.Rename(large, inside); err != nil {
		t.Fatal(err)
	}
	want := "protected_places_too_large"
	if runtime.GOOS == "windows" {
		want = "" // only what commands may read is walked there
	}
	if cause := refusalCause(t, reach, inside); cause != want {
		t.Errorf("a large protected folder in the project: %q, want %q", cause, want)
	}
	if cause := refusalCause(t, reach, filepath.Join(project, "s")); runtime.GOOS == "windows" && cause != "readable_folders_too_large" {
		t.Errorf("a large project: %q", cause)
	}
}

// A folder commands may write stays open inside a closed one, so a name there
// is in reach.
func TestOtherNamesInOwnFolderBelowAClosedOne(t *testing.T) {
	project, base := linkFixture(t)
	home := filepath.Join(base, "home")
	cache := filepath.Join(home, "cache")
	writeFixture(t, filepath.Join(home, "token"))
	writeFixture(t, filepath.Join(cache, "own"))
	reach := Reach{Write: []string{project, cache}}
	if err := os.Link(filepath.Join(cache, "own"), filepath.Join(project, "own")); err != nil {
		t.Fatal(err)
	}
	if cause := refusalCause(t, reach, home); cause != "" {
		t.Errorf("an open file with two names: %s", cause)
	}
	if err := os.Link(filepath.Join(home, "token"), filepath.Join(cache, "alias")); err != nil {
		t.Fatal(err)
	}
	if cause := refusalCause(t, reach, home); cause != "protected_file_has_other_name" {
		t.Errorf("a name in the cache: %q", cause)
	}
}

// A rule can keep a file only from being written. Another name in the project
// undoes that; one in an added folder, which commands only read, does not.
func TestOtherNamesOfAFileARuleKeepsFromBeingWritten(t *testing.T) {
	project, base := linkFixture(t)
	kept, added := filepath.Join(project, "s"), filepath.Join(base, "added")
	writeFixture(t, filepath.Join(added, "x"))
	reach := Reach{Write: []string{project}, Added: []string{added}}
	check := func() error { return RefuseOtherNames(slog.Default(), nil, []string{kept}, reach) }
	if err := os.Link(filepath.Join(kept, "k"), filepath.Join(added, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil {
		t.Errorf("a name in an added folder: %v", err)
	}
	if err := os.Link(filepath.Join(kept, "k"), filepath.Join(project, "alias")); err != nil {
		t.Fatal(err)
	}
	var refusal *LinkRefusal
	if err := check(); !errors.As(err, &refusal) || refusal.Cause != "protected_file_has_other_name" || !strings.Contains(refusal.Message, "could write it") {
		t.Errorf("a name in the project: %v", err)
	}
}
