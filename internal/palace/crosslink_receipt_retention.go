package palace

// crosslink_receipt_retention.go — the bound, floor and eviction order for the
// crosslink command receipt family.
//
// W-native; no quarry provenance. contracts/catalog/command-receipt-retention.v1.md
// is the authority and this is its order, unchanged and deliberately identical
// to maintenance_receipt_retention.go's: evict in ascending SavedAt, ties by
// ascending command id, a receipt whose SavedAt cannot be read first because it
// can no longer be ordered, nothing inside the 24-hour floor, and never the
// command in progress. Eviction happens inside the same cloned state as the
// mutation that overflowed the family and is persisted by that same flush;
// there is no sweep and no eviction on a read path. Nothing here reads a row.
//
// This family lives in the catalog file rather than a per-database snapshot,
// because no crosslink write may touch a per-database snapshot. The pair the
// contract reads on is therefore (catalog file, crosslink_mutate), one family.

import (
	"sort"
	"time"
)

type crosslinkEvictionOutcome struct {
	populationBefore, populationAfter int
	evicted, insideFloor              int
	oldestRetained                    string
	overflow                          bool
}

// evictCrosslinkReceipts bounds the family inside rows, in place, and reports
// what it did. The floor may leave the family above its bound; that is the
// intended outcome, reported as an overflow rather than resolved by evicting a
// young receipt whose command could still be retried.
// currentKey is the receipt KEY (receiptKeyFor) of the command in progress,
// not its bare command id: rows is keyed by (principal, command_id).
func evictCrosslinkReceipts(rows map[string]crosslinkMutationReceipt, currentKey string, now time.Time) crosslinkEvictionOutcome {
	outcome := crosslinkEvictionOutcome{populationBefore: len(rows), populationAfter: len(rows)}
	if len(rows) > crosslinkReceiptBound {
		eligible := make([]crosslinkMutationReceipt, 0, len(rows))
		for _, receipt := range rows {
			if crosslinkReceiptKey(receipt) == currentKey {
				continue
			}
			if saved, ok := crosslinkReceiptSavedAt(receipt); ok && now.Sub(saved) < crosslinkReceiptFloor {
				continue
			}
			eligible = append(eligible, receipt)
		}
		sort.Slice(eligible, func(i, j int) bool { return crosslinkEvictionLess(eligible[i], eligible[j]) })
		for _, receipt := range eligible {
			if outcome.populationAfter <= crosslinkReceiptBound {
				break
			}
			delete(rows, crosslinkReceiptKey(receipt))
			outcome.populationAfter--
			outcome.evicted++
		}
	}
	population, insideFloor, oldest := crosslinkReceiptFacts(rows, now)
	outcome.populationAfter, outcome.insideFloor, outcome.oldestRetained = population, insideFloor, oldest
	outcome.overflow = population > crosslinkReceiptBound
	return outcome
}

// crosslinkEvictionLess is the contract's order. An unreadable SavedAt sorts
// before every readable one, so it is evicted first.
func crosslinkEvictionLess(a, b crosslinkMutationReceipt) bool {
	left, leftOK := crosslinkReceiptSavedAt(a)
	right, rightOK := crosslinkReceiptSavedAt(b)
	if leftOK != rightOK {
		return !leftOK
	}
	if leftOK && !left.Equal(right) {
		return left.Before(right)
	}
	return crosslinkReceiptKey(a) < crosslinkReceiptKey(b)
}

// crosslinkReceiptFacts reports the population, how many are inside the floor,
// and the oldest retained SavedAt. An unreadable instant is reported as
// "unreadable" rather than silently treated as the epoch.
func crosslinkReceiptFacts(rows map[string]crosslinkMutationReceipt, now time.Time) (int, int, string) {
	population, insideFloor, unreadable := 0, 0, false
	var oldest time.Time
	var oldestText string
	for _, receipt := range rows {
		population++
		saved, ok := crosslinkReceiptSavedAt(receipt)
		if !ok {
			unreadable = true
			continue
		}
		if now.Sub(saved) < crosslinkReceiptFloor {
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

func crosslinkReceiptSavedAt(receipt crosslinkMutationReceipt) (time.Time, bool) {
	if receipt.SavedAt == "" {
		return time.Time{}, false
	}
	saved, err := time.Parse(time.RFC3339Nano, receipt.SavedAt)
	if err != nil {
		return time.Time{}, false
	}
	return saved.UTC(), true
}
