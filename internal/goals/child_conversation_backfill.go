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

func (e childBackfillFailure) Error() string {
	return fmt.Sprintf("goals: child assignment %s backfill failed: %v", e.origin, e.cause)
}
func (e childBackfillFailure) Unwrap() error { return e.cause }

func (s *Store) recoverRetainedChildConversations(ctx context.Context, candidates []convOwner) error {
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
	for _, owner := range candidates {
		knownGoals[owner.goal] = true
	}
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	var relevantErr error
	var recoveredGoals []seam.OpaqueID
	hadError := false
	for origin, goal := range unlinked {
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
			hadError = true
			failure := childBackfillFailure{goal: goal, origin: origin, cause: err}
			s.logWarn("goal child assignment backfill deferred", "receipt", true, "goal_id", goal, "child_id", origin,
				"cause_type", fmt.Sprintf("%T", err), "cause", err.Error(), "effect", "the assignment stays queued for retry")
			if knownGoals[goal] && relevantErr == nil {
				relevantErr = failure
			}
			s.armChildBackfillRetry()
			continue
		}
		if conversation == "" {
			// No retained assignment exists. A newly published active
			// assignment will still be picked up by the conversation reader.
			s.attr.mu.Lock()
			delete(s.attr.unlinkedChildren, origin)
			s.attr.mu.Unlock()
			continue
		}
		if err = s.recordChildConversation(goal, origin, conversation, "retained_child_assignment"); err != nil {
			hadError = true
			failure := childBackfillFailure{goal: goal, origin: origin, cause: err}
			if knownGoals[goal] && relevantErr == nil {
				relevantErr = failure
			}
			s.armChildBackfillRetry()
			continue
		}
		recoveredGoals = append(recoveredGoals, goal)
	}
	if !hadError {
		s.attr.mu.Lock()
		if s.attr.childBackfillTimer != nil {
			s.attr.childBackfillTimer.Stop()
			s.attr.childBackfillTimer = nil
		}
		s.attr.mu.Unlock()
		for _, goal := range recoveredGoals {
			if g, err := s.load(goal); err == nil {
				s.releaseResumedChildConversations(g)
			}
		}
	}
	return relevantErr
}

func (s *Store) armChildBackfillRetry() {
	s.attr.mu.Lock()
	defer s.attr.mu.Unlock()
	if s.attr.childBackfillTimer == nil {
		s.attr.childBackfillTimer = time.AfterFunc(5*time.Second, func() {
			s.attr.mu.Lock()
			s.attr.childBackfillTimer = nil
			s.attr.mu.Unlock()
			if err := s.recoverRetainedChildConversations(context.Background(), nil); err != nil {
				s.logWarn("goal child assignment backfill retry failed", "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
			}
		})
	}
}

func readAssignmentConversation(jobs *jobfiles.Store, origin seam.OpaqueID) (seam.OpaqueID, error) {
	head, _, err := jobs.ReadBodyHead(string(origin), "admission")
	raw := head["admission"]
	if err != nil || len(raw) == 0 {
		job, _, err := jobs.ReadRetainedKindExact("child", string(origin))
		if errors.Is(err, jobfiles.ErrRetainedEnvelopeMissing) {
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
