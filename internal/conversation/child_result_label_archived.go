package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultPlainAgent names the child of a result whose job record is gone
// (deleted by hand or by a person): the card still reads in plain words.
const childResultPlainAgent = "a worker"

// archivedChildLabel is what a card label needs from an archived child's
// record: its title and its standing agent. Nothing else is kept.
type archivedChildLabel struct {
	title string
	agent seam.OpaqueID
	child seam.OpaqueID
}

// archivedChildLabelIndex maps result ids to the labels of archived children.
// The live child state holds only active children (child_state_load.go), so a
// card whose child was archived is named from here. Each archived child job is
// read at most once per process: a lookup that misses reads only the archived
// ids it has not read yet. mu is this index's own; no jobs lock is held across
// the reads (ArchivedIDs takes none, ReadRetainedKind holds it only to place).
type archivedChildLabelIndex struct {
	mu      sync.Mutex
	read    map[string]struct{}
	results map[seam.OpaqueID]archivedChildLabel
}

var archivedChildLabels = struct {
	mu     sync.Mutex
	byJobs map[*jobfiles.Store]*archivedChildLabelIndex
}{byJobs: map[*jobfiles.Store]*archivedChildLabelIndex{}}

func archivedChildLabelsFor(jobs *jobfiles.Store) *archivedChildLabelIndex {
	archivedChildLabels.mu.Lock()
	defer archivedChildLabels.mu.Unlock()
	idx := archivedChildLabels.byJobs[jobs]
	if idx == nil {
		idx = &archivedChildLabelIndex{read: map[string]struct{}{}, results: map[seam.OpaqueID]archivedChildLabel{}}
		archivedChildLabels.byJobs[jobs] = idx
	}
	return idx
}

// childResultMissing reports whether a label read failed only because no
// active child holds the result (navigationProducer, readChildResult).
func childResultMissing(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing && typed.UnderlyingCause.Type == "child_result_missing"
}

// readFallbackChildResultLabel names a result no active child holds: from its
// archived child's record when there is one, otherwise with a plain label.
func (s *Store) readFallbackChildResultLabel(ctx context.Context, resultID seam.OpaqueID) (seam.ChildResultLabel, error) {
	found, ok, err := s.archivedChildResultLabel(ctx, resultID)
	if err != nil {
		return seam.ChildResultLabel{}, err
	}
	if !ok {
		childLog(s).Info("conversation.child.result_label_plain", "module", "conversation", "result_id", resultID,
			"cause", "no active or archived child job holds this result; its job record was deleted",
			"effect", "the card names '"+childResultPlainAgent+"' with no title")
		return seam.ChildResultLabel{SchemaVersion: seam.ChildResultLabelSchema, ResultID: resultID, Agent: childResultPlainAgent}, nil
	}
	return s.childResultLabel(ctx, resultID, found.title, found.agent, found.child, "archived"), nil
}

// childResultLabel names the child's agent by its display name (its id when it
// has none or the name cannot be read) and logs which record the label came from.
func (s *Store) childResultLabel(ctx context.Context, resultID seam.OpaqueID, title string, agentID, child seam.OpaqueID, record string) seam.ChildResultLabel {
	agent, source := string(agentID), "agent_id"
	if name, nameErr := s.agentDisplayName(ctx, agentID); nameErr != nil {
		childLog(s).Debug("conversation.child.result_label_agent_unnamed", "module", "conversation", "result_id", resultID,
			"standing_agent_id", agentID, "cause", nameErr.Error(), "effect", "the label names the agent by its id")
	} else if name != "" {
		agent, source = name, "display_name"
	}
	childLog(s).Debug("conversation.child.result_label_read", "module", "conversation", "result_id", resultID, "record", record,
		"child_conversation_id", child, "title_present", title != "", "agent_source", source)
	return seam.ChildResultLabel{SchemaVersion: seam.ChildResultLabelSchema, ResultID: resultID, Title: title, Agent: agent}
}

// archivedChildResultLabel finds resultID among archived children, reading the
// archived child jobs this process has not read yet when it is not indexed.
func (s *Store) archivedChildResultLabel(ctx context.Context, resultID seam.OpaqueID) (archivedChildLabel, bool, error) {
	idx := archivedChildLabelsFor(s.homes.Jobs)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if found, ok := idx.results[resultID]; ok {
		return found, true, nil
	}
	started := time.Now()
	ids, err := s.homes.Jobs.ArchivedIDs(ctx, childJobKind)
	if err != nil {
		childLog(s).Warn("conversation.child.result_label_archive_unlisted", "module", "conversation", "result_id", resultID,
			"cause", err.Error(), "effect", "the card names the agent by its id")
		return archivedChildLabel{}, false, err
	}
	read, indexed, skipped := 0, 0, 0
	for _, id := range ids {
		if _, done := idx.read[id]; done {
			continue
		}
		if err := ctx.Err(); err != nil {
			return archivedChildLabel{}, false, err
		}
		job, archived, hasBody, readErr := s.homes.Jobs.ReadRetainedKind(id, childJobKind)
		switch {
		case jobfiles.IsMissing(readErr):
			continue // deleted after the listing: nothing to name it from
		case readErr == nil && !archived:
			continue // restored after the listing: the live child state names it
		}
		read++
		idx.read[id] = struct{}{}
		labels, cause := archivedChildLabelsOf(job, hasBody, readErr)
		if cause != "" {
			skipped++
			childLog(s).Info("conversation.child.result_label_archive_unreadable", "module", "conversation", "job_id", id,
				"cause", cause, "effect", "results of this archived child are named with a plain label")
			continue
		}
		for rid, label := range labels {
			idx.results[rid] = label
			indexed++
		}
	}
	found, ok := idx.results[resultID]
	level := slog.LevelDebug
	if read > 0 { // a fill that opened files is worth seeing; a miss that only listed names is not
		level = slog.LevelInfo
	}
	childLog(s).Log(ctx, level, "conversation.child.result_label_archive_read", "module", "conversation", "result_id", resultID, "found", ok,
		"archived_children", len(ids), "jobs_read", read, "results_indexed", indexed, "jobs_unreadable", skipped,
		"elapsed_ms", time.Since(started).Milliseconds())
	return found, ok, nil
}

// archivedChildLabelsOf reads the labels of one archived child job. A result
// is named from it only when it belongs to this child's own admission, as the
// archived delivery review checks (child_archived_delivery.go).
func archivedChildLabelsOf(job jobfiles.Job, hasBody bool, readErr error) (map[seam.OpaqueID]archivedChildLabel, string) {
	if readErr != nil {
		return nil, readErr.Error()
	}
	if !hasBody || job.Kind != childJobKind {
		return nil, "the archived file holds another kind of job"
	}
	var rec struct {
		Admission struct {
			WorkOriginID seam.OpaqueID               `json:"work_origin_id"`
			Producer     seam.WorkProducerIdentity   `json:"producer"`
			Child        seam.ConversationCoordinate `json:"child"`
		} `json:"admission"`
		Command struct {
			Title string `json:"title"`
		} `json:"command"`
		Results []struct {
			ResultID          seam.OpaqueID               `json:"result_id"`
			ChildWorkOriginID seam.OpaqueID               `json:"child_work_origin_id"`
			Producer          seam.WorkProducerIdentity   `json:"producer"`
			Child             seam.ConversationCoordinate `json:"child"`
		} `json:"results"`
	}
	if err := json.Unmarshal(job.Body, &rec); err != nil {
		return nil, "decode child assignment: " + err.Error()
	}
	if rec.Admission.WorkOriginID == "" || string(rec.Admission.WorkOriginID) != job.ID {
		return nil, "the child assignment names another origin"
	}
	out := make(map[seam.OpaqueID]archivedChildLabel, len(rec.Results))
	for _, r := range rec.Results {
		if r.ResultID == "" || r.ChildWorkOriginID != rec.Admission.WorkOriginID || r.Producer != rec.Admission.Producer {
			continue
		}
		agent, child := r.Child.StandingAgentID, r.Child.ConversationID
		if agent == "" {
			agent, child = rec.Admission.Child.StandingAgentID, rec.Admission.Child.ConversationID
		}
		out[r.ResultID] = archivedChildLabel{title: rec.Command.Title, agent: agent, child: child}
	}
	return out, ""
}
