package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxControlAttempt retains the first control's immutable identity and
// command while its queued line is appended to the inbox queue log.
type inboxControlAttempt struct {
	request   seam.LiveControlBegin
	command   seam.LiveControlCommand
	interrupt bool
}

func sameInboxControlRequest(a, b seam.LiveControlBegin) bool {
	return a.CommandID == b.CommandID && a.Action == b.Action && a.Target.OperationID == b.Target.OperationID &&
		a.Text == b.Text && a.Mode == b.Mode && a.Actor.PrincipalID == b.Actor.PrincipalID &&
		a.Actor.OperationID == b.Actor.OperationID && a.Actor.ToolCallID == b.Actor.ToolCallID &&
		a.Actor.StandingAgentID == b.Actor.StandingAgentID && (a.Actor.Endpoint == nil) == (b.Actor.Endpoint == nil)
}

// finishInboxControlAttempt publishes the queue item and its control receipt
// in one flight.mu hold after the common writer returns.
func (s *Store) finishInboxControlAttempt(ctx context.Context, f *flightMemory, pending *inboxSubmissionAttempt, out seam.InboxControlSubmission) (seam.InboxControlSubmission, error) {
	attempt := pending.control
	item, err := s.finishInboxSubmission(ctx, f, pending)
	if err != nil {
		return out, err
	}
	if f.live == nil {
		f.live = make(map[seam.OpaqueID]*liveRecord)
	}
	rec := &liveRecord{cmd: attempt.command, principal: pending.principal}
	rec.addTransition(attempt.command, "", seam.LiveControlQueued, "conversation_inbox_pending", attempt.command.Result)
	f.live[item.ItemID] = rec
	out.Item, out.Command, out.Interrupt = item, attempt.command, attempt.interrupt
	return out, nil
}
