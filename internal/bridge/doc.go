// Package bridge is the in-process typed DOM bridge the host installs at
// document creation, carrying messages between Go and the shell page over the
// native engine's own script and web-message APIs. Its contract is ADR-0003:
// the native engine plus this bridge is the whole control path, and CDP is not
// a transport, control path, inspection path, or fallback — no DevTools relay,
// no external CDP tool server, and no CallDevToolsProtocolMethod, not even as
// a shortcut when the native path is inconvenient. Every engine call marshals
// onto the owning STA thread through its dispatch queue, callbacks return
// promptly rather than blocking the pump, and page content is untrusted input
// that is validated before it reaches any authority.
//
// Debug module name: seam.ModuleBridge. Implements seam.PageChannel.
package bridge
