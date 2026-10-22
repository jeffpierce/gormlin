package goalruntime

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const interruptItemLogSampleLimit = 8

func matchingInboxInterruptItems(items []seam.InboxItem, operation seam.OpaqueID, outcome seam.Outcome, code seam.Code) []seam.OpaqueID {
	if operation == "" || outcome != seam.OutcomeCancelled || code != seam.CodeCancelled {
		return nil
	}
	matched := make([]seam.OpaqueID, 0)
	for _, item := range items {
		if item.State == "pending" && item.InterruptOperationID == operation {
			matched = append(matched, item.ItemID)
		}
	}
	return matched
}

func interruptItemEvidence(ids []seam.OpaqueID) (sample []seam.OpaqueID, omitted int, digest string) {
	capacity := len(ids)
	if capacity > interruptItemLogSampleLimit {
		capacity = interruptItemLogSampleLimit
	}
	sample = make([]seam.OpaqueID, 0, capacity)
	hash := sha256.New()
	for _, id := range ids {
		if len(sample) < interruptItemLogSampleLimit {
			sample = append(sample, id)
		} else {
			omitted++
		}
		_, _ = hash.Write([]byte(id))
		_, _ = hash.Write([]byte{0})
	}
	return sample, omitted, hex.EncodeToString(hash.Sum(nil))
}
