package main

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Declared bounds. A page can request any number of refused resources, and
// operations end, so few hold unread refusals at once.
const (
	siteBlocksKept      = 8
	siteBlockOperations = 32
)

// browserSiteBlocks keeps each operation's unread refusals apart until its next
// call reads them or it ends.
type browserSiteBlocks struct {
	mu         sync.Mutex
	operations map[seam.OpaqueID]*operationSiteBlocks
	order      []seam.OpaqueID // oldest first
	waits      map[*siteNavigationWait]struct{}
	changed    chan struct{}
}

type operationSiteBlocks struct {
	pending []browsertools.SiteBlock
	leftOut int
}

// siteNavigationWait is one navigation waiting for its page. It hears of the
// refusal itself, so a full queue cannot keep the refusal from it.
type siteNavigationWait struct {
	operation seam.OpaqueID
	tabID     string
	refused   chan struct{}
}

// add queues a refusal for the operation, unless the operation is done. forgot
// names an operation whose unread refusals had to go, and how many they were.
func (s *browserSiteBlocks) add(operation seam.OpaqueID, done <-chan struct{}, block browsertools.SiteBlock) (forgot seam.OpaqueID, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-done: // end has run or is about to; nobody reads this any more
		return "", 0
	default:
	}
	ends := siteBlockEndsNavigation(block.HopKind)
	for wait := range s.waits {
		if ends && wait.operation == operation && wait.tabID == block.TabID {
			close(wait.refused)
			delete(s.waits, wait)
		}
	}
	queue := s.operations[operation]
	if queue == nil {
		if len(s.operations) >= siteBlockOperations {
			forgot = s.order[0]
			count = len(s.operations[forgot].pending) + s.operations[forgot].leftOut
			s.dropLocked(forgot)
		}
		if s.operations == nil {
			s.operations = map[seam.OpaqueID]*operationSiteBlocks{}
		}
		queue = &operationSiteBlocks{}
		s.operations[operation] = queue
		s.order = append(s.order, operation)
	}
	queue.add(block, ends)
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
	return forgot, count
}

// add keeps the first refusals. One that stopped a navigation is worth more to
// the agent than a resource's, and takes the place of the latest of those.
func (q *operationSiteBlocks) add(block browsertools.SiteBlock, ends bool) {
	if len(q.pending) >= siteBlocksKept {
		q.leftOut++
		if !ends {
			return
		}
		out := 0
		for i, kept := range q.pending {
			if !siteBlockEndsNavigation(kept.HopKind) {
				out = i
			}
		}
		q.pending = append(q.pending[:out], q.pending[out+1:]...)
	}
	q.pending = append(q.pending, block)
}

func (s *browserSiteBlocks) dropLocked(operation seam.OpaqueID) {
	delete(s.operations, operation)
	for i, o := range s.order {
		if o == operation {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}

// end forgets a finished operation. Its done channel is closed first, so no
// late refusal brings the queue back.
func (s *browserSiteBlocks) end(operation seam.OpaqueID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(operation)
}

// awaitRefusal returns a channel that closes when a navigation of the operation
// in the tab is refused after this call. stop ends the wait.
func (s *browserSiteBlocks) awaitRefusal(operation seam.OpaqueID, tabID string) (refused <-chan struct{}, stop func()) {
	wait := &siteNavigationWait{operation: operation, tabID: tabID, refused: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waits == nil {
		s.waits = map[*siteNavigationWait]struct{}{}
	}
	s.waits[wait] = struct{}{}
	return wait.refused, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.waits, wait)
	}
}

// take hands the operation its unread refusals.
func (s *browserSiteBlocks) take(ctx context.Context, action string) browsertools.SiteBlocks {
	operation := tools.ExecutionContextFrom(ctx).OperationID
	// Renderer input/evaluation can reply before CEF sees its request.
	// Longer-running page work can report on the next call of this operation.
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	for waiting := siteBlockCanFollowDispatch(action); ; {
		s.mu.Lock()
		if queue := s.operations[operation]; queue != nil || !waiting {
			var taken browsertools.SiteBlocks
			if queue != nil {
				taken = browsertools.SiteBlocks{Blocks: queue.pending, LeftOut: queue.leftOut}
				s.dropLocked(operation)
			}
			s.mu.Unlock()
			return taken
		}
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed: // perhaps another operation's
		case <-timer.C:
			waiting = false
		case <-ctx.Done():
			waiting = false
		}
	}
}

func siteBlockCanFollowDispatch(action string) bool {
	switch action {
	case "click_selector", "type_into_selector", "evaluate", "select_option", "handle_dialog", "new_tab":
		return true
	default:
		return false
	}
}

// siteBlockEndsNavigation reports a refusal the navigation wait must return on:
// no new document will arrive, or the one that did was taken away.
func siteBlockEndsNavigation(hop string) bool {
	return hop == string(cef.SiteHopNavigation) || hop == string(cef.SiteHopRedirect) || hop == string(cef.SiteHopCommit)
}
