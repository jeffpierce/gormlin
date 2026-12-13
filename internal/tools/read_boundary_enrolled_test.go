package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A saved sign-in file the credential authority has enrolled is refused
// wherever it is, even inside the project folder and even when the config no
// longer names it; when the enrolled list cannot be read nothing is read.
func TestProjectReadRefusesEveryEnrolledSignInFile(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	saved, ordinary := filepath.Join(project, "auth.json"), filepath.Join(project, "notes.txt")
	for _, path := range []string{saved, ordinary} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	enrolled := NewReadBoundary([]string{project}, nil, CredentialSources{
		EnrolledFiles: func() ([]string, error) { return []string{saved}, nil }})
	if verdict := enrolled.Check(saved); verdict.Allowed || verdict.PathClass != ReadPathCloudCredentials {
		t.Fatalf("enrolled sign-in file inside the project: %+v", verdict)
	}
	if verdict := enrolled.Check(ordinary); !verdict.Allowed {
		t.Fatalf("ordinary file beside it: %+v", verdict)
	}

	unknown := NewReadBoundary([]string{project}, nil, CredentialSources{
		EnrolledFiles: func() ([]string, error) { return nil, errors.New("authority_closed") }})
	verdict := unknown.Check(ordinary)
	if verdict.Allowed || !strings.Contains(verdict.Cause, "authority_closed") || !strings.Contains(verdict.Reason, "saved sign-in files") {
		t.Fatalf("read while the enrolled list is unreadable: %+v", verdict)
	}
	if file, refused, err := unknown.Open(ordinary); file != nil || refused.Allowed || err != nil {
		t.Fatalf("open while the enrolled list is unreadable: file=%v verdict=%+v err=%v", file, refused, err)
	}
}
