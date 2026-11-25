package jobs

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobResultHoldIsFinal reports whether a held delivery reason can never change by trying again. A wake that
// was claimed before the provider boundary may have been sent, and one that was withdrawn must not replay:
// publishing again would return the same refusal (or duplicate a paid wake), so the result stays held for
// review instead of being re-queued and retried on a timer. A result whose parent conversation was deleted
// (outbox_parent_deleted.go) has nowhere to go: a deleted chat never comes back.
func JobResultHoldIsFinal(reason string) bool {
	return reason == "job_result_delivery_unknown" || reason == "job_result_withdrawn" || reason == jobResultParentDeleted
}

// sameHeldDelivery reports that recording delivery would leave a held row exactly as it is.
func sameHeldDelivery(row seam.JobResultOutboxRecord, delivery seam.JobResultDelivery) bool {
	return row.State == seam.JobResultHeld && delivery.State == seam.JobResultHeld &&
		row.ReasonCode == delivery.ReasonCode && reflect.DeepEqual(row.Publication, delivery.Publication)
}
