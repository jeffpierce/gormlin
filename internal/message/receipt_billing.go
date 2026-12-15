package message

import "github.com/jeffpierce/gormlin/internal/seam"

func (a *Authority) receiptBilling(job *dispatchJob) seam.Billing {
	b := unobservedBilling()
	if m := job.provider.metadata; job.provider.hasMetadata {
		b.BillingLaneID = m.BillingLaneID
		b.IntendedClass = m.IntendedClass
		b.IntendedLane = m.IntendedClass
		b.EvidenceKind = "intended_lane_only"
	}
	return b
}
