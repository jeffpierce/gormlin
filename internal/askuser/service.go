package askuser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type record struct {
	question                    Question
	key                         string
	check                       func(map[string]FieldValue) error
	lifetime                    context.Context
	reply                       Reply
	done                        chan struct{}
	private                     Reply
	digest                      [32]byte
	consumed                    bool
	exact                       bool
	exactDigest                 [32]byte
	claimedConversationApproval bool
}

// Service owns live, host-stamped questions. The operator-wait runtime owns
// the provider permit and cancellation; this service never starts a timer.
type Service struct {
	mu      sync.Mutex
	byID    map[seam.OpaqueID]*record
	byCall  map[string]*record
	ordered []seam.OpaqueID
	sink    seam.StateChangeSink
}

// SetStateChangeSink gives the service the sink its pending-question list is pushed through.
func (s *Service) SetStateChangeSink(sink seam.StateChangeSink) {
	s.mu.Lock()
	s.sink = sink
	s.mu.Unlock()
}

// changed reports that the pending list moved; s.mu is held. The sink never blocks.
func (s *Service) changed() {
	if s.sink != nil {
		s.sink.Changed(seam.StateTopicAskUserPending, seam.StateScopeGlobal, 0)
	}
}

func New() *Service {
	return &Service{byID: make(map[seam.OpaqueID]*record), byCall: make(map[string]*record)}
}

func callKey(id Identity) string { return string(id.OperationID) + "\x00" + id.ToolCallID }

func (s *Service) Wait(ctx context.Context, id Identity, request Request) (Reply, error) {
	return s.wait(ctx, id, request, false)
}

// WaitSecret uses the same live operator owner, but its answer is consumed only
// by the native RPC waiter. Bridge acknowledgements and retained receipts carry
// identity/outcome only; the raw answer is cleared as soon as the waiter returns.
func (s *Service) WaitSecret(ctx context.Context, id Identity, request Request) (Reply, error) {
	return s.wait(ctx, id, request, true)
}

func (s *Service) wait(ctx context.Context, id Identity, request Request, secret bool) (Reply, error) {
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	if id.ConversationID == "" || id.OperationID == "" || id.ToolCallID == "" {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INVALID: accepted tool identity is incomplete")
	}
	if err := validateRequest(request); err != nil {
		return Reply{}, err
	}
	q := Question{ID: seam.NewOpaqueID(), ConversationID: id.ConversationID,
		OperationID: id.OperationID, ToolCallID: id.ToolCallID, Question: request.Question,
		Options: append([]Option{}, request.Options...), FreeformOnly: request.FreeformOnly, Secret: secret, Multiple: request.Multiple,
		Suggested: request.SuggestedAnswer, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return s.park(ctx, callKey(id), q, nil, secret)
}

// park opens the question under key, or joins the open one a retried tool
// call already put, and waits until it is answered or its lifetime ends.
func (s *Service) park(ctx context.Context, key string, q Question, check func(map[string]FieldValue) error, secret bool) (Reply, error) {
	s.mu.Lock()
	r := s.byCall[key]
	if q.ExactEffect != "" {
		digest := sha256.Sum256([]byte(q.ExactEffect))
		if r != nil {
			code, detail := "ERR-EXACT-APPROVAL-REPLAY", "This action already has an approval request. It was not run again."
			if !r.exact || r.exactDigest != digest {
				code, detail = "ERR-EXACT-APPROVAL-CHANGED", "The action changed after its approval was requested. It was not run."
			}
			s.mu.Unlock()
			return Reply{}, fmt.Errorf("%s: %s", code, detail)
		}
		count := 0
		for _, pending := range s.byCall {
			if pending.exact && pending.reply.Outcome == "" {
				count++
			}
		}
		if count >= 16 {
			s.mu.Unlock()
			return Reply{}, fmt.Errorf("ERR-EXACT-APPROVAL-BUSY: Too many approval requests are open. Close an existing request before trying again.")
		}
	}
	if r == nil {
		r = &record{question: q, key: key, check: check, lifetime: ctx, done: make(chan struct{})}
		if q.ExactEffect != "" {
			r.exact, r.exactDigest = true, sha256.Sum256([]byte(q.ExactEffect))
		}
		s.byID[q.ID], s.byCall[key] = r, r
		s.ordered = append(s.ordered, q.ID)
		s.pruneSettled()
		s.changed()
	}
	s.mu.Unlock()

	select {
	case <-r.done:
	case <-ctx.Done():
		s.mu.Lock()
		if r.reply.Outcome == "" {
			r.reply = Reply{QuestionID: r.question.ID, Outcome: OutcomeInterrupted}
			r.question.ExactEffect = ""
			close(r.done)
			s.changed()
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	reply := r.reply
	if secret {
		if r.consumed {
			s.mu.Unlock()
			return Reply{}, fmt.Errorf("ERR-ASK-USER-SETTLED: secure answer has already been delivered")
		}
		if r.private.Outcome != "" {
			reply = r.private
		}
		r.private = Reply{}
		r.consumed = true
	}
	s.mu.Unlock()
	return reply, nil
}

// Keep a bounded window of settled command receipts for uncertain-reply retry.
// Open questions are never pruned.
func (s *Service) pruneSettled() {
	if len(s.ordered) <= 256 {
		return
	}
	kept := s.ordered[:0]
	remaining := len(s.ordered)
	for _, id := range s.ordered {
		r := s.byID[id]
		if remaining > 256 && r.reply.Outcome != "" {
			delete(s.byID, id)
			delete(s.byCall, r.key)
			remaining--
			continue
		}
		kept = append(kept, id)
	}
	s.ordered = kept
}

func (s *Service) Pending() []Question { return s.pending(false) }

func (s *Service) PendingForRemote() []Question { return s.pending(true) }

func (s *Service) pending(remote bool) []Question {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Question, 0)
	for _, id := range s.ordered {
		r := s.byID[id]
		if r != nil && r.reply.Outcome == "" && !(remote && r.exact) {
			question := r.question
			question.Options = append([]Option{}, question.Options...)
			question.Form = append([]Field(nil), question.Form...)
			out = append(out, question)
		}
	}
	return out
}

func (s *Service) Answer(answer Answer) (Reply, error) { return s.answer(answer, false) }

func (s *Service) AnswerFromRemote(answer Answer) (Reply, error) { return s.answer(answer, true) }

func (s *Service) answer(answer Answer, remote bool) (Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.byID[answer.QuestionID]
	if r == nil || (remote && r.exact) {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-MISSING: question is unavailable")
	}
	if r.exact && answer.Outcome != OutcomeSelected && answer.Outcome != OutcomeDismissed {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INVALID: An exact approval requires choosing Approve this action or Deny.")
	}
	if err := validateAnswer(answer, r.question); err != nil {
		return Reply{}, err
	}
	if r.check != nil && answer.Outcome == OutcomeSubmitted && r.reply.Outcome == "" {
		if err := r.check(answer.Values); err != nil {
			return Reply{}, fmt.Errorf("ERR-ASK-USER-INVALID: %v", err)
		}
	}
	if r.reply.Outcome != "" {
		if sameRecordAnswer(r, answer) {
			return r.reply, nil
		}
		return Reply{}, fmt.Errorf("ERR-ASK-USER-CONFLICT: question was already settled")
	}
	if err := r.lifetime.Err(); err != nil {
		r.reply = Reply{QuestionID: r.question.ID, Outcome: OutcomeInterrupted}
		r.question.ExactEffect = ""
		close(r.done)
		s.changed()
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INTERRUPTED: the agent turn has ended")
	}
	reply := Reply{QuestionID: answer.QuestionID, CommandID: answer.CommandID,
		Outcome: answer.Outcome, Selected: append([]int(nil), answer.Selected...), Text: answer.Text, Values: answer.Values}
	for _, index := range answer.Selected {
		reply.Labels = append(reply.Labels, r.question.Options[index].Label)
	}
	if r.question.Secret {
		r.private = reply
		r.digest = answerDigest(answer)
		reply.Text, reply.Labels, reply.Selected = "", nil, nil
	}
	r.reply = reply
	r.question.ExactEffect = ""
	close(r.done)
	s.changed()
	return reply, nil
}

func sameAnswer(reply Reply, answer Answer) bool {
	if reply.CommandID != answer.CommandID || reply.Outcome != answer.Outcome || reply.Text != answer.Text || len(reply.Selected) != len(answer.Selected) {
		return false
	}
	if !sameValues(reply.Values, answer.Values) {
		return false
	}
	for i, index := range reply.Selected {
		if index != answer.Selected[i] {
			return false
		}
	}
	return true
}
