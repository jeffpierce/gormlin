package config

import "github.com/jeffpierce/gormlin/internal/seam"

func cloneControlReceipt(r seam.ConfigApplyReceipt) seam.ConfigApplyReceipt {
	r.ConsumerErrors = append([]string{}, r.ConsumerErrors...)
	if r.ResultingRevision != nil {
		v := *r.ResultingRevision
		r.ResultingRevision = &v
	}
	if r.Item != nil {
		v := *r.Item
		r.Item = &v
	}
	return r
}

func (a *Authority) logControlCommit(r seam.ConfigApplyReceipt) {
	var resulting any
	if r.ResultingRevision != nil {
		resulting = *r.ResultingRevision
	}
	a.log.Info("configuration action committed", "module", "config", "receipt", true, "command_id", r.CommandID, "observed_revision", r.ObservedRevision, "resulting_revision", resulting, "outcome", r.Outcome, "error_code", r.ErrorCode)
}
