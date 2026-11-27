package main

import (
	"context"
	"errors"
	"testing"
)

func TestExtensionReplacementCommitsAfterSelectionChanges(t *testing.T) {
	const target = "https://example.test/replacement"
	for _, profile := range []struct {
		name    string
		private bool
	}{
		{"normal", false},
		{"private", true},
	} {
		t.Run(profile.name, func(t *testing.T) {
			tab := &browserTabState{
				ID: "replacement", URL: target, Private: profile.private,
				creation: &browserTabCreation{navigationAccepted: true},
			}
			b := &browserWiring{activeTabID: "replacement", attached: true, stageVisible: true}
			b.activeTabID, b.attached = "sibling", false
			committed, unselected, err := b.extensionReplacementCommitLocked(tab, target)
			if committed || !unselected || err != nil {
				t.Fatalf("navigation acceptance alone: committed=%t unselected=%t error=%v", committed, unselected, err)
			}

			tab.initialReplayObserved = true
			committed, unselected, err = b.extensionReplacementCommitLocked(tab, target)
			if !committed || !unselected || err != nil || b.activeTabID != "sibling" {
				t.Fatalf("after commit: committed=%t unselected=%t active=%q error=%v", committed, unselected, b.activeTabID, err)
			}
		})
	}
}

func TestExtensionReplacementRollbackRequiresSettledCreation(t *testing.T) {
	b := &browserWiring{}
	op := &browserTabCreation{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.rollbackExtensionReplacement(ctx, op, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("pending rollback returned %v, want context cancellation", err)
	}

	close(op.done)
	if err := b.rollbackExtensionReplacement(context.Background(), op, nil); err != nil {
		t.Fatalf("unregistered replacement rollback returned %v", err)
	}
}
