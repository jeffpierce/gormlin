package managedhome

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// ProcessLaunch is an observation of a process that the OS actually started.
// It contains no credentials, environment values, prompts, or provider content.
type ProcessLaunch struct {
	Executable    string    `json:"executable"`
	Fingerprint   string    `json:"launch_fingerprint"`
	OperationID   string    `json:"operation_id"`
	TraceID       string    `json:"trace_id"`
	Purpose       string    `json:"purpose"`
	PID           int       `json:"pid"`
	CreationToken string    `json:"creation_token"`
	ObservedAt    time.Time `json:"observed_at"`
}

// RecordProcessLaunch appends under the exclusive native-home process lease.
// Closing or replacing a process never rewrites earlier launch observations.
func (h *Home) RecordProcessLaunch(launch ProcessLaunch) error {
	if h == nil || !filepath.IsAbs(launch.Executable) || launch.PID <= 0 || launch.CreationToken == "" {
		return resourceFailure("process_launch_observation_invalid")
	}
	launch.ObservedAt = time.Now().UTC()
	raw, err := json.Marshal(launch)
	if err != nil {
		return resourceFailure("process_launch_observation_invalid")
	}
	file, err := os.OpenFile(filepath.Join(h.path, ".gormlin-codex-process-history.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return resourceFailure("process_history_open_failed")
	}
	defer file.Close()
	if _, err := file.Write(append(raw, '\n')); err != nil {
		return resourceFailure("process_history_write_failed")
	}
	if err := file.Sync(); err != nil {
		return resourceFailure("process_history_sync_failed")
	}
	h.manager.log.Info("native process launch recorded", "receipt", true, "home_id", h.affinity.HomeID,
		"operation_id", launch.OperationID, "trace_id", launch.TraceID, "executable", launch.Executable,
		"launch_fingerprint", launch.Fingerprint, "pid", launch.PID, "creation_token", launch.CreationToken)
	return nil
}
