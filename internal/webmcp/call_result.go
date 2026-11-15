package webmcp

import (
	"encoding/json"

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

// ConsentSummary is how the call's consent was decided. Decision is absent when
// nobody decided (consent timeout or interruption, or no consent was asked).
type ConsentSummary struct {
	Decision seam.WebMCPConsentDecision `json:"decision,omitempty"`
	Source   seam.WebMCPConsentSource   `json:"source"`
}

// CallSummaryInteractions is a call's requestUserInteraction use.
type CallSummaryInteractions struct {
	Count    int `json:"count"`
	Declined int `json:"declined"`
}

// CallResult is a call that reached the page and came back: its value, or the
// page's own error (Outcome page_error). Host-authored failures are returned as
// *CallFailure instead. Audit is the host-authored block; it is not part of the
// page-text JSON (the family prints it outside the untrusted frame).
type CallResult struct {
	Delivery    seam.WebMCPDelivery           `json:"delivery"`
	Outcome     seam.WebMCPOutcome            `json:"outcome"`
	Declarative seam.WebMCPDeclarativeOutcome `json:"declarative,omitempty"`
	Value       json.RawMessage               `json:"result,omitempty"`
	PageError   *seam.WebMCPPageError         `json:"-"`
	Document    *DocumentResponse             `json:"response_document,omitempty"`
	Audit       Audit                         `json:"-"`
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
