package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// A release is authoritative only for this exact pre-exposure claim attempt.
type inboxClaimKey struct {
	item, operation, claim seam.OpaqueID
	boundary               seam.InboxBoundary
	sequence               uint64
}

func inboxClaimIdentity(item, operation, claim seam.OpaqueID, boundary seam.InboxBoundary, sequence uint64) (inboxClaimKey, bool) {
	if item == "" || operation == "" || claim == "" || (boundary == "next_turn" && sequence != 0) || (boundary == "tool_round" && sequence == 0) || (boundary != "next_turn" && boundary != "tool_round") {
		return inboxClaimKey{}, false
	}
	return inboxClaimKey{item, operation, claim, boundary, sequence}, true
}

type inboxClaimLocation struct {
	conversation seam.OpaqueID
	key          inboxClaimKey
}

// History is considered in transcript order. A malformed or legacy claim is
// conservative evidence of a claim; an unpaired abort grants no authority.
type inboxClaimHistory struct {
	open   map[inboxClaimLocation]bool
	legacy map[seam.OpaqueID]bool
}

func (h *inboxClaimHistory) observe(conversation, item, operation, claim seam.OpaqueID, boundary seam.InboxBoundary, sequence uint64, abort bool) {
	key, valid := inboxClaimIdentity(item, operation, claim, boundary, sequence)
	if !valid {
		if !abort && item != "" {
			if h.legacy == nil {
				h.legacy = make(map[seam.OpaqueID]bool)
			}
			h.legacy[item] = true
		}
		return
	}
	if h.open == nil {
		h.open = make(map[inboxClaimLocation]bool)
	}
	location := inboxClaimLocation{conversation, key}
	if abort {
		if h.open[location] {
			h.open[location] = false
		}
	} else {
		h.open[location] = true
	}
}

func (h *inboxClaimHistory) claimed(item seam.OpaqueID) bool {
	if h.legacy[item] {
		return true
	}
	for location, open := range h.open {
		if open && location.key.item == item {
			return true
		}
	}
	return false
}
