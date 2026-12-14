package seam

import (
	"context"
	"encoding/json"
)

// PageChannel decouples the bridge from the shell: the shell posts typed
// messages to the page and registers a handler for messages coming back.
// Implemented by internal/bridge over the native engine's own script/web
// message APIs.
//
// There is no CDP transport, control path, inspection path, or
// fallback behind this interface. A DevTools relay or
// CallDevToolsProtocolMethod implementation is a contract violation, not a
// shortcut.
type PageChannel interface {
	// PostToPage sends one typed message to the page. payload must marshal to
	// JSON; it never carries credential material. module is the debug module
	// the post's dispatch lines log under: ModuleBrowser for ordinary posts,
	// ModulePoll for the reply to a routine polling read.
	PostToPage(module ModuleName, kind string, payload any) error
	// OnPageMessage registers the handler for inbound page messages. Page
	// content is untrusted input: the handler validates kind and raw before
	// acting on either.
	OnPageMessage(handler func(kind string, raw json.RawMessage))
}

// ContextPageChannel is a PageChannel that also takes the context of one
// post. Only one thing is read from it: whether the caller runs the post as
// one try of work it makes again (diag.WithRetry), so the transport's own
// line for a failed post is a retried try, not a WARN. Its cancellation is
// not used.
type ContextPageChannel interface {
	PageChannel
	PostToPageContext(ctx context.Context, module ModuleName, kind string, payload any) error
}
