package conversation

import (
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// liveState is the in-process half of the conversation package: endpoints,
// attachments, the GUI selection, provider attempts, native catalog refreshes,
// native checkpoints and compaction intents. None of it survives the process.
// A restart opens fresh endpoints and attachments; an attempt that was running
// is shown interrupted from the job and transcript homes.
type liveState struct {
	mu                    sync.Mutex
	principal             seam.OpaqueID
	endpoints             map[seam.OpaqueID]*liveEndpoint
	attachments           map[seam.OpaqueID]*seam.ConversationAttachment
	selections            map[seam.OpaqueID]seam.ConversationSelection
	primaryWindowEndpoint seam.OpaqueID
	choices               map[seam.OpaqueID]liveModelChoice
	attempts              map[seam.OpaqueID]*liveAttempt
	attemptSeq            []seam.OpaqueID
	refreshes             []*liveRefresh
	checkpoints           []seam.NativeContextCheckpoint
	compactions           map[seam.OpaqueID]*liveCompaction
	abandoned             map[seam.OpaqueID]seam.NativeOrphanReleaseReply
}

type liveEndpoint struct {
	endpoint     seam.SurfaceEndpoint
	viewerWindow *windowEntry
	closed       bool
	closing      bool
	closeDone    chan struct{}
}

// liveModelChoice caches the conversation's model-choice fact line.
type liveModelChoice struct {
	route    *seam.RouteModelIntent
	effort   string
	window   string // the conversation's window choice, "" when not chosen
	revision int64
}

type liveAttempt struct {
	attempt seam.ProviderAttempt
	head    seam.OpaqueID
	state   string
	created time.Time
}

var live = newLiveState()

func newLiveState() *liveState {
	return &liveState{
		endpoints:   map[seam.OpaqueID]*liveEndpoint{},
		attachments: map[seam.OpaqueID]*seam.ConversationAttachment{},
		selections:  map[seam.OpaqueID]seam.ConversationSelection{},
		choices:     map[seam.OpaqueID]liveModelChoice{},
		attempts:    map[seam.OpaqueID]*liveAttempt{},
		compactions: map[seam.OpaqueID]*liveCompaction{},
		abandoned:   map[seam.OpaqueID]seam.NativeOrphanReleaseReply{},
	}
}

// resetLiveState is the process-exit equivalent for code that restarts a Store.
func resetLiveState() {
	live.mu.Lock()
	defer live.mu.Unlock()
	fresh := newLiveState()
	live.principal, live.endpoints, live.attachments, live.selections = "", fresh.endpoints, fresh.attachments, fresh.selections
	live.primaryWindowEndpoint = ""
	live.choices, live.attempts, live.attemptSeq, live.refreshes = fresh.choices, fresh.attempts, nil, nil
	live.checkpoints, live.compactions, live.abandoned = nil, fresh.compactions, fresh.abandoned
	abandonedRequests = map[seam.OpaqueID]nativeAbandonRequest{}
}

func liveAttachmentByID(id seam.OpaqueID) (seam.ConversationAttachment, bool) {
	live.mu.Lock()
	defer live.mu.Unlock()
	if a, ok := live.attachments[id]; ok {
		return *a, true
	}
	return seam.ConversationAttachment{}, false
}

// liveAcknowledgeAttachment records the highest delivered frame sequence.
func liveAcknowledgeAttachment(id seam.OpaqueID, revision, through int64) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	a, ok := live.attachments[id]
	if !ok {
		return false
	}
	if through > a.AcknowledgedSequence {
		a.AcknowledgedSequence = through
	}
	return true
}
