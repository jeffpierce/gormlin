package readsnap

import (
	"errors"
	"testing"
)

// An Invalidate that lands between a read's Epoch capture and its Put makes
// the Put refuse with the invalidation's reason; epoch 0 stays unchecked, a
// capture after the invalidation stores, and other owners are unaffected.
func TestPutRefusesEpochCapturedBeforeInvalidate(t *testing.T) {
	s := New(Options{})
	epoch := s.Epoch()
	other := s.Epoch()
	s.Invalidate("tab:1", ReasonNavigated)
	_, err := s.PutText(PutRequest{Owner: "tab:1", Kind: "read_page.text", Epoch: epoch}, "old document")
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != CodeCursorStale || refusal.Reason != string(ReasonNavigated) {
		t.Fatalf("raced put: %v", err)
	}
	if _, err := s.PutText(PutRequest{Owner: "tab:2", Kind: "read_page.text", Epoch: other}, "x"); err != nil {
		t.Fatalf("other owner refused: %v", err)
	}
	if _, err := s.PutText(PutRequest{Owner: "tab:1", Kind: "read_page.text"}, "x"); err != nil {
		t.Fatalf("unchecked put refused: %v", err)
	}
	if _, err := s.PutText(PutRequest{Owner: "tab:1", Kind: "read_page.text", Epoch: s.Epoch()}, "new document"); err != nil {
		t.Fatalf("put captured after the invalidation refused: %v", err)
	}
	s.Invalidate("tab:1", ReasonClosed)
	_, err = s.PutItems(PutRequest{Owner: "tab:1", Kind: "read_accessibility_tree", Epoch: epoch}, nil)
	if !errors.As(err, &refusal) || refusal.Reason != string(ReasonClosed) {
		t.Fatalf("closed owner: %v", err)
	}
}

// When the mark map is cleared, reads captured before the clear are refused
// (reason unknown), never served; reads captured after it store.
func TestEpochFloorRefusesConservatively(t *testing.T) {
	s := New(Options{})
	before := s.Epoch()
	for i := 0; i <= maxEpochMarks; i++ {
		s.Invalidate("tab:x"+string(rune('a'+i%26))+string(rune(i)), ReasonNavigated)
	}
	_, err := s.PutText(PutRequest{Owner: "tab:never-invalidated", Kind: "k", Epoch: before}, "x")
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Reason != string(ReasonUnknown) {
		t.Fatalf("pre-floor capture: %v", err)
	}
	if _, err := s.PutText(PutRequest{Owner: "tab:never-invalidated", Kind: "k", Epoch: s.Epoch()}, "x"); err != nil {
		t.Fatalf("post-floor capture: %v", err)
	}
}
