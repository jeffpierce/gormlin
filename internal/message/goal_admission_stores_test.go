package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalAdmissionStore is the conversation store with a queued inbox and
// conversation notices, so held and released wakes can be seen.
type goalAdmissionStore struct {
	*pendingWorkTestStore
	seam.InboxStore
	mu       sync.Mutex
	items    map[seam.OpaqueID][]seam.InboxItem
	finished []seam.OpaqueID
	notices  []seam.ConversationNotice
}

func (*goalAdmissionStore) ReserveMessageCommand(ctx context.Context, _ seam.SendCommand) (context.Context, seam.MessageCommandReservation, error) {
	return ctx, &inboxAcceptedTestReservation{}, nil
}

func (s *goalAdmissionStore) queue(item seam.InboxItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[item.ConversationID] = append(s.items[item.ConversationID], item)
}

func (s *goalAdmissionStore) pending(conversation seam.OpaqueID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items[conversation])
}

func (s *goalAdmissionStore) PrepareInboxStart(_ context.Context, conversation seam.OpaqueID) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.items[conversation]...), nil
}

func (s *goalAdmissionStore) BindInboxAttempt(_ context.Context, ids []seam.OpaqueID, _, _ seam.OpaqueID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(ids)
	return nil
}

func (s *goalAdmissionStore) FinishInbox(_ context.Context, ids []seam.OpaqueID, _ seam.OpaqueID, _ seam.InboxState, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = append(s.finished, ids...)
	s.dropLocked(ids)
	return nil
}

func (s *goalAdmissionStore) dropLocked(ids []seam.OpaqueID) {
	claimed := map[seam.OpaqueID]bool{}
	for _, id := range ids {
		claimed[id] = true
	}
	for conversation, items := range s.items {
		kept := items[:0]
		for _, item := range items {
			if !claimed[item.ItemID] {
				kept = append(kept, item)
			}
		}
		s.items[conversation] = kept
	}
}

func (s *goalAdmissionStore) ListInbox(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.items[coord.ConversationID]...), nil
}

func (s *goalAdmissionStore) RecoverInbox(context.Context, seam.OpaqueID, []seam.OpaqueID) error {
	return nil
}

func (s *goalAdmissionStore) RecordConversationNotice(_ context.Context, coord seam.AttachmentCoordinate, notice seam.ConversationNotice, _ seam.OpaqueID) (seam.ConversationNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	notice.NoticeID, notice.ConversationID = seam.NewOpaqueID(), coord.ConversationID
	s.notices = append(s.notices, notice)
	return notice, nil
}

func (s *goalAdmissionStore) ListConversationNotices(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.ConversationNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []seam.ConversationNotice
	for _, n := range s.notices {
		if n.ConversationID == coord.ConversationID {
			out = append(out, n)
		}
	}
	return out, nil
}

// goalAdmissionUsage is the usage store: it keeps each admitted attempt with
// the counters its provider reported, and values it at the estimate price, as
// the pricing store values a captured attempt.
type goalAdmissionUsage struct {
	mu    sync.Mutex
	views map[seam.OpaqueID]*seam.UsageAttemptView
}

func (u *goalAdmissionUsage) BeginAttempt(_ context.Context, attribution seam.UsageAttribution) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.views[attribution.AttemptID] = &seam.UsageAttemptView{Attribution: attribution, Coverage: "unavailable"}
	return nil
}

func (u *goalAdmissionUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error {
	return nil
}

func (u *goalAdmissionUsage) Observe(_ context.Context, attempt seam.OpaqueID, observation seam.UsageObservation) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	view, ok := u.views[attempt]
	if !ok {
		return fmt.Errorf("usage observed for unknown attempt %s", attempt)
	}
	view.Counters, view.Coverage = observation.Counters, "complete"
	return nil
}

func (u *goalAdmissionUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	return nil
}

func (u *goalAdmissionUsage) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []seam.UsageAttemptView
	for _, id := range ids {
		if view, ok := u.views[id]; ok {
			out = append(out, *view)
		}
	}
	return out, nil
}

// attempts names the admitted attempts of an operation.
func (u *goalAdmissionUsage) attempts(op seam.OpaqueID) []seam.OpaqueID {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []seam.OpaqueID
	for id, view := range u.views {
		if view.Attribution.OperationID == op {
			out = append(out, id)
		}
	}
	return out
}

func (u *goalAdmissionUsage) ValueAttempts(context.Context, []seam.OpaqueID) (seam.UsageValuationReply, error) {
	return seam.UsageValuationReply{}, fmt.Errorf("goal accounting values captured attempts")
}

func (u *goalAdmissionUsage) ValueCapturedAttempts(_ context.Context, attempts []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	out := seam.UsageValuationReply{Attempts: []seam.UsageAttemptValuation{}}
	usd := "USD"
	for _, attempt := range attempts {
		id := attempt.Attribution.AttemptID
		if attempt.Counters.TotalTokens == nil {
			continue
		}
		cents := goalAdmissionCents(*attempt.Counters.TotalTokens)
		amount := fmt.Sprintf("%d.%02d", cents/100, cents%100)
		out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI,
			Estimate: &seam.PricingEstimate{EstimateID: "estimate-" + id, AttemptID: id, Coverage: "complete", Currency: &usd, Amount: &amount}})
	}
	return out, nil
}

// goalAdmissionJobs answers like the Jobs store: a worker's run was submitted
// by the caller operation the test names, keyed by the worker's work origin.
type goalAdmissionJobs struct {
	mu      *sync.Mutex
	callers map[seam.OpaqueID]seam.DAGGoalSource
}

func (j goalAdmissionJobs) ReadDAGGoalSource(_ context.Context, worker seam.DAGWorkerIdentity) (seam.DAGGoalSource, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if worker.Origin.Work == nil {
		return seam.DAGGoalSource{}, fmt.Errorf("the worker has no work origin")
	}
	source, ok := j.callers[worker.Origin.Work.WorkOriginID]
	if !ok {
		return seam.DAGGoalSource{}, fmt.Errorf("no Jobs run submitted work origin %s", worker.Origin.Work.WorkOriginID)
	}
	source.OperationID = worker.OperationID
	return source, nil
}

// goalAdmissionPermit is the accepted work admission a spawned child or a Jobs
// worker carries into SendWork.
type goalAdmissionPermit struct{ command seam.SendCommand }

func (*goalAdmissionPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (p *goalAdmissionPermit) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	return p.command, nil, nil
}
func (*goalAdmissionPermit) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	return nil, nil
}
func (*goalAdmissionPermit) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	return nil, nil, nil
}

// apply runs an operator goal command (pause, resume) at the goal's current revision.
func (r *goalAdmissionRig) apply(id seam.OpaqueID, action seam.GoalAction) {
	r.t.Helper()
	if _, err := r.goals.ApplyGoal(r.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: id, Action: action, GoalID: r.goal.GoalID, GoalRevision: r.accounting().Revision},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}); err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
}

// queue puts one woken item (an agent message, a Jobs result, review
// feedback, or the person's own message) in a conversation's inbox, ready
// for the inbox to start the turn it wakes.
func (r *goalAdmissionRig) queue(conversation, agent seam.OpaqueID, origin seam.InboxOrigin) seam.AttachmentCoordinate {
	r.t.Helper()
	coord := r.endpoint
	coord.ConversationID = conversation
	cmd := r.command(conversation, agent, &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord})
	r.store.queue(seam.InboxItem{ItemID: seam.NewOpaqueID(), ConversationID: conversation, Origin: origin, State: seam.InboxStatePending, Content: cmd.Input, Send: &cmd})
	r.a.rememberInboxOwner(coord)
	return coord
}

// wake queues one woken item and starts the inbox turn, as the inbox pump
// does, and waits for the turn to end.
func (r *goalAdmissionRig) wake(conversation, agent seam.OpaqueID, origin seam.InboxOrigin) seam.OpaqueID {
	r.t.Helper()
	coord := r.queue(conversation, agent, origin)
	r.a.startInboxTurn(coord)
	select {
	case op := <-r.terminal:
		if left := r.store.pending(conversation); left != 0 {
			r.t.Fatalf("woken turn in %s left %d items queued", conversation, left)
		}
		return op
	case <-time.After(10 * time.Second):
		r.t.Fatalf("woken turn in %s did not end; %d items queued", conversation, r.store.pending(conversation))
	}
	return ""
}

// noTurn fails if a turn started in the conversation: one is running, or one
// already ended.
func (r *goalAdmissionRig) noTurn(conversation seam.OpaqueID) {
	r.t.Helper()
	r.a.mu.Lock()
	for _, op := range r.a.inFlight {
		if op.conversationID == conversation {
			r.a.mu.Unlock()
			r.t.Fatalf("a turn started in %s: operation %s", conversation, op.operationID)
		}
	}
	r.a.mu.Unlock()
	select {
	case op := <-r.terminal:
		r.t.Fatalf("a turn ran while %s was held: operation %s", conversation, op)
	default:
	}
}
