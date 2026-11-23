package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"
	"time"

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

// A bounded set of locks orders each conversation independently. A chain read
// takes its distinct shards in stable order; unrelated chats normally proceed.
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
	// At goal creation, keep result publication ordered with the unfinished
	// scan so a not-yet-durable terminal result cannot erase overlap evidence.
	defer files.lockConv(string(target.ConversationID), "goal_coverage_unfinished")()
	_, path, transcriptID, err := files.state(string(target.ConversationID))
	if err != nil {
		return nil, err
	}
	state, err := readTranscriptFile(path, string(target.ConversationID), transcriptID, true)
	if err != nil {
		return nil, err
	}
	rootFound := false
	admissions, terminal := map[string]bool{}, map[string]bool{}
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factRoot {
			var root ConversationRoot
			if json.Unmarshal(line.Value, &root) != nil || rootFound || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(target.StandingAgentID) {
				return nil, fmt.Errorf("conversation: original admission coverage is unavailable")
			}
			rootFound = true
		}
		switch line.Kind {
		case "admission":
			if !rootFound {
				return nil, fmt.Errorf("conversation: admission precedes coverage root")
			}
			admissions[line.OperationID] = true
		case "result":
			terminal[line.OperationID] = true
		}
	}
	if !rootFound {
		return nil, fmt.Errorf("conversation: original admission coverage is unavailable")
	}
	var out []string
	for id := range admissions {
		if !terminal[id] {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

type goalAcceptedOperation struct {
	conversation string
	at           time.Time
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

// collectGoalAdmissions reads the actual file strictly. Normal replay tolerates
// a torn tail; a coverage observation must not silently treat it as complete.
func collectGoalAdmissions(ctx context.Context, files *TranscriptFiles, conversation seam.OpaqueID, operations map[string]goalAcceptedOperation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	state, err := strictCoverageState(files, string(conversation))
	if err != nil {
		return err
	}
	for _, line := range state.ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if line.Kind != "admission" {
			continue
		}
		var accepted struct {
			OperationID    string    `json:"operation_id"`
			ConversationID string    `json:"conversation_id"`
			CreatedAt      time.Time `json:"created_at"`
		}
		if err := json.Unmarshal(line.Accepted, &accepted); err != nil ||
			accepted.OperationID != line.OperationID || accepted.ConversationID != string(conversation) || accepted.CreatedAt.IsZero() {
			return fmt.Errorf("conversation: retained admission identity or acceptance time is unavailable")
		}
		if prior, ok := operations[line.OperationID]; ok && prior.conversation != string(conversation) {
			return fmt.Errorf("conversation: retained admission operation is present in multiple conversations")
		}
		mergeGoalAdmission(operations, line.OperationID, string(conversation), accepted.CreatedAt)
	}
	return nil
}

func mergeGoalAdmission(operations map[string]goalAcceptedOperation, id, conversation string, at time.Time) {
	prior, exists := operations[id]
	if !exists || (prior.at.IsZero() && !at.IsZero()) || (!at.IsZero() && at.Before(prior.at)) {
		operations[id] = goalAcceptedOperation{conversation: conversation, at: at}
	}
}

// coveredGoalAdmissions folds an exact goal marker in the original transcript,
// or a versioned successor root, in physical append order. It never infers
// ordering from wall-clock timestamps.
func coveredGoalAdmissions(ctx context.Context, files *TranscriptFiles, target seam.ConversationCoordinate, goalID, token seam.OpaqueID, original bool, operations map[string]goalAcceptedOperation, before map[string]bool) error {
	conversation := target.ConversationID
	if err := ctx.Err(); err != nil {
		return err
	}
	state, err := strictCoverageState(files, string(conversation))
	if err != nil {
		return err
	}
	started, found, rootFound := false, false, false
	for _, line := range state.ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if line.Kind == factKinds && original && line.Fact == factGoalAcceptedWorkStart {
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
		}
		if line.Kind == factKinds && line.Fact == factRoot {
			var root ConversationRoot
			if json.Unmarshal(line.Value, &root) != nil || rootFound || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(target.StandingAgentID) {
				return fmt.Errorf("conversation: successor admission coverage is unavailable")
			}
			rootFound = true
			if !original {
				found, started = true, true
			}
		}
		if line.Kind != "admission" {
			continue
		}
		if !started {
			if !original {
				return fmt.Errorf("conversation: successor admission precedes its coverage root")
			}
			before[line.OperationID] = true
			continue
		}
		var accepted struct {
			OperationID    string `json:"operation_id"`
			ConversationID string `json:"conversation_id"`
		}
		if json.Unmarshal(line.Accepted, &accepted) != nil || accepted.OperationID != line.OperationID || accepted.ConversationID != string(conversation) {
			return fmt.Errorf("conversation: retained admission identity is invalid")
		}
		if prior, ok := operations[line.OperationID]; ok && prior.conversation != string(conversation) {
			return fmt.Errorf("conversation: admission operation appears in multiple conversations")
		}
		operations[line.OperationID] = goalAcceptedOperation{conversation: string(conversation)}
	}
	if !found {
		return fmt.Errorf("conversation: goal admission coverage marker is unavailable")
	}
	return nil
}
