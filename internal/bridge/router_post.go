package bridge

import (
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// postState treats page delivery as best-effort while retaining real live
// channel refusals for the producer to report.
func (r *Router) postState(kind string, payload any, correlationID string) error {
	if err := r.ch.PostToPage(seam.ModuleBrowser, kind, payload); err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			log := r.log
			if log == nil {
				log = slog.Default()
			}
			log.Info("bridge.page_closed", "module", string(seam.ModuleBridge),
				"op_id", correlationID, "decision", "page_closed", "cause", "io.ErrClosedPipe",
				"correlation_id", correlationID, "kind", kind)
			return nil
		}
		return err
	}
	return nil
}
