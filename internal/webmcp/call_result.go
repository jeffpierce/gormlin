package webmcp

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DocumentResponse is what the next document said after a declarative submit
// navigated. Origin and Path come from native evidence; JSONLD is the page's
// first ld+json block, re-serialized, or null. Available is false when the next
// document has no polyfill, with Cause saying why.
type DocumentResponse struct {
	Origin    string          `json:"origin"`
	Path      string          `json:"path"`
	Title     string          `json:"title,omitempty"`
	Available bool            `json:"available"`
	Cause     string          `json:"cause,omitempty"`
	JSONLD    json.RawMessage `json:"json_ld,omitempty"`
}

// ConsentSummary is how the call's consent was decided.
type ConsentSummary struct {
	Decision seam.WebMCPConsentDecision `json:"decision"`
	Source   seam.WebMCPConsentSource   `json:"source"`
}

// CallSummaryInteractions is a call's requestUserInteraction use.
type CallSummaryInteractions struct {
	Count    int `json:"count"`
	Declined int `json:"declined"`
}

// CallResult is a call that reached the page and came back: its value, or the
// page's own error (Outcome page_error). Host-authored failures are returned as
// *seam.WebMCPError instead.
type CallResult struct {
	Tool         string                        `json:"tool"`
	Origin       string                        `json:"origin"`
	Outcome      seam.WebMCPOutcome            `json:"outcome"`
	Declarative  seam.WebMCPDeclarativeOutcome `json:"declarative,omitempty"`
	Value        json.RawMessage               `json:"result,omitempty"`
	PageError    *seam.WebMCPPageError         `json:"-"`
	Document     *DocumentResponse             `json:"response_document,omitempty"`
	Consent      ConsentSummary                `json:"consent"`
	Interactions CallSummaryInteractions       `json:"interactions"`
	AuditID      seam.OpaqueID                 `json:"audit_id"`
	ElapsedMS    int64                         `json:"elapsed_ms"`
}

// settlement is the audit view of how a dispatched call ended.
type settlement struct {
	outcome       seam.WebMCPOutcome
	err           *seam.WebMCPError
	resultBytes   int
	resultSHA     string
	pageErrorName string
	interactions  seam.WebMCPAuditInteractions
	elapsed       time.Duration
}

// pageErrorFailure maps the polyfill's own failures to their host codes; any
// other page error is the page's, returned as a result.
func pageErrorFailure(e *seam.WebMCPPageError) *seam.WebMCPError {
	switch {
	case e.Name == "QuotaExceededError" && e.Message == seam.WebMCPCauseResultTooLarge:
		return fail(seam.CodeWebMCPResultTooLarge, seam.WebMCPCauseResultTooLarge, "")
	case e.Name == "AbortError" && e.Message == seam.WebMCPCausePageReset:
		return fail(seam.CodeWebMCPCancelled, seam.WebMCPCausePageReset, "")
	}
	return nil
}
