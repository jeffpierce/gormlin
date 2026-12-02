package palace

// receipt_slot_chain.go - Gormlin-native; nothing ported. The slots one
// embedding receipt may occupy: its key, then key+receiptCollisionSuffix+N for
// N >= 1 (embeddingReceiptSlot, semantic_embed.go). A trimming checkpoint
// (receipt_retention.go) drops receipts anywhere in a chain, so a chain has
// holes and a surviving slot's N can exceed the map's size (k_review3).

import (
	"sort"
	"strconv"
	"strings"
)

// receiptChainOwn is where the same logical receipt already sits in a chain.
type receiptChainOwn struct {
	slot  string   // the lowest-N copy; "" when none
	n     int      // its N, 0 for the key itself
	other []string // further copies (stores written by c47181f4c), left for trimming
}

// ownReceiptSlots finds every slot of key's chain that holds the same logical
// receipt as next (otherReceiptReason == ""), in one pass over receipts. A key
// is in the chain only if it is key itself or key+suffix+N spelled exactly as
// strconv.Itoa(N) with N >= 1, which is how embeddingReceiptSlot writes it; a
// longer key with that prefix belongs to another chain. The lowest N wins, so
// the choice depends only on the map's contents.
func ownReceiptSlots(receipts map[string]semanticEmbeddingReceipt, key string, next semanticEmbeddingReceipt) receiptChainOwn {
	prefix := key + receiptCollisionSuffix
	own := receiptChainOwn{n: -1}
	for k, existing := range receipts {
		n := 0
		if k != key {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			rest := k[len(prefix):]
			v, err := strconv.Atoi(rest)
			if err != nil || v < 1 || strconv.Itoa(v) != rest {
				continue
			}
			n = v
		}
		if otherReceiptReason(existing, next) != "" {
			continue
		}
		if own.n < 0 || n < own.n {
			if own.n >= 0 {
				own.other = append(own.other, own.slot)
			}
			own.slot, own.n = k, n
		} else {
			own.other = append(own.other, k)
		}
	}
	if own.n < 0 {
		own.n = 0
	}
	return own
}

// firstFreeReceiptSlot is the first key of key's chain that receipts does not
// hold. The probed keys are pairwise distinct and the map is not written
// during the walk (the caller holds the Store lock), so at most len(receipts)
// of the len(receipts)+1 probed can be taken: the loop returns by
// n == len(receipts).
func firstFreeReceiptSlot(receipts map[string]semanticEmbeddingReceipt, key string) (string, int) {
	for n := 0; ; n++ {
		slot := key
		if n > 0 {
			slot = key + receiptCollisionSuffix + strconv.Itoa(n)
		}
		if _, taken := receipts[slot]; !taken {
			return slot, n
		}
	}
}

// logOwnReceiptSlot says, at DEBUG, when the write lands in its own slot past a
// hole in the chain or when the chain holds the same receipt more than once.
func (s *Store) logOwnReceiptSlot(key string, own receiptChainOwn, free string, freeN int, next semanticEmbeddingReceipt) {
	if s == nil || s.log == nil || own.slot == "" {
		return
	}
	if freeN < own.n {
		s.log.Debug("palace embedding receipt replaced in its own slot past a free slot in its key chain",
			"module", "palace", "action", "embed", "command_id", next.CommandID, "database", next.Database, "memory_id", next.MemoryID,
			"receipt_key", key, "stored_key", own.slot, "free_key", free, "cause", "own_slot_past_free_slot",
			"effect", "own receipt replaced in place; the free slot stays empty")
	}
	if len(own.other) > 0 {
		sort.Strings(own.other)
		s.log.Debug("palace embedding receipt held in several slots of its key chain; the lowest is replaced",
			"module", "palace", "action", "embed", "command_id", next.CommandID, "database", next.Database, "memory_id", next.MemoryID,
			"receipt_key", key, "stored_key", own.slot, "other_copies", len(own.other), "other_keys", own.other,
			"cause", "receipt_duplicated_in_key_chain", "effect", "other copies kept unchanged until a checkpoint trim drops them")
	}
}
