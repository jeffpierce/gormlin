package dag

import (
	"context"
)

type taskNoteDoc struct {
	Text      string `json:"text"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}

type reviewContextDoc struct {
	Decision string `json:"decision,omitempty"`
	Reasons  string `json:"reasons,omitempty"`
	Ruling   string `json:"ruling,omitempty"`
	Actor    string `json:"actor,omitempty"`
	RuledAt  string `json:"ruled_at,omitempty"`
}

type attemptInputContext struct {
	Kind  string `json:"kind"`
	Bytes int    `json:"bytes"`
	Text  string `json:"text,omitempty"`
}

func (s *Store) logAttemptInputContext(ctx context.Context, runID, taskID, attemptID string, contexts []attemptInputContext) {
	log := s.admissionLogger(ctx)
	for _, c := range contexts {
		log.Info("DAG orchestrator context attached to attempt input", "module", "dag", "receipt", true,
			"run_id", runID, "task_id", taskID, "attempt_id", attemptID, "kind", c.Kind, "bytes", c.Bytes)
	}
}
