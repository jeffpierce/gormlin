package sso

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type emptySection struct{}

func (emptySection) Read(string, any) (bool, error) { return false, nil }
func (emptySection) Write(string, any) error        { return nil }

// With no re-read on a clock, the secure policy is current while the settings
// files watch keeps confirming the files unchanged, and refused once that
// confirmation stops: a stalled watch cannot keep a permissive policy.
func TestPolicyIsCurrentOnlyWhileTheFilesWatchConfirmsIt(t *testing.T) {
	s := NewStore(emptySection{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	read := *s.snapshot.Load()
	read.observed = time.Now().Add(-10 * time.Second)
	s.snapshot.Store(&read)
	if _, err := s.Policy(); err == nil || !strings.Contains(err.Error(), "overdue") {
		t.Fatalf("an old snapshot with no watch: %v", err)
	}
	checked := time.Now()
	s.FollowFiles(func() time.Time { return checked })
	if _, err := s.Policy(); err != nil {
		t.Fatalf("a snapshot the watch just confirmed: %v", err)
	}
	checked = time.Now().Add(-10 * time.Second)
	if _, err := s.Policy(); err == nil || !strings.Contains(err.Error(), "overdue") {
		t.Fatalf("a snapshot the watch stopped confirming: %v", err)
	}
}
