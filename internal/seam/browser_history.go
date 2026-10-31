package seam

import "time"

// BrowserHistoryStatus is independent of native page loading/input ownership.
// Revision orders history observations within one browser target/generation.
// Empty errors and nil LastLoadedAt mean not yet observed, not a successful read.
type BrowserHistoryStatus struct {
	Revision   uint64 `json:"revision"`
	Loading    bool   `json:"loading"`
	ReadError  string `json:"read_error"`
	WriteError string `json:"write_error"`
	// Truncated reports that the history database holds more than the one
	// declared page the last load read.
	Truncated    bool       `json:"truncated"`
	LastLoadedAt *time.Time `json:"last_loaded_at"`
	ReceiptID    string     `json:"receipt_id"`
}
