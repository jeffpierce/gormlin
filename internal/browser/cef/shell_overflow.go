//go:build windows || darwin || linux

package cef

import (
	"encoding/json"
)

// shellOverflowMaxPeek bounds how large a message is parsed to learn what it is.
// A control press is a few hundred bytes; a message beyond this is treated as
// a non-command and reported as dropped.
const shellOverflowMaxPeek = 1 << 20

// inboundOverflow handles a page message that found the inbound queue full.
//
// Before: the message was dropped and only a reason code was logged, so a Stop
// lost in a burst never arrived and the page, which waits without a deadline,
// never knew. Now: a command is handed to the callback directly, outside the
// queue (the callback already runs each page message on its own goroutine, so
// the queue is a hand-off and not an ordering guarantee), and the log says it
// was delivered and why. Only a non-command (a read, which the page re-asks
// under its own deadline) is dropped, and the log names its schema, correlation
// id and the queue depth.
func (b *shellChannelBinding) inboundOverflow(message string) {
	kind, schema, correlation := peekShellEnvelope(message)
	depth, capacity := len(b.queue), cap(b.queue)
	if kind == "command" {
		go b.host.log.Warn("cef.shell.inbound_queue_full", "module", moduleBrowser, "handle", b.handle,
			"kind", kind, "schema", schema, "correlation_id", correlation, "queue_depth", depth, "queue_capacity", capacity,
			"effect", "command delivered directly, not dropped")
		go func() {
			select {
			case <-b.stop:
			default:
				b.cb(message)
			}
		}()
		return
	}
	go b.host.log.Warn("cef.shell.inbound_queue_full", "module", moduleBrowser, "handle", b.handle,
		"kind", kind, "schema", schema, "correlation_id", correlation, "queue_depth", depth, "queue_capacity", capacity,
		"effect", "message dropped; the page's own deadline re-asks")
}

// peekShellEnvelope reads kind, schema_version and correlation_id of one page
// message. Anything it cannot read comes back empty (and is not a command).
func peekShellEnvelope(message string) (kind, schema, correlation string) {
	if len(message) > shellOverflowMaxPeek {
		return "", "", ""
	}
	var head struct {
		Kind          string `json:"kind"`
		SchemaVersion string `json:"schema_version"`
		CorrelationID string `json:"correlation_id"`
	}
	if json.Unmarshal([]byte(message), &head) != nil {
		return "", "", ""
	}
	return head.Kind, head.SchemaVersion, head.CorrelationID
}
