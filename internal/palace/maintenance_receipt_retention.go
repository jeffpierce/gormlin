package palace

// maintenance_receipt_retention.go — the eviction order for one receipt family.
//
// W-native file, written by the Store owner with maintenance_receipts.go.
// contracts/catalog/command-receipt-retention.v1.md is the authority and this
// is its order, unchanged: evict in ascending SavedAt, ties by ascending
// command id, a receipt whose SavedAt cannot be read first because it can no
// longer be ordered, nothing inside the 24-hour floor, and never the command in
// progress. The order is fully determined by durable fields, so two hosts
// reading one snapshot evict the same receipts. Nothing here reads a record.

import (
	"sort"
	"time"
)

type maintenanceEvictionOutcome struct {
	populationBefore, populationAfter int
	evicted, insideFloor              int
	oldestRetained                    string
	overflow                          bool
}

// evictMaintenanceFamily bounds one family inside rows, in place, and reports
// what it did. rows is the caller's copy-on-write map, so this runs inside the
// same clone-flush write as the write that overflowed the family; there is no sweep
// and no eviction on a read path. Work is bounded by the family population.
// currentKey is the receipt KEY (receiptKeyFor) of the command in progress,
// not its bare command id: rows is keyed by (principal, command_id).
func evictMaintenanceFamily(rows map[string]maintenanceReceipt, family, currentKey string, now time.Time) maintenanceEvictionOutcome {
	members := make([]maintenanceReceipt, 0, len(rows))
	for _, receipt := range rows {
		if receipt.Family == family {
			members = append(members, receipt)
		}
	}
	outcome := maintenanceEvictionOutcome{populationBefore: len(members), populationAfter: len(members)}
	if len(members) > maintenanceReceiptBound {
		eligible := make([]maintenanceReceipt, 0, len(members))
		for _, receipt := range members {
			if maintenanceReceiptKey(receipt) == currentKey {
				continue
			}
			if saved, ok := maintenanceSavedAt(receipt); ok && now.Sub(saved) < maintenanceReceiptFloor {
				continue
			}
			eligible = append(eligible, receipt)
		}
		sort.Slice(eligible, func(i, j int) bool { return maintenanceEvictionLess(eligible[i], eligible[j]) })
		for _, receipt := range eligible {
			if outcome.populationAfter <= maintenanceReceiptBound {
				break
			}
			delete(rows, maintenanceReceiptKey(receipt))
			outcome.populationAfter--
			outcome.evicted++
		}
	}
	population, insideFloor, oldest := maintenanceFamilyFacts(rows, family, now)
	outcome.populationAfter, outcome.insideFloor, outcome.oldestRetained = population, insideFloor, oldest
	outcome.overflow = population > maintenanceReceiptBound
	return outcome
}

// maintenanceEvictionLess is the contract's order. An unreadable SavedAt sorts
// before every readable one, so it is evicted first.
func maintenanceEvictionLess(a, b maintenanceReceipt) bool {
	left, leftOK := maintenanceSavedAt(a)
	right, rightOK := maintenanceSavedAt(b)
	if leftOK != rightOK {
		return !leftOK
	}
	if leftOK && !left.Equal(right) {
		return left.Before(right)
	}
	return maintenanceReceiptKey(a) < maintenanceReceiptKey(b)
}

// maintenanceFamilyFacts reports the family's population, how many of those are
// inside the floor, and the oldest retained SavedAt. An unreadable instant is
// reported as "unreadable" rather than silently treated as the epoch.
func maintenanceFamilyFacts(rows map[string]maintenanceReceipt, family string, now time.Time) (int, int, string) {
	population, insideFloor, unreadable := 0, 0, false
	var oldest time.Time
	var oldestText string
	for _, receipt := range rows {
		if receipt.Family != family {
			continue
		}
		population++
		saved, ok := maintenanceSavedAt(receipt)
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

func maintenanceSavedAt(receipt maintenanceReceipt) (time.Time, bool) {
	if receipt.SavedAt == "" {
		return time.Time{}, false
	}
	saved, err := time.Parse(time.RFC3339Nano, receipt.SavedAt)
	if err != nil {
		return time.Time{}, false
	}
	return saved.UTC(), true
}
