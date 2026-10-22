package seam

import "time"

const SchemaStartupStatus = "gormlin.startup.state.v1"

// StartupStatus is an observation of automatic startup work. It carries no
// repair action, credential material, account subject or admission authority.
type StartupStatus struct {
	StartupID      OpaqueID  `json:"startup_id"`
	ConfigRevision uint64    `json:"config_revision"`
	CommandID      OpaqueID  `json:"command_id,omitempty"`
	Phase          string    `json:"phase"`
	Stage          string    `json:"stage,omitempty"`
	Cause          string    `json:"cause,omitempty"`
	Message        string    `json:"message,omitempty"`
	Attempt        int       `json:"attempt"`
	NextRetryAt    time.Time `json:"next_retry_at,omitempty"`
}
