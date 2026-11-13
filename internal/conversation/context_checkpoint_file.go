package conversation

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextCheckpointFile holds every saved compaction checkpoint, one JSON
// object per line, appended when the checkpoint is made.
const contextCheckpointFile = "context/checkpoints.jsonl"

// maxLoadedCheckpoints bounds what one start reads back; the newest are kept.
const maxLoadedCheckpoints = 4096

// loadContextCheckpoints reads the saved checkpoints back into the hub at
// start. Without it a compaction lasted only as long as the process: after any
// restart the whole transcript went to the provider again and compaction
// started over (project lead, 2026-11-10; 340,767 input tokens on the first request of
// a turn after a restart, twice in twenty minutes).
func loadContextCheckpoints(l *homes.Homes, log *slog.Logger) {
	if l == nil || l.Files == nil {
		return
	}
	var saved []seam.ContextCheckpoint
	unreadable := 0
	err := l.Files.ReadJSONL(contextCheckpointFile, func(line []byte) error {
		var cp seam.ContextCheckpoint
		if json.Unmarshal(line, &cp) != nil || cp.ID == "" {
			unreadable++
			return nil
		}
		saved = append(saved, cp)
		return nil
	})
	dropped := 0
	if len(saved) > maxLoadedCheckpoints {
		dropped = len(saved) - maxLoadedCheckpoints
		saved = saved[dropped:]
	}
	hub.mu.Lock()
	known := make(map[seam.OpaqueID]bool, len(hub.checkpoints))
	for _, cp := range hub.checkpoints {
		known[cp.ID] = true
	}
	added := 0
	for _, cp := range saved {
		if !known[cp.ID] {
			known[cp.ID] = true
			hub.checkpoints = append(hub.checkpoints, cp)
			added++
		}
	}
	hub.mu.Unlock()
	if err != nil || unreadable > 0 || dropped > 0 {
		log.Warn("conversation: context checkpoints loaded with losses", "module", "conversation", "loaded", added,
			"unreadable_lines", unreadable, "over_bound_dropped", dropped, "cause", err,
			"effect", "a conversation whose checkpoint was lost sends its whole transcript and compacts again")
		return
	}
	log.Info("conversation: context checkpoints loaded", "module", "conversation", "receipt", true, "loaded", added)
}
