package storagesweep

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func jobTime(job jobfiles.Job) time.Time {
	if job.UpdatedAt.IsZero() {
		return job.CreatedAt
	}
	return job.UpdatedAt
}

// refusal carries the rule decision through the lifecycle's wrapped error.
type refusal struct {
	code  string
	cause error
}

func (r refusal) Error() string {
	if r.cause != nil {
		return r.code + ": " + r.cause.Error()
	}
	return r.code
}
func (r refusal) Unwrap() error { return r.cause }

func archiveRule(cutoff time.Time, restoredAt func(string) (time.Time, bool, error)) func(jobfiles.Job) error {
	return func(job jobfiles.Job) error {
		if job.Kind != seam.StorageKindCommand {
			return refusal{code: "wrong_kind"}
		}
		if !finished(job.State) {
			return refusal{code: notFinishedReason(job.State)}
		}
		var body struct {
			Record seam.JobTarget `json:"record"`
			Waiter *struct {
				TransferCommandID string `json:"transfer_command_id"`
			} `json:"waiter"`
			Delivery *json.RawMessage `json:"result_delivery"`
		}
		if err := json.Unmarshal(job.Body, &body); err != nil {
			return refusal{"invalid_body", err}
		}
		if body.Record.JobID == "" || string(body.Record.JobID) != job.ID {
			return refusal{"invalid_body", errors.New("command record identity mismatch")}
		}
		if body.Waiter != nil && body.Waiter.TransferCommandID != "" || body.Delivery != nil {
			return refusal{code: "detached_result"}
		}
		at := jobTime(job)
		if at.IsZero() {
			return refusal{code: skipAgeUnknown}
		}
		if !at.Before(cutoff) {
			return refusal{code: "too_young"}
		}
		restored, ok, err := restoredAt(job.ID)
		if err != nil {
			return refusal{"restore_stamp_unreadable", err}
		}
		if ok && restored.After(cutoff) {
			return refusal{code: "recently_restored"}
		}
		return nil
	}
}

// itemBytes is the disk space of one job in folder (its kind's active or archive folder): its envelope and every
// declared sidecar (a file or a folder).
func (p *pass) itemBytes(folder, id string) int64 {
	var total int64
	base := filepath.Join(p.s.cfg.Files.Root(), filepath.FromSlash(folder), id)
	for _, ext := range append([]string{".json"}, jobfiles.Sidecars...) {
		total += sizeOf(base + ext)
	}
	return total
}

func sizeOf(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
