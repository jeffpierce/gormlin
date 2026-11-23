package message

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the authority the sink its work-state pushes go through (cmd/gormlin lists it among the
// bridge's state sources). Until it is set nothing is pushed.
func (a *Authority) SetStateChangeSink(sink seam.StateChangeSink) {
	a.stateSink.Store(&stateSinkBox{sink: sink})
}

// notifyWork says an operation's place in readActiveWork moved (admitted, started, waiting on the person, cancelling,
// left the registry): the host-wide work count (global_work) and that conversation's activity read it again. A push
// carries no data, so a push with nothing changed costs the page one read.
//
// Call it after the change is committed and Authority.mu is released: the sink is non-blocking, but the page's read
// that follows takes Authority.mu.
func (a *Authority) notifyWork(conversationID seam.OpaqueID) {
	if a == nil {
		return
	}
	box := a.stateSink.Load()
	if box == nil || box.sink == nil {
		return
	}
	box.sink.Changed(seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
	if conversationID != "" {
		box.sink.Changed(seam.StateTopicConversationActivity, string(conversationID), 0)
	}
}
