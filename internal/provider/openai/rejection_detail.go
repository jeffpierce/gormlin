package openai

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxVendorMessageBytes bounds the provider's own error sentence in logs and
// in the turn's cause chain.
const maxVendorMessageBytes = 400

var (
	vendorQuoted = regexp.MustCompile("'[^']*'|\"[^\"]*\"|`[^`]*`")
	vendorSecret = regexp.MustCompile(`\b(sk|rk|sess)-[A-Za-z0-9_\-]{6,}`)
	vendorBlob   = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{80,}`)
	vendorItemID = regexp.MustCompile(`\b(ig|rs|msg|fc|ctc)_[A-Za-z0-9]{6,}`)
)

// redactVendorMessage keeps OpenAI's error sentence readable while removing
// anything that can echo the request: a quoted value is kept only when it is
// token-shaped (an item id, a parameter path such as input[3].content, a field
// name), otherwise it becomes its size; key-shaped and long base64-shaped runs
// are replaced; the result is one line of at most maxVendorMessageBytes.
func redactVendorMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	message = vendorQuoted.ReplaceAllStringFunc(message, func(quoted string) string {
		inner := quoted[1 : len(quoted)-1]
		if boundedRejectionField(inner) == inner {
			return quoted
		}
		return quoted[:1] + "<" + strconv.Itoa(len(inner)) + " bytes>" + quoted[len(quoted)-1:]
	})
	message = vendorSecret.ReplaceAllString(message, "$1-<redacted>")
	message = vendorBlob.ReplaceAllStringFunc(message, func(run string) string {
		return "<" + strconv.Itoa(len(run)) + " chars>"
	})
	if len(message) > maxVendorMessageBytes {
		cut := maxVendorMessageBytes
		for cut > 0 && !utf8Start(message[cut]) {
			cut--
		}
		message = message[:cut] + "…"
	}
	return message
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// namedReplayedItem returns the first item id the provider's message names
// that this request sent back from history (reasoning or image items), or "".
func namedReplayedItem(message string, sent map[string]bool) string {
	for _, id := range vendorItemID.FindAllString(message, -1) {
		if sent[id] {
			return id
		}
	}
	return ""
}

// DispatchCause is the typed cause of an OpenAI HTTP rejection: the bounded
// fields plus OpenAI's own sentence, redacted, so the turn's cause chain says
// what the provider objected to. Reason names a rejection of an item Gormlin
// replayed from the chat's history; outcome presentation words it plainly.
func (e *HTTPError) DispatchCause() seam.UnderlyingCause {
	cause := seam.UnderlyingCause{Source: "provider.openai", Type: "http_rejected", Message: e.Error(),
		ProviderStatus: strconv.Itoa(e.Code), CauseChain: []string{e.Error()}}
	if e.ProviderCode != "" {
		cause.Type = e.ProviderCode
	}
	if e.ReplayedItem != "" {
		cause.Reason = ReasonReplayedItemRejected
		cause.CauseChain = append(cause.CauseChain, "replayed_item="+e.ReplayedItem)
	}
	if e.VendorMessage != "" {
		cause.CauseChain = append(cause.CauseChain, "provider_message="+e.VendorMessage)
	}
	return cause
}

// ReplayedHistoryItemRejected names the replayed item OpenAI refused, or "".
// The message authority sends the request once more: the encoder now leaves
// that item out (rejectedReplayItem), so the chat is not stuck on it.
func (e *HTTPError) ReplayedHistoryItemRejected() string { return e.ReplayedItem }

// rejectedItems remembers, for the life of the process, the history items
// OpenAI refused per account (key account + "\x00" + item id). Each entry
// costs one failed request; the set is bounded so a pathological account
// cannot grow it without limit.
var rejectedItems struct {
	sync.Mutex
	ids map[string]bool
}

const maxRejectedItems = 1024

func rememberRejectedItem(account seam.OpaqueID, id string) {
	rejectedItems.Lock()
	defer rejectedItems.Unlock()
	if rejectedItems.ids == nil || len(rejectedItems.ids) >= maxRejectedItems {
		rejectedItems.ids = map[string]bool{}
	}
	rejectedItems.ids[string(account)+"\x00"+id] = true
}

func rejectedReplayItem(account seam.OpaqueID, id string) bool {
	if id == "" {
		return false
	}
	rejectedItems.Lock()
	defer rejectedItems.Unlock()
	return rejectedItems.ids[string(account)+"\x00"+id]
}

// ReasonReplayedItemRejected: OpenAI refused an item Gormlin sent back from
// the chat's own history (for example "Item with id 'ig_…' not found. Items
// are not persisted when `store` is set to false.").
const ReasonReplayedItemRejected = "replayed_history_item_rejected"
