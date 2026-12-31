package codex

import "github.com/jeffpierce/gormlin/internal/seam"

// ReplaysHistoryFor tells the message authority whether this dispatch sends
// earlier images as media. Codex never does: a resumed thread holds Codex's
// own history, and a new thread's carried conversation names earlier images
// in a text note (threadSeed); only the current input's images are sent.
func (*Adapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the operation-scoped factory.
func (*FactoryAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the production managed wrapper.
func (*ManagedAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

func replaysHistory(seam.DispatchRequest) bool { return false }

// AttachmentWireLimits leaves the same frame margin as fitImageInputs. A
// structured context travels as JSON inside a JSON string: '<' can become
// \u003c in the packet and \\u003c on the wire (seven bytes, not six).
func (*Adapter) AttachmentWireLimits() (int64, bool)        { return attachmentWireLimits() }
func (*FactoryAdapter) AttachmentWireLimits() (int64, bool) { return attachmentWireLimits() }
func (*ManagedAdapter) AttachmentWireLimits() (int64, bool) { return attachmentWireLimits() }

func attachmentWireLimits() (bodyBytes int64, nestedJSON bool) {
	return codexFrameBytes - frameMarginBytes, true
}
