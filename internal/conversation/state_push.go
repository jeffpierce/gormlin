package conversation

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSink is the one sink for pushed state topics. Frames, notices, model choices and the inbox
// are process state shared by every Store in the process, so the sink is too.
var stateSink atomic.Pointer[stateSinkBox]

// SetStateChangeSink gives the store the sink its topics are pushed through.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	stateSink.Store(&stateSinkBox{sink: sink})
}

// notifyState reports that (topic, scope) moved. It never blocks and never fails the caller's commit.
// An inbox change is also a work change: queued items wait for a pass that starts them.
func notifyState(topic seam.StateTopic, scope string, revision int64) {
	if box := stateSink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(topic, scope, revision)
	}
	if topic == seam.StateTopicConversationInbox {
		signalWork(WorkChangeInbox)
	}
}

// notifyInbox reports that a conversation's inbox list changed; call it after the change.
func notifyInbox(conversationID seam.OpaqueID) {
	notifyState(seam.StateTopicConversationInbox, string(conversationID), 0)
}

// notifyActivity reports that something happened in a conversation that the host-wide summaries (global work,
// usage) and the per-conversation views (context status, plan state) are derived from. Every transcript line and every journal frame
// passes one of its two callers, so it is a superset of the changes those views can show; the page limits how often
// it re-reads (see subscribePushedRead).
func notifyActivity(conversationID string) {
	notifyState(seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
	notifyState(seam.StateTopicUsage, seam.StateScopeGlobal, 0)
	notifyState(seam.StateTopicConversationActivity, conversationID, 0)
}

// modelChoiceEverywhere is the scope of a change every conversation's model choice may reflect (the settings default).
const modelChoiceEverywhere = "*"
