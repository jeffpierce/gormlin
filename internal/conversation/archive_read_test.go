package conversation

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An archive that cannot be opened must be reported as itself, not as "the conversation is missing": before
// fromArchive, both historical reads dropped the archive failure and returned the live "missing" error.
func TestFromArchiveReportsAnUnopenableArchiveAsItself(t *testing.T) {
	missing := seam.TypedError{Code: seam.CodeConversationMissing}
	broken := errors.New("transcript files unreadable")
	_, err := fromArchive("", error(missing), func() (*TranscriptFiles, error) { return nil, broken },
		func(*TranscriptFiles) (string, error) { t.Fatal("read ran without an archive view"); return "", nil })
	if !errors.Is(err, broken) {
		t.Fatalf("error = %v, want it to carry the archive cause", err)
	}
	if isConversationMissing(err) {
		t.Fatalf("error = %v reads as conversation missing; the archive failure was masked", err)
	}
}

// A live read that is not "missing" never touches the archive.
func TestFromArchiveLeavesOtherLiveOutcomesAlone(t *testing.T) {
	other := errors.New("permission denied")
	called := false
	_, err := fromArchive("", other, func() (*TranscriptFiles, error) { called = true; return nil, nil },
		func(*TranscriptFiles) (string, error) { called = true; return "", nil })
	if !errors.Is(err, other) || called {
		t.Fatalf("error = %v, archive consulted = %v; want the live error and no archive read", err, called)
	}
}
