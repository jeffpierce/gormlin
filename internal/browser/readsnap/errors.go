package readsnap

import (
	"errors"
	"fmt"
)

// Error codes. Tool layers map these one-to-one onto tool error codes.
const (
	CodeCursorInvalid   = "cursor_invalid"
	CodeCursorStale     = "cursor_stale"
	CodeSizeLimit       = "size_limit"
	CodeSelectorNoMatch = "selector_no_match"
)

// StaleReason says why a snapshot a cursor names is gone.
type StaleReason string

const (
	ReasonExpired   StaleReason = "expired"   // idle TTL passed
	ReasonEvicted   StaleReason = "evicted"   // LRU: per-owner count or store byte total
	ReasonNavigated StaleReason = "navigated" // the owner tab navigated (Invalidate)
	ReasonClosed    StaleReason = "closed"    // the owner tab closed (Invalidate)
	// ReasonUnknown: the cursor was signed by this store, but the id has
	// already left the bounded tombstone ring, so the drop reason is forgotten.
	ReasonUnknown StaleReason = "unknown"
)

// Invalid-cursor details (Error.Reason when Code is cursor_invalid).
const (
	InvalidMalformed    = "malformed"     // not a readsnap cursor at all
	InvalidVersion      = "version"       // a readsnap cursor of another version
	InvalidForeignStore = "foreign_store" // minted by another store instance (e.g. before a restart)
	InvalidSignature    = "signature"     // edited or forged
	InvalidWrongOwner   = "wrong_owner"   // minted for another tab/fetch
	InvalidWrongKind    = "wrong_kind"    // minted for another action/format
	InvalidPosition     = "position"      // position outside the snapshot
)

// Error is the typed refusal every readsnap failure returns.
type Error struct {
	Code          string
	Reason        string // stale reason or invalid detail; empty for size_limit
	SnapshotID    string // set for cursor_stale
	MeasuredBytes int64  // set for size_limit
	CapBytes      int64  // set for size_limit
	Selector      string // set for selector_no_match (the caller's own selector)
}

func (e *Error) Error() string {
	switch e.Code {
	case CodeSizeLimit:
		return fmt.Sprintf("readsnap: size_limit: content is %d bytes, the per-snapshot cap is %d bytes; %s",
			e.MeasuredBytes, e.CapBytes, e.Hint())
	case CodeCursorStale:
		return fmt.Sprintf("readsnap: cursor_stale: snapshot %s is gone (%s); %s", e.SnapshotID, e.Reason, e.Hint())
	case CodeSelectorNoMatch:
		return fmt.Sprintf("readsnap: selector_no_match: no element matches %q; %s", e.Selector, e.Hint())
	default:
		return fmt.Sprintf("readsnap: %s (%s); %s", e.Code, e.Reason, e.Hint())
	}
}

// Hint is the caller-facing next step for this refusal.
func (e *Error) Hint() string {
	switch e.Code {
	case CodeCursorInvalid, CodeCursorStale:
		return "read again without a cursor to take a fresh snapshot"
	case CodeSizeLimit:
		return "pass a selector to read one container of the page"
	case CodeSelectorNoMatch:
		return "check the selector or read without one"
	}
	return ""
}

// CodeOf returns the readsnap code of err, or "" when err is not a readsnap Error.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func invalid(reason string) *Error { return &Error{Code: CodeCursorInvalid, Reason: reason} }

func stale(id string, reason StaleReason) *Error {
	return &Error{Code: CodeCursorStale, Reason: string(reason), SnapshotID: id}
}

// NewSelectorNoMatch is the typed refusal for a selector that matched nothing.
// Extraction runs in the page, so the tool layer detects this and builds it here
// to keep one definition of the code.
func NewSelectorNoMatch(selector string) *Error {
	return &Error{Code: CodeSelectorNoMatch, Selector: selector}
}
