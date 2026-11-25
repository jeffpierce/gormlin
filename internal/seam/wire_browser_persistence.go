package seam

import "time"

type BrowserSessionSaveStatus struct {
	State             string `json:"state"`
	LatestRevision    uint64 `json:"latest_revision"`
	PersistedRevision uint64 `json:"persisted_revision"`
	ErrorCode         string `json:"error_code,omitempty"`
	Message           string `json:"message,omitempty"`
	Retryable         bool   `json:"retryable"`
}
type BrowserSecureSaveStatus struct {
	State         string     `json:"state"`
	Generation    string     `json:"generation"`
	SavedAt       *time.Time `json:"saved_at,omitempty"`
	ErrorCode     string     `json:"error_code,omitempty"`
	Message       string     `json:"message,omitempty"`
	NewestUnsaved bool       `json:"newest_unsaved"`
	Retryable     bool       `json:"retryable"`
}
type BrowserCloseStatus struct {
	Attempt   string `json:"attempt"`
	Phase     string `json:"phase"`
	Message   string `json:"message,omitempty"`
	Retryable bool   `json:"retryable"`
}

// BrowserPagePermissionScope describes where a remembered choice applies.
// Secure sessions start at Ask independently of ordinary saved Allow/Block;
// their choices survive Stay and end only with exact native session retirement.
type BrowserPagePermissionScope string

const (
	BrowserPagePermissionOrdinarySite  BrowserPagePermissionScope = "ordinary_site"
	BrowserPagePermissionSecureSession BrowserPagePermissionScope = "secure_session"
)
