package seam

import (
	"context"
	"time"
)

// PalaceIndexActivity is a native Palace maintenance owner observation. It
// deliberately has no conversation or standing-agent identity: index control
// remains on the Palace run authority.
type PalaceIndexActivity struct {
	Database string    `json:"database"`
	RunID    string    `json:"run_id"`
	Attempt  int       `json:"attempt"`
	State    string    `json:"state"`
	Observed time.Time `json:"observed_at"`
}

type PalaceIndexActivitySnapshot struct {
	Runs      []PalaceIndexActivity `json:"runs"`
	Observed  time.Time             `json:"observed_at"`
	Available bool                  `json:"available"`
	Closing   bool                  `json:"closing"`
	Truncated bool                  `json:"truncated"`
	// StoreLockWaitMS and IndexLockWaitMS are how long this observation waited
	// for the store's read lock and the index service's lock. The observation
	// itself does no I/O, so a slow read is another holder, never index work:
	// naming the two waits separately is what says which holder it queued on.
	StoreLockWaitMS int64 `json:"store_lock_wait_ms,omitempty"`
	IndexLockWaitMS int64 `json:"index_lock_wait_ms,omitempty"`
}

type PalaceIndexActivityReader interface {
	ReadIndexActivity(context.Context) (PalaceIndexActivitySnapshot, error)
}
