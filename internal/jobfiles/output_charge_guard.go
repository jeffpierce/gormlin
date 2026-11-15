package jobfiles

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func outputChargeHold(detail string) error {
	return seam.TypedError{Code: seam.CodeJobDenied, Message: "Output quota evidence cannot be removed: " + detail + ". Keep or archive the job until an approved retention/recovery action is available."}
}

// refuseOutputChargeDeletionLocked preserves the only current durable quota
// anchor. It must run under the placement lock before any sidecar is removed.
func (s *Store) refuseOutputChargeDeletionLocked(job Job) error {
	if job.Kind != "command" {
		return nil
	}
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if err := json.Unmarshal(job.Body, &body); err != nil || string(body.Record.JobID) != job.ID || body.Record.JobAttemptID == "" {
		return outputChargeHold("the retained command identity or quota cannot be verified")
	}
	if output := body.Record.Output; output != nil {
		if output.JobTarget != body.Record.JobTarget || output.ReservedBytes < 0 || output.ReservedChunks < 0 ||
			output.RetainedBytes < 0 || output.ReservedBytes > seam.JobOutputPerJobBytes || output.ReservedChunks > seam.JobOutputPerJobChunks || output.RetainedBytes > output.ReservedBytes {
			return outputChargeHold("the retained output accounting is inconsistent")
		}
		if output.ReservedBytes != 0 || output.ReservedChunks != 0 {
			return outputChargeHold("this job retains charged output attempts")
		}
		if !output.Closed || !output.DrainComplete || output.UnobservedTail {
			return outputChargeHold("the output outcome is incomplete or unconfirmed")
		}
		for _, reason := range output.LossReasons {
			if reason == "publication_unconfirmed" || reason == "publication_failed" {
				return outputChargeHold("an output publication attempt could not be verified")
			}
		}
	}
	home, err := s.uniqueLocked(job.ID, LogExt)
	if err != nil {
		return outputChargeHold("output log placement is ambiguous or unreadable")
	}
	if home == "" {
		return nil
	}
	name, err := s.files.Path(home + "/" + job.ID + LogExt)
	if err != nil {
		return outputChargeHold("the retained output log cannot be inspected")
	}
	info, err := os.Stat(name)
	if err != nil {
		return fmt.Errorf("%w: inspect output log: %v", outputChargeHold("the retained output log cannot be inspected"), err)
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return outputChargeHold("the retained output log may contain charged attempts")
	}
	return nil
}

// An orphan log has lost the job record that proved its quota charge. Even an
// empty log cannot establish that a failed attempt was never reserved.
func (s *Store) refuseOrphanOutputDeletionLocked(id string) error {
	home, err := s.uniqueLocked(id, LogExt)
	if err != nil {
		return outputChargeHold("orphan output log placement is ambiguous or unreadable")
	}
	if home != "" {
		return outputChargeHold("the orphan output log has no job record to establish its charge; restore the original job record")
	}
	return nil
}
