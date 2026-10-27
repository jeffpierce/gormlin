package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalDAGRuns observes every canonical Jobs submission whose immutable
// caller operation has a selected snapshot for this Goal and recorded target
// chain. There is intentionally no page limit: omission could continue early.
func (s *Store) ReadGoalDAGRuns(ctx context.Context, q seam.GoalDAGRunQuery) ([]seam.GoalDAGRunObservation, error) {
	if s == nil || q.GoalID == "" || q.PrincipalID == "" || q.StandingAgentID == "" || len(q.TargetConversationIDs) == 0 {
		return nil, invalid("goal_runs_scope", "The exact selected Goal and recorded target chain are required.")
	}
	allowed := make(map[string]struct{}, len(q.TargetConversationIDs))
	for _, id := range q.TargetConversationIDs {
		if id == "" {
			return nil, invalid("goal_runs_scope", "The recorded Goal target chain contains an empty conversation.")
		}
		allowed[string(id)] = struct{}{}
	}
	snapshots, err := s.joinGoalSnapshots(ctx, q)
	if err != nil {
		return nil, err
	}
	var runs []*runDoc
	if err = s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if r.CallerOperationID != "" {
				c, err := cloneRun(r)
				if err != nil {
					return err
				}
				runs = append(runs, c)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var out []seam.GoalDAGRunObservation
	for _, r := range runs {
		for _, snap := range snapshots {
			if snap.OperationID != r.CallerOperationID {
				continue
			}
			switch snap.WorkRole {
			case "primary":
				if _, inChain := allowed[snap.ConversationID]; !inChain {
					continue
				}
			case "delegated":
				// A delegated caller's own conversation is outside the Goal owner's
				// primary target chain. Its exact child-origin link and selected
				// parent snapshot are the authoritative link back to that Goal.
				if snap.ParentOperationID == "" || snap.WorkOriginID == "" || snap.LinkedChildOriginID != snap.WorkOriginID ||
					snap.ParentGoalID != string(q.GoalID) || snap.ParentGoalRevision != snap.GoalRevision ||
					snap.ParentPrincipalID != string(q.PrincipalID) || snap.ParentStandingAgentID != string(q.StandingAgentID) ||
					(snap.ParentWorkRole != "primary" && snap.ParentWorkRole != "delegated") {
					return nil, invalid("goal_runs_delegated_lineage", "A delegated Jobs caller lacks its exact selected Goal parent and child-origin link.")
				}
			default:
				continue
			}
			if r.Principal != string(q.PrincipalID) || string(r.Parent.ConversationID) != snap.ConversationID || r.CallerToolCallID == "" ||
				!validGoalRequestDigest(r.CallerRequestHash) || r.State == "" || r.Revision < 1 || snap.GoalRevision == 0 {
				return nil, invalid("goal_runs_provenance", "A Jobs run for this accepted caller has inconsistent immutable provenance.")
			}
			actor, actorErr := s.acceptedDAGCallerActor(ctx, seam.OpaqueID(r.CallerOperationID), r.CallerToolCallID, q.PrincipalID)
			if actorErr != nil {
				return nil, actorErr
			}
			accepted, callerErr := s.conversations.ReadAcceptedToolCaller(ctx, actor)
			if callerErr != nil || accepted.OperationID != seam.OpaqueID(r.CallerOperationID) || accepted.State != seam.AcceptanceAccepted ||
				accepted.ConversationID != r.Parent.ConversationID || accepted.StandingAgentID != seam.OpaqueID(snap.StandingAgentID) {
				return nil, invalid("goal_runs_caller", "The accepted Jobs caller does not match its canonical parent coordinates.")
			}
			stamp, parseErr := time.Parse(time.RFC3339Nano, r.CreatedAt)
			if parseErr != nil {
				return nil, invalid("goal_runs_created_at", "A Jobs run for this accepted caller has an invalid creation time.")
			}
			if terminalGoalDAGRun(r.State) {
				continue
			}
			out = append(out, seam.GoalDAGRunObservation{RunID: r.RunID, CallerOperationID: seam.OpaqueID(r.CallerOperationID),
				CallerToolCallID: seam.OpaqueID(r.CallerToolCallID), CallerRequestDigest: r.CallerRequestHash, PrincipalID: seam.OpaqueID(r.Principal),
				ParentConversationID: r.Parent.ConversationID, CallerStandingAgentID: seam.OpaqueID(snap.StandingAgentID), GoalOwnerStandingAgentID: q.StandingAgentID,
				State: r.State, Revision: r.Revision, CreatedAt: stamp.UTC(), GoalID: q.GoalID, GoalRevision: snap.GoalRevision})
		}
	}
	return out, nil
}

func validGoalRequestDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func terminalGoalDAGRun(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	default:
		return false
	}
}

var _ seam.GoalDAGRunReader = (*Store)(nil)
