package askuser

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type record struct {
	question  Question
	principal seam.OpaqueID
	request   string
	lifetime  context.Context
	reply     Reply
	done      chan struct{}
	private   Reply
	digest    [32]byte
	consumed  bool
}

// Service owns live, host-stamped questions. The operator-wait runtime owns
// the provider permit and cancellation; this service never starts a timer.
type Service struct {
	mu      sync.Mutex
	byID    map[seam.OpaqueID]*record
	byCall  map[string]*record
	ordered []seam.OpaqueID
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
	if id.PrincipalID == "" || id.ConversationID == "" || id.OperationID == "" || id.ToolCallID == "" {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INVALID: accepted tool identity is incomplete")
	}
	if err := validateRequest(request); err != nil {
		return Reply{}, err
	}
	canonical, err := json.Marshal(struct {
		Request
		Secret bool
	}{Request: request, Secret: secret})
	if err != nil {
		return Reply{}, err
	}
	s.mu.Lock()
	key := callKey(id)
	r := s.byCall[key]
	if r == nil {
		q := Question{ID: seam.NewOpaqueID(), ConversationID: id.ConversationID,
			OperationID: id.OperationID, ToolCallID: id.ToolCallID, Question: request.Question,
			Options: append([]Option{}, request.Options...), FreeformOnly: request.FreeformOnly, Secret: secret, Multiple: request.Multiple,
			Suggested: request.SuggestedAnswer, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		r = &record{question: q, principal: id.PrincipalID, request: string(canonical), lifetime: ctx, done: make(chan struct{})}
		s.byID[q.ID], s.byCall[key] = r, r
		s.ordered = append(s.ordered, q.ID)
		s.pruneSettled()
	} else if r.principal != id.PrincipalID || r.request != string(canonical) {
		s.mu.Unlock()
		return Reply{}, fmt.Errorf("ERR-ASK-USER-CONFLICT: this call already asks a different question")
	}
	s.mu.Unlock()

	select {
	case <-r.done:
	case <-ctx.Done():
		s.mu.Lock()
		if r.reply.Outcome == "" {
			r.reply = Reply{QuestionID: r.question.ID, Outcome: OutcomeInterrupted}
			close(r.done)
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
			delete(s.byCall, callKey(Identity{OperationID: r.question.OperationID, ToolCallID: r.question.ToolCallID}))
			remaining--
			continue
		}
		kept = append(kept, id)
	}
	s.ordered = kept
}

func (s *Service) Pending(principal seam.OpaqueID) []Question {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Question, 0)
	for _, id := range s.ordered {
		r := s.byID[id]
		if r != nil && r.principal == principal && r.reply.Outcome == "" {
			question := r.question
			question.Options = append([]Option{}, question.Options...)
			out = append(out, question)
		}
	}
	return out
}

func (s *Service) Answer(principal seam.OpaqueID, answer Answer) (Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.byID[answer.QuestionID]
	if r == nil || r.principal != principal {
		return Reply{}, fmt.Errorf("ERR-ASK-USER-MISSING: question is unavailable")
	}
	if err := validateAnswer(answer, r.question); err != nil {
		return Reply{}, err
	}
	if r.reply.Outcome != "" {
		if sameRecordAnswer(r, answer) {
			return r.reply, nil
		}
		return Reply{}, fmt.Errorf("ERR-ASK-USER-CONFLICT: question was already settled")
	}
	if err := r.lifetime.Err(); err != nil {
		r.reply = Reply{QuestionID: r.question.ID, Outcome: OutcomeInterrupted}
		close(r.done)
		return Reply{}, fmt.Errorf("ERR-ASK-USER-INTERRUPTED: the agent turn has ended")
	}
	reply := Reply{QuestionID: answer.QuestionID, CommandID: answer.CommandID,
		Outcome: answer.Outcome, Selected: append([]int(nil), answer.Selected...), Text: answer.Text}
	for _, index := range answer.Selected {
		reply.Labels = append(reply.Labels, r.question.Options[index].Label)
	}
	if r.question.Secret {
		r.private = reply
		r.digest = answerDigest(answer)
		reply.Text, reply.Labels, reply.Selected = "", nil, nil
	}
	r.reply = reply
	close(r.done)
	return reply, nil
}

func sameAnswer(reply Reply, answer Answer) bool {
	if reply.CommandID != answer.CommandID || reply.Outcome != answer.Outcome || reply.Text != answer.Text || len(reply.Selected) != len(answer.Selected) {
		return false
	}
	for i, index := range reply.Selected {
		if index != answer.Selected[i] {
			return false
		}
	}
	return true
}
