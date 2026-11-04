package seam

import "encoding/json"

// PageChannel decouples the bridge from the shell: the shell posts typed
// messages to the page and registers a handler for messages coming back.
// Implemented by internal/bridge over the native engine's own script/web
// message APIs.
//
// ADR-0003: there is no CDP transport, control path, inspection path, or
// fallback behind this interface. A DevTools relay or
// CallDevToolsProtocolMethod implementation is a contract violation, not a
// shortcut.
type PageChannel interface {
	// PostToPage sends one typed message to the page. payload must marshal to
	// JSON; it never carries credential material.
	PostToPage(kind string, payload any) error
	// OnPageMessage registers the handler for inbound page messages. Page
	// content is untrusted input: the handler validates kind and raw before
	// acting on either.
	OnPageMessage(handler func(kind string, raw json.RawMessage))
}

// ModulePageChannel is a PageChannel that can post a message under a named debug
// module, so the dispatch lines of routine polling replies log there.
type ModulePageChannel interface {
	PageChannel
	PostToPageIn(module ModuleName, kind string, payload any) error
}
