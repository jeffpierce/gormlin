package conversation

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/contextsummary"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A bounded recent set keeps idle polling from repeatedly emitting the same
// diagnostic. A changed cause or different store is a new diagnostic.
var checkpointCompatRecent struct {
	sync.Mutex
	next int
	keys [1024]checkpointCompatKey
}

type checkpointCompatKey struct {
	store                    *Store
	conversation, checkpoint seam.OpaqueID
	cause, status            string
}

func (s *Store) logCheckpointCompatibility(cp seam.ContextCheckpoint, compat contextsummary.Result) {
	key := checkpointCompatKey{s, cp.ConversationID, cp.ID, compat.Cause, compat.Status}
	checkpointCompatRecent.Lock()
	for _, seen := range checkpointCompatRecent.keys {
		if seen == key {
			checkpointCompatRecent.Unlock()
			return
		}
	}
	checkpointCompatRecent.keys[checkpointCompatRecent.next] = key
	checkpointCompatRecent.next = (checkpointCompatRecent.next + 1) % len(checkpointCompatRecent.keys)
	checkpointCompatRecent.Unlock()
	method := cp.Method
	if method != "" && method != seam.ContextSummaryMethod && method != contextsummary.LegacyMethod {
		method = "unsupported_method"
	}
	effect := "legacy narrative used; retained source envelope ignored"
	if !compat.Usable() {
		effect = "checkpoint skipped; trying older eligible checkpoints or full retained history"
	}
	attrs := []any{"module", "conversation", "checkpoint_id", cp.ID, "conversation_id", cp.ConversationID,
		"covered_generation", cp.CoveredGeneration, "method", method, "compatibility", compat.Status,
		"cause", compat.Cause, "summary_bytes", compat.SummaryBytes, "narrative_bytes", compat.NarrativeBytes, "effect", effect}
	if !compat.Usable() {
		s.log.Warn("conversation: context checkpoint passed over", attrs...)
		return
	}
	s.log.Info("conversation: legacy context checkpoint decoded", attrs...)
}
