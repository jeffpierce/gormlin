package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// postState treats page delivery as best-effort while retaining real live
// channel refusals for the producer to report.
func (r *Router) postState(kind string, payload any, correlationID string) error {
	return r.postStateContext(context.Background(), kind, payload, correlationID)
}

// postStateContext is postState for a producer that says, with ctx, whether
// it posts the state again if this post fails (a try, diag.WithRetry): the
// transport's line for a failed post is then a retried try, not a WARN.
func (r *Router) postStateContext(ctx context.Context, kind string, payload any, correlationID string) error {
	if err := postToPageContext(ctx, r.ch, seam.ModuleBrowser, kind, payload); err != nil {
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

// PostStateContext is PostState for a caller that says, with ctx, whether it
// posts the state again if this post fails (the startup loop's repost before
// its next attempt).
func (s *StartupSession) PostStateContext(ctx context.Context, status seam.StartupStatus) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, seam.SchemaStartupStatus, corr, status)
	return s.router.postStateContext(ctx, kind, payload, corr)
}

// PostReadyContext is PostReady for a caller that says, with ctx, whether it
// posts the ready state again if this post fails.
func (s *StartupSession) PostReadyContext(ctx context.Context, ready hostwire.HostReady) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, hostwire.SchemaHostReady, corr, ready)
	return s.router.postStateContext(ctx, kind, payload, corr)
}

// postToPageContext posts with ctx when ch takes the context of a post
// (seam.ContextPageChannel, the window's shell), else as before.
func postToPageContext(ctx context.Context, ch seam.PageChannel, module seam.ModuleName, kind string, payload any) error {
	if c, ok := ch.(seam.ContextPageChannel); ok {
		return c.PostToPageContext(ctx, module, kind, payload)
	}
	return ch.PostToPage(module, kind, payload)
}
