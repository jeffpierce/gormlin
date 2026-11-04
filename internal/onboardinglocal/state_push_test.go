package onboardinglocal

import (
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type opSink struct {
	mu   sync.Mutex
	seen []string
}

func (o *opSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seen = append(o.seen, string(topic)+"/"+scope)
}

// A local model operation's status and progress are pushed with the operation id as the scope, so the page that
// follows a pull no longer reads it once a second.
func TestOperationChangesArePushedWithTheirID(t *testing.T) {
	m := &Manager{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sink := &opSink{}
	m.SetStateChangeSink(sink)
	op := &operation{id: "pull-1"}
	m.setStatus(op, "running", "")
	m.progress(op, "sha256:abc", 10, 100)
	m.fail(op, "provider_pull_failed")
	sink.mu.Lock()
	defer sink.mu.Unlock()
	want := []string{"onboarding.local/pull-1", "onboarding.local/pull-1", "onboarding.local/pull-1"}
	if len(sink.seen) != 3 || sink.seen[0] != want[0] || sink.seen[1] != want[1] || sink.seen[2] != want[2] {
		t.Fatalf("seen = %v, want three pushes scoped to pull-1", sink.seen)
	}
}
