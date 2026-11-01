package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// liveCompaction is the in-process record of one native compaction request. It
// is possible-issued evidence while this process runs; nothing of it survives.
type liveCompaction struct {
	intent  seam.NativeContextCompactionIntent
	state   string
	cause   *seam.UnderlyingCause
	created time.Time
	updated time.Time
}

// compactionStateOf is the state of an operation's native compaction ("" when
// it never began one).
func compactionStateOf(operationID seam.OpaqueID) string {
	live.mu.Lock()
	defer live.mu.Unlock()
	if c, ok := live.compactions[operationID]; ok {
		return c.state
	}
	return ""
}

func isUnresolvedCompaction(state string) bool {
	return state == seam.NativeCompactionPending || state == seam.NativeCompactionInterrupted
}
