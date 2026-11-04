package sso

import (
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type secureSink struct{ moved atomic.Int32 }

func (s *secureSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicSecureBrowsing {
		s.moved.Add(1)
	}
}

// The Secure browsing page used to poll while a sign-in was waiting; each state it shows now reports itself.
func TestSignInStateChangesArePushed(t *testing.T) {
	a := New(Config{})
	sink := &secureSink{}
	a.SetStateChangeSink(sink)

	a.setCause("sign_in_denied: the provider refused")
	if sink.moved.Load() != 1 {
		t.Fatalf("a changed cause pushed %d times, want 1", sink.moved.Load())
	}
	a.mu.Lock()
	a.installLocked(&session{}) // a completed sign-in installs the session
	a.stopTimerLocked()
	a.mu.Unlock()
	if sink.moved.Load() != 2 {
		t.Fatalf("an installed session pushed %d times total, want 2", sink.moved.Load())
	}
	a.SignOut(nil, "operator")
	if sink.moved.Load() < 3 {
		t.Fatalf("a sign-out pushed %d times total, want at least 3", sink.moved.Load())
	}
}
