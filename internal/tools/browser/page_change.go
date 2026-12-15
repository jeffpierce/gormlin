package browser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// lastRead remembers the page the agent most recently read so a later read can
// say, as a fact, that the page changed in between. It never refuses a read:
// every read acts on whatever page is current.
type lastRead struct {
	mu   sync.Mutex
	seen bool
	page observedPage
}

type observedPage struct {
	context   seam.BrowserReadContext
	private   bool
	logURL    string
	urlDigest [sha256.Size]byte
}

type privateReadMetadataKey struct{}

// WithPrivateReadMetadata records the mode of the tab pinned by the host.
// It affects the cross-read note and diagnostics, not the authorized content
// of the current read. Page content cannot set or clear the mode.
func WithPrivateReadMetadata(ctx context.Context) context.Context {
	return context.WithValue(ctx, privateReadMetadataKey{}, true)
}

// notePageRead records this read and returns a one-line note when the page
// differs from the previous read. Private addresses are remembered only as
// an origin for diagnostics and a digest for same-document URL comparisons.
func (f *Family) notePageRead(ctx context.Context, action string, page seam.BrowserReadContext, url string) string {
	private, _ := ctx.Value(privateReadMetadataKey{}).(bool)
	current := observedPage{context: page, private: private, logURL: url}
	if private {
		current.urlDigest = sha256.Sum256([]byte(url))
		// Some ports clip the observed URL. If it ends before the authority
		// terminator, do not mistake a fragment of user info for a host.
		current.logURL = origin.OfTruncated(url)
	}
	f.read.mu.Lock()
	prev, had := f.read.page, f.read.seen
	f.read.seen, f.read.page = true, current
	f.read.mu.Unlock()
	if !had || prev == current {
		return ""
	}
	slog.InfoContext(ctx, "browser page changed since last read", "module", FamilyModule, "action", action,
		"previous_url", prev.logURL, "url", current.logURL, "same_document", prev.context == page,
		"previous_private", prev.private, "private", current.private,
		"previous_browser_id", prev.context.BrowserID, "browser_id", page.BrowserID,
		"previous_context_id", prev.context.ContextID, "context_id", page.ContextID)
	if prev.private {
		return "The page changed since your last read."
	}
	return "The page changed since your last read (it was " + clipURL(prev.logURL) + ")."
}

// forgetLastRead drops the remembered page after the agent itself navigated or
// changed tabs, so its own move is not reported back to it as news.
func (f *Family) forgetLastRead(action string) {
	switch action {
	case "navigate", "back", "forward", "reload", "home", "new_tab", "switch_tab", "close_tab":
		f.read.mu.Lock()
		f.read.seen, f.read.page = false, observedPage{}
		f.read.mu.Unlock()
	}
}

func clipURL(url string) string {
	const limit = 200
	if len(url) <= limit {
		return url
	}
	return strings.ToValidUTF8(url[:limit], "") + fmt.Sprintf("... (%d chars)", len(url))
}

// logReadMetadata records the native provenance of a computed read (context,
// revisions, input path, timing) that the agent no longer receives.
func logReadMetadata(ctx context.Context, action, inputPath string, started time.Time, page seam.BrowserReadContext,
	observedAt, tabID, targetID string, generation, revision, startRevision, documentRevision uint64, extra ...any) {
	execution := tools.ExecutionContextFrom(ctx)
	attrs := []any{"module", FamilyModule, "action", action, "operation_id", execution.OperationID,
		"tool_call_id", execution.ToolCallID, "input_path", inputPath, "scope", "main_frame",
		"browser_id", page.BrowserID, "frame_id", page.FrameID, "renderer_id", page.RendererID, "context_id", page.ContextID,
		"observed_at", observedAt, "tab_id", tabID, "target_id", targetID, "generation", generation,
		"revision", revision, "start_revision", startRevision, "document_revision", documentRevision,
		"elapsed_ms", time.Since(started).Milliseconds()}
	slog.InfoContext(ctx, "browser computed read observed", append(attrs, extra...)...)
}
