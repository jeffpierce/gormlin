package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// lastRead remembers the page the agent most recently read so a later read can
// say, as a fact, that the page changed in between. It never refuses a read:
// every read acts on whatever page is current.
type lastRead struct {
	mu   sync.Mutex
	seen bool
	page seam.BrowserReadContext
	url  string
}

// notePageRead records this read and returns a one-line note when the page
// differs from the one the agent last read (a new document or a new URL), or
// "" when there is nothing to say. The detail goes to the log.
func (f *Family) notePageRead(ctx context.Context, action string, page seam.BrowserReadContext, url string) string {
	f.read.mu.Lock()
	prevPage, prevURL, had := f.read.page, f.read.url, f.read.seen
	f.read.seen, f.read.page, f.read.url = true, page, url
	f.read.mu.Unlock()
	if !had || (prevPage == page && prevURL == url) {
		return ""
	}
	slog.InfoContext(ctx, "browser page changed since last read", "module", FamilyModule, "action", action,
		"previous_url", prevURL, "url", url, "same_document", prevPage == page,
		"previous_browser_id", prevPage.BrowserID, "browser_id", page.BrowserID,
		"previous_context_id", prevPage.ContextID, "context_id", page.ContextID)
	return "The page changed since your last read (it was " + clipURL(prevURL) + ")."
}

// forgetLastRead drops the remembered page after the agent itself navigated or
// changed tabs, so its own move is not reported back to it as news.
func (f *Family) forgetLastRead(action string) {
	switch action {
	case "navigate", "back", "forward", "reload", "home", "new_tab", "switch_tab", "close_tab":
		f.read.mu.Lock()
		f.read.seen = false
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
