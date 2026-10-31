package palace

// memory_receipt_retention.go — the eviction order for the MemoryReceipts
// family, split out of memory_operator_mutation.go for the 300-line rule
// (named in this file per that rule: the provenance is W-native, not a
// ported quarry split, so there is no quarry path to cite).
//
// W-native file, written for MutateMemory in memory_operator_mutation.go.
// contracts/catalog/command-receipt-retention.v1.md is the authority and this
// is its order, unchanged: evict in ascending SavedAt, ties by ascending
// command id, a receipt whose SavedAt cannot be read first because it can no
// longer be ordered, nothing inside the 24-hour floor, and never the command
// in progress. The order is fully determined by durable fields, so two hosts
// reading one snapshot evict the same receipts. Nothing here reads a record.
//
// This mirrors maintenance_receipt_retention.go's evictMaintenanceFamily
// exactly, adapted at one seam: MemoryReceipts is one map holding one family
// (no Family field distinguishes members, unlike MaintenanceReceipts, which
// holds several), so this walks the whole map rather than filtering by
// family first. maintenanceReceiptBound and maintenanceReceiptFloor
// (maintenance_receipts.go) are reused unchanged — retention is one rule for
// every command family in this snapshot, not a number restated per file.

import (
	"sort"
	"time"
)

// memoryReceiptEvictionOutcome is what one eviction pass did to the
// MemoryReceipts family, for memoryReceiptRetention's log line.
type memoryReceiptEvictionOutcome struct {
	populationBefore, populationAfter int
	evicted, insideFloor              int
	oldestRetained                    string
	overflow                          bool
}

// evictMemoryReceipts bounds the MemoryReceipts family inside rows, in place,
// and reports what it did. rows is the caller's own clone, so this runs
// inside the same clone-flush write as the write that may have overflowed the
// family; there is no separate sweep and no eviction on a read path.
// currentKey is the receipt KEY (receiptKeyFor) of the command in progress,
// not its bare command id: rows is keyed by (principal, command_id).
func evictMemoryReceipts(rows map[string]memoryMutationReceipt, currentKey string, now time.Time) memoryReceiptEvictionOutcome {
	outcome := memoryReceiptEvictionOutcome{populationBefore: len(rows), populationAfter: len(rows)}
	if len(rows) > maintenanceReceiptBound {
		eligible := make([]memoryMutationReceipt, 0, len(rows))
		for _, receipt := range rows {
			if memoryReceiptKey(receipt) == currentKey {
				continue
			}
			if saved, ok := memoryReceiptSavedAt(receipt); ok && now.Sub(saved) < maintenanceReceiptFloor {
				continue
			}
			eligible = append(eligible, receipt)
		}
		sort.Slice(eligible, func(i, j int) bool { return memoryReceiptEvictionLess(eligible[i], eligible[j]) })
		for _, receipt := range eligible {
			if outcome.populationAfter <= maintenanceReceiptBound {
				break
			}
			delete(rows, memoryReceiptKey(receipt))
			outcome.populationAfter--
			outcome.evicted++
		}
	}
	population, insideFloor, oldest := memoryReceiptFamilyFacts(rows, now)
	outcome.populationAfter, outcome.insideFloor, outcome.oldestRetained = population, insideFloor, oldest
	outcome.overflow = population > maintenanceReceiptBound
	return outcome
}

// memoryReceiptEvictionLess is the contract's order. An unreadable SavedAt
// sorts before every readable one, so it is evicted first.
func memoryReceiptEvictionLess(a, b memoryMutationReceipt) bool {
	left, leftOK := memoryReceiptSavedAt(a)
	right, rightOK := memoryReceiptSavedAt(b)
	if leftOK != rightOK {
		return !leftOK
	}
	if leftOK && !left.Equal(right) {
		return left.Before(right)
	}
	return memoryReceiptKey(a) < memoryReceiptKey(b)
}

// memoryReceiptKey is the key a stored receipt lives under: composite for a
// writer-tracked receipt, the bare command id for a legacy one.
func memoryReceiptKey(receipt memoryMutationReceipt) string {
	return receiptKeyFor(receipt.Writer, receipt.CommandID)
}

// memoryReceiptFamilyFacts reports the family's population, how many of those
// are inside the floor, and the oldest retained SavedAt. An unreadable
// instant is reported as "unreadable" rather than silently treated as the
// epoch.
func memoryReceiptFamilyFacts(rows map[string]memoryMutationReceipt, now time.Time) (int, int, string) {
	population, insideFloor, unreadable := 0, 0, false
	var oldest time.Time
	var oldestText string
	for _, receipt := range rows {
		population++
		saved, ok := memoryReceiptSavedAt(receipt)
		if !ok {
			unreadable = true
			continue
		}
		if now.Sub(saved) < maintenanceReceiptFloor {
			insideFloor++
		}
		if oldestText == "" || saved.Before(oldest) {
			oldest, oldestText = saved, receipt.SavedAt
		}
	}
	if unreadable {
		oldestText = "unreadable"
	}
	return population, insideFloor, oldestText
}

func memoryReceiptSavedAt(receipt memoryMutationReceipt) (time.Time, bool) {
	if receipt.SavedAt == "" {
		return time.Time{}, false
	}
	saved, err := time.Parse(time.RFC3339Nano, receipt.SavedAt)
	if err != nil {
		return time.Time{}, false
	}
	return saved.UTC(), true
}
