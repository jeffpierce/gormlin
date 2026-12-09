package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Orders the accepted journal insertion and transcript admission with goal
// start publication and its goal file save. No goal callbacks run while an
// admission owns this mutex.
var acceptedWorkShards [1024]sync.Mutex

func acceptedWorkShard(conversation seam.OpaqueID) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(conversation))
	return int(h.Sum32() % uint32(len(acceptedWorkShards)))
}

func lockAcceptedWork(conversations ...seam.OpaqueID) func() {
	indices := make(map[int]bool, len(conversations))
	for _, conversation := range conversations {
		indices[acceptedWorkShard(conversation)] = true
	}
	ordered := make([]int, 0, len(indices))
	for index := range indices {
		ordered = append(ordered, index)
	}
	sort.Ints(ordered)
	for _, index := range ordered {
		acceptedWorkShards[index].Lock()
	}
	return func() {
		for i := len(ordered) - 1; i >= 0; i-- {
			acceptedWorkShards[ordered[i]].Unlock()
		}
	}
}

const factGoalAcceptedWorkStart = "goal_accepted_work_start"

type goalAcceptedWorkStart struct {
	Version     int                         `json:"version"`
	GoalID      seam.OpaqueID               `json:"goal_id"`
	Token       seam.OpaqueID               `json:"token"`
	Target      seam.ConversationCoordinate `json:"target"`
	Overlapping []string                    `json:"overlapping_operations,omitempty"`
}

func (s *Store) WithGoalAcceptedWorkStart(ctx context.Context, goalID seam.OpaqueID, target seam.ConversationCoordinate, commit func(seam.OpaqueID) error) error {
	unlock := lockAcceptedWork(target.ConversationID)
	defer unlock()
	// A stale or missing target must not prevent goal creation. It simply
	// cannot carry proof for a different or already replaced conversation.
	files, err := settledFiles(s.transcriptFiles)
	if err == nil {
		var actual seam.ConversationCoordinate
		actual, err = readCoordinate(ctx, target.ConversationID)
		if err == nil && actual != target {
			err = fmt.Errorf("goal target changed before coverage start")
		}
	}
	if err == nil {
		_, later, lookupErr := joinRolloverByPredecessor(ctx, target.ConversationID)
		if lookupErr != nil {
			err = lookupErr
		} else if later {
			err = fmt.Errorf("goal target already has a successor")
		}
	}
	var unfinished []string
	if err == nil {
		unfinished, err = coveragePriorUnfinished(ctx, files, target)
	}
	if err != nil {
		s.log.Warn("goal.accepted_work.start_unavailable", "module", "conversation", "goal_id", goalID,
			"conversation_id", target.ConversationID, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		return commit("")
	}
	start := goalAcceptedWorkStart{Version: 1, GoalID: goalID, Token: seam.NewOpaqueID(), Target: target}
	seen := make(map[string]bool)
	for _, id := range unfinished {
		seen[id] = true
		start.Overlapping = append(start.Overlapping, id)
	}
	for _, in := range activeIntentsFor(string(target.ConversationID)) {
		if !seen[in.OperationID] {
			start.Overlapping = append(start.Overlapping, in.OperationID)
		}
	}
	if err = files.AppendFact(ctx, string(target.ConversationID), factGoalAcceptedWorkStart, start); err != nil {
		s.log.Warn("goal.accepted_work.start_unavailable", "module", "conversation", "goal_id", goalID,
			"conversation_id", target.ConversationID, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		return commit("")
	}
	return commit(start.Token)
}

// Only roots created by this admission implementation establish coverage.
// An unpaired durable admission may still overlap the new goal after restart.
func coveragePriorUnfinished(ctx context.Context, files *TranscriptFiles, target seam.ConversationCoordinate) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []string
	err := readTranscriptEvidence(ctx, files, string(target.ConversationID), "goal_coverage_unfinished", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		refs, err := read.ordered(ctx,
			transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factRoot},
			transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "admission"},
			transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "result"},
		)
		if err != nil {
			return err
		}
		rootFound := false
		admissions, terminal := map[string]bool{}, map[string]bool{}
		for _, loc := range refs {
			if err := ctx.Err(); err != nil {
				return err
			}
			switch loc.Kind {
			case factKinds:
				line, err := read.line(ctx, loc)
				if err != nil {
					return err
				}
				var root ConversationRoot
				if json.Unmarshal(line.Value, &root) != nil || rootFound || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(target.StandingAgentID) {
					return fmt.Errorf("conversation: original admission coverage is unavailable")
				}
				rootFound = true
			case "admission":
				if !rootFound {
					return fmt.Errorf("conversation: admission precedes coverage root")
				}
				line, err := read.line(ctx, loc)
				if err != nil {
					return err
				}
				if !evidenceAcceptedIdentityValid(line) {
					return fmt.Errorf("conversation: retained admission identity is invalid")
				}
				admissions[loc.OperationID] = true
			case "result":
				terminal[loc.OperationID] = true
			}
		}
		if !rootFound {
			return fmt.Errorf("conversation: original admission coverage is unavailable")
		}
		for id := range admissions {
			if !terminal[id] {
				out = append(out, id)
			}
		}
		sort.Strings(out)
		return nil
	})
	return out, err
}

type goalAcceptedOperation struct {
	conversation string
}

// strictCoverageState first reconciles any uncertain append under the writer
// lock. Strict disk inspection then runs without holding that global file lock:
// a concurrent non-admission append can only make this observation incomplete.
func strictCoverageState(files *TranscriptFiles, conversation string) (*transcriptFileState, error) {
	unlock := files.lockConv(conversation, "goal_strict_coverage")
	_, path, id, err := files.state(conversation)
	unlock()
	if err != nil {
		return nil, err
	}
	return readTranscriptFile(path, conversation, id, true)
}

// collectGoalAdmissions retains admissions accepted at generation from or later.
func collectGoalAdmissions(ctx context.Context, files *TranscriptFiles, conversation seam.OpaqueID, from int64, operations map[string]goalAcceptedOperation) error {
	return walkGoalAdmissionEvidence(ctx, files, string(conversation), false, "", func(line transcriptFileLine, valid func() (bool, error)) error {
		ok, err := valid()
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("conversation: retained admission identity is unavailable")
		}
		if prior, ok := operations[line.OperationID]; ok && prior.conversation != string(conversation) {
			return fmt.Errorf("conversation: retained admission operation is present in multiple conversations")
		}
		if line.ConversationGeneration >= from {
			operations[line.OperationID] = goalAcceptedOperation{conversation: string(conversation)}
		}
		return nil
	})
}

// coveredGoalAdmissions folds an exact goal marker or a versioned successor
// root in physical append order.
func coveredGoalAdmissions(ctx context.Context, files *TranscriptFiles, target seam.ConversationCoordinate, goalID, token seam.OpaqueID, original bool, operations map[string]goalAcceptedOperation, before map[string]bool) error {
	conversation := target.ConversationID
	started, found, rootFound := false, false, false
	if !original {
		token = ""
	}
	err := walkGoalAdmissionEvidence(ctx, files, string(conversation), true, token, func(line transcriptFileLine, valid func() (bool, error)) error {
		fact := line.Fact
		if line.Kind != factKinds {
			fact = ""
		}
		switch fact {
		case factGoalAcceptedWorkStart:
			var start goalAcceptedWorkStart
			if err := json.Unmarshal(line.Value, &start); err != nil {
				return fmt.Errorf("conversation: unreadable goal coverage marker")
			}
			if start.Token == token {
				if !rootFound || found || start.Version != 1 || start.GoalID != goalID || start.Target != target {
					return fmt.Errorf("conversation: invalid goal coverage marker")
				}
				found, started = true, true
				for _, id := range start.Overlapping {
					if id == "" {
						return fmt.Errorf("conversation: invalid overlapping operation")
					}
					operations[id] = goalAcceptedOperation{conversation: string(conversation)}
				}
			}
			return nil
		case factRoot:
			var root ConversationRoot
			if json.Unmarshal(line.Value, &root) != nil || rootFound || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(target.StandingAgentID) {
				return fmt.Errorf("conversation: successor admission coverage is unavailable")
			}
			rootFound = true
			if !original {
				found, started = true, true
			}
			return nil
		}
		if !started {
			if !original {
				return fmt.Errorf("conversation: successor admission precedes its coverage root")
			}
			before[line.OperationID] = true
			return nil
		}
		ok, err := valid()
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("conversation: retained admission identity is invalid")
		}
		if prior, ok := operations[line.OperationID]; ok && prior.conversation != string(conversation) {
			return fmt.Errorf("conversation: admission operation appears in multiple conversations")
		}
		operations[line.OperationID] = goalAcceptedOperation{conversation: string(conversation)}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("conversation: goal admission coverage marker is unavailable")
	}
	return nil
}

func walkGoalAdmissionEvidence(ctx context.Context, files *TranscriptFiles, conversation string, roots bool, token seam.OpaqueID, visit func(transcriptFileLine, func() (bool, error)) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if transcriptEvidenceIndexReady {
		return readGoalAdmissionEvidence(ctx, files, conversation, roots, token, visit)
	}
	state, err := strictCoverageState(files, conversation)
	if err != nil {
		return err
	}
	for _, line := range state.ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if line.Kind != "admission" && !(line.Kind == factKinds && (roots && line.Fact == factRoot || token != "" && line.Fact == factGoalAcceptedWorkStart)) {
			continue
		}
		if err := visit(line, func() (bool, error) { return evidenceAcceptedIdentityValid(line), nil }); err != nil {
			return err
		}
	}
	return nil
}
