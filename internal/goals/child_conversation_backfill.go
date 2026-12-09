package goals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childBackfillFailure struct {
	goal, origin seam.OpaqueID
	cause        error
}

type childBackfillRetry struct {
	timer   *time.Timer
	attempt uint
	cause   string
}

func (e childBackfillFailure) Error() string {
	return fmt.Sprintf("goals: child assignment %s backfill failed: %v", e.origin, e.cause)
}
func (e childBackfillFailure) Unwrap() error { return e.cause }

func (s *Store) recoverRetainedChildConversations(ctx context.Context, candidates []convOwner) error {
	return s.recoverRetainedChildConversationsForOrigin(ctx, candidates, "")
}

func (s *Store) recoverRetainedChildConversationsForOrigin(ctx context.Context, candidates []convOwner, onlyOrigin seam.OpaqueID) error {
	if err := s.ensureAttributionIndex(); err != nil {
		return err
	}
	s.attr.childBackfillMu.Lock()
	defer s.attr.childBackfillMu.Unlock()
	s.attr.mu.Lock()
	unlinked := maps.Clone(s.attr.unlinkedChildren)
	s.attr.mu.Unlock()
	if len(unlinked) == 0 {
		return nil
	}
	knownGoals := map[seam.OpaqueID]bool{}
	knownOrigins := map[seam.OpaqueID]bool{}
	for _, owner := range candidates {
		knownGoals[owner.goal] = true
		knownOrigins[owner.origin] = true
	}
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	var relevantErr error
	var recoveredGoals []seam.OpaqueID
	for origin, goal := range unlinked {
		if onlyOrigin != "" && origin != onlyOrigin {
			continue
		}
		if len(knownGoals) != 0 && !knownGoals[goal] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Active assignment heads omit the result payload. The exact retained
		// lookup also covers a child job archived before upgrading.
		conversation, err := readAssignmentConversation(jobs, origin)
		if err != nil {
			failure := childBackfillFailure{goal: goal, origin: origin, cause: err}
			s.armChildBackfillRetry(goal, origin, err)
			if knownOrigins[origin] && relevantErr == nil {
				relevantErr = failure
			}
			continue
		}
		if conversation == "" {
			// No retained assignment exists. A newly published active
			// assignment will still be picked up by the conversation reader.
			s.attr.mu.Lock()
			delete(s.attr.unlinkedChildren, origin)
			s.attr.mu.Unlock()
			s.clearChildBackfillRetry(goal, origin)
			continue
		}
		if err = s.recordChildConversation(goal, origin, conversation, "retained_child_assignment"); err != nil {
			failure := childBackfillFailure{goal: goal, origin: origin, cause: err}
			s.armChildBackfillRetry(goal, origin, err)
			if knownOrigins[origin] && relevantErr == nil {
				relevantErr = failure
			}
			continue
		}
		s.clearChildBackfillRetry(goal, origin)
		recoveredGoals = append(recoveredGoals, goal)
	}
	for _, goal := range recoveredGoals {
		if g, err := s.load(goal); err == nil {
			s.releaseResumedChildConversations(g)
		}
	}
	return relevantErr
}

func (s *Store) armChildBackfillRetry(goal, origin seam.OpaqueID, cause error) {
	causeText := fmt.Sprintf("%T: %v", cause, cause)
	s.attr.mu.Lock()
	if s.attr.childBackfillRetries == nil {
		s.attr.childBackfillRetries = map[seam.OpaqueID]*childBackfillRetry{}
	}
	state := s.attr.childBackfillRetries[origin]
	if state == nil {
		state = &childBackfillRetry{}
		s.attr.childBackfillRetries[origin] = state
	}
	changed := state.cause != causeText
	if state.timer != nil && !changed {
		s.attr.mu.Unlock()
		return
	}
	state.cause = causeText
	if state.timer != nil {
		state.timer.Stop()
	}
	delay := childBackfillRetryDelay(state.attempt)
	state.attempt++
	state.timer = time.AfterFunc(delay, func() {
		s.attr.mu.Lock()
		if s.attr.childBackfillRetries[origin] != state {
			s.attr.mu.Unlock()
			return
		}
		state.timer = nil
		s.attr.mu.Unlock()
		if err := s.recoverRetainedChildConversationsForOrigin(context.Background(), nil, origin); err != nil {
			s.armChildBackfillRetry(goal, origin, err)
			return
		}
		s.attr.mu.Lock()
		_, stillUnlinked := s.attr.unlinkedChildren[origin]
		s.attr.mu.Unlock()
		if !stillUnlinked {
			s.clearChildBackfillRetry(goal, origin)
		}
	})
	s.attr.mu.Unlock()
	if changed {
		s.logWarn("goal child assignment backfill state changed", "receipt", true, "goal_id", goal, "child_id", origin,
			"state", "retrying", "retry_delay_ms", delay.Milliseconds(), "cause_type", fmt.Sprintf("%T", cause),
			"cause", cause.Error(), "effect", "this assignment stays queued while its retry backs off")
	}
}

func childBackfillRetryDelay(attempt uint) time.Duration {
	const initial = 5 * time.Second
	const capDelay = 5 * time.Minute
	if attempt >= 6 {
		return capDelay
	}
	delay := initial << attempt
	if delay > capDelay {
		return capDelay
	}
	return delay
}

func (s *Store) clearChildBackfillRetry(goal, origin seam.OpaqueID) {
	s.attr.mu.Lock()
	state := s.attr.childBackfillRetries[origin]
	if state != nil {
		if state.timer != nil {
			state.timer.Stop()
		}
		delete(s.attr.childBackfillRetries, origin)
	}
	s.attr.mu.Unlock()
	if state != nil {
		s.logEvent("goal child assignment backfill state changed", "receipt", true, "goal_id", goal, "child_id", origin,
			"state", "recovered", "effect", "the retained assignment is linked to its conversation")
	}
}

func readAssignmentConversation(jobs *jobfiles.Store, origin seam.OpaqueID) (seam.OpaqueID, error) {
	head, _, err := jobs.ReadBodyHead(string(origin), "admission")
	raw := head["admission"]
	headErr := err
	if err != nil || len(raw) == 0 {
		job, _, err := jobs.ReadRetainedKindExact("child", string(origin))
		if errors.Is(err, jobfiles.ErrRetainedEnvelopeMissing) {
			if headErr != nil && !jobfiles.IsMissing(headErr) {
				return "", headErr
			}
			return "", nil
		}
		if err != nil {
			return "", err
		}
		var body struct {
			Admission json.RawMessage `json:"admission"`
		}
		if err = json.Unmarshal(job.Body, &body); err != nil {
			return "", err
		}
		raw = body.Admission
	}
	var ad seam.ChildAdmission
	if err := json.Unmarshal(raw, &ad); err != nil {
		return "", err
	}
	if ad.WorkOriginID != origin || ad.Child.ConversationID == "" {
		return "", fmt.Errorf("goals: child assignment %s has incomplete or conflicting identity", origin)
	}
	return ad.Child.ConversationID, nil
}
