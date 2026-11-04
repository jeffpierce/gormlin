package singleinstance

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// acceptFailing keeps a persistent accept failure, which retries every 100 ms,
// to one WARN on the transition into failing; repeats log at debug and the
// next good connection logs recovery at info.
var acceptFailing diag.Transition

func (h *Holder) logAcceptFailed(attrs ...any) {
	acceptFailing.Fail(h.log, slog.LevelWarn, "accept", "", "single instance accept failed", append(attrs, "module", "singleinstance",
		"root_key", h.names.Key, "effect", "a second launch cannot hand its request to this instance")...)
}

func (h *Holder) logAcceptRecovered() {
	acceptFailing.Recover(h.log, "accept", "single instance accept recovered", "module", "singleinstance", "root_key", h.names.Key)
}
