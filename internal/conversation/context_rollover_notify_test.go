package conversation

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rolloverActivityProbe struct {
	mu     sync.Mutex
	scopes []string
}

func (p *rolloverActivityProbe) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic != seam.StateTopicConversationActivity {
		return
	}
	p.mu.Lock()
	p.scopes = append(p.scopes, scope)
	p.mu.Unlock()
}

func (p *rolloverActivityProbe) count(scope string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, s := range p.scopes {
		if s == scope {
			n++
		}
	}
	return n
}

// The tab follows a rollover only after a context status read of the
// predecessor sees it committed; that read runs on the predecessor's activity
// push. The final commit step must push it, or the page keeps a mid-commit read.
func TestRolloverCommitPushesPredecessorActivity(t *testing.T) {
	old := stateSink.Load()
	defer stateSink.Store(old)
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := rolloverGateIntent(from)
	probe := &rolloverActivityProbe{}
	s.SetStateChangeSink(probe)

	rollover, err := s.CommitContextRollover(ctx, id)
	if err != nil || rollover.Successor == nil {
		t.Fatalf("commit: %+v %v", rollover, err)
	}
	got, err := readContextRollover(ctx, id)
	if err != nil || got.Phase != "committed" {
		t.Fatalf("after commit: %+v %v", got, err)
	}
	if n := probe.count(string(from.ConversationID)); n == 0 {
		t.Fatalf("no conversation.activity push for the predecessor %s after commit; pushes: %v", from.ConversationID, probe.scopes)
	}
	if n := probe.count(string(rollover.Successor.ConversationID)); n == 0 {
		t.Fatalf("no conversation.activity push for the successor after commit; pushes: %v", probe.scopes)
	}

	// The last predecessor push must come after the record stopped settling,
	// so a read it triggers sees the finished rollover.
	probe.mu.Lock()
	probe.scopes = nil
	probe.mu.Unlock()
	if _, err = s.CommitContextRollover(ctx, id); err != nil {
		t.Fatalf("repeat commit: %v", err)
	}
	if n := probe.count(string(from.ConversationID)); n == 0 {
		t.Fatalf("a repeat commit that finishes settling also pushes the predecessor; pushes: %v", probe.scopes)
	}
}
