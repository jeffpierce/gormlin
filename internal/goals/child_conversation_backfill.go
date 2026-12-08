package goals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) recoverRetainedChildConversations(ctx context.Context) error {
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
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	for origin, goal := range unlinked {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Active assignment heads omit the result payload. The exact retained
		// lookup also covers a child job archived before upgrading.
		conversation, err := readAssignmentConversation(jobs, origin)
		if err != nil {
			s.logWarn("goal child assignment backfill deferred", "receipt", true, "goal_id", goal, "origin", origin, "cause", err.Error())
			return err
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
			return err
		}
	}
	return nil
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
