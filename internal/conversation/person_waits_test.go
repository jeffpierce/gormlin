package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// What waits for a running turn's next boundary is what that boundary takes.
func TestPersonWaitsForWhatTheBoundaryTakes(t *testing.T) {
	s, target, _ := rehomeFixture(t)
	f := s.flight()
	f.mu.Lock()
	f.live = map[seam.OpaqueID]*liveRecord{} // the fixture has none
	f.mu.Unlock()
	steer := seam.InboxItem{Origin: seam.InboxOriginAgent}
	for name, c := range map[string]struct {
		item              seam.InboxItem
		nextTurn          bool
		task              seam.OpaqueID
		sent, other, held bool // for the turn it was sent to, for another, and for the first while a goal holds
	}{
		"typed":                 {item: seam.InboxItem{Origin: seam.InboxOriginOperator}, sent: true, other: true, held: true},
		"steer":                 {item: steer, sent: true, other: true},
		"steer that cuts":       {item: steer, nextTurn: true, other: true},
		"steer to another task": {item: steer, task: "task-origin"},
		"review feedback":       {item: seam.InboxItem{Origin: seam.InboxOriginOperator, SourceRef: seam.InboxSourceReviewFeedback}, sent: true, other: true},
		"child result":          {item: seam.InboxItem{Origin: seam.InboxOriginAgent, ChildResult: &seam.InboxChildResult{}}},
	} {
		t.Run(name, func(t *testing.T) {
			id, sent := seam.NewOpaqueID(), seam.NewOpaqueID()
			c.item.ItemID, c.item.ConversationID, c.item.State = id, target.ConversationID, seam.InboxStatePending
			f.mu.Lock()
			f.inbox[id] = &inboxRecord{item: c.item, nextTurn: c.nextTurn, replay: &inboxReplay{TaskOriginID: c.task}}
			f.live[id] = &liveRecord{cmd: seam.LiveControlCommand{CommandID: id, Target: seam.LiveControlTarget{OperationID: sent}}}
			f.mu.Unlock()
			defer func() {
				f.mu.Lock()
				delete(f.inbox, id)
				delete(f.live, id)
				f.mu.Unlock()
			}()
			waits := func(operation seam.OpaqueID, scope seam.InboxScope) bool {
				return s.PersonWaits(context.Background(), target.ConversationID, operation, scope)
			}
			if got := waits(sent, seam.InboxScopeAll); got != c.sent {
				t.Errorf("for the turn it was sent to: %v", got)
			}
			if got := waits(seam.NewOpaqueID(), seam.InboxScopeAll); got != c.other {
				t.Errorf("for another turn: %v", got)
			}
			if got := waits(sent, seam.InboxScopeDirectOperator); got != c.held {
				t.Errorf("while a goal holds automatic work: %v", got)
			}
		})
	}
}
