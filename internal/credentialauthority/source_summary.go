package credentialauthority

import (
	"context"
	"encoding/json"
)

// Source classes: the non-secret answer to "where does this account's
// credential come from?". They are derived from the locator kind only.
const (
	SourceClassEnvironment   = "environment"
	SourceClassPastedKey     = "pasted_key"
	SourceClassSignInFile    = "sign_in_file"
	SourceClassLocalEndpoint = "local_endpoint"
	SourceClassUnknown       = "unknown"
)

// maxSourceSummaries bounds one listing; the provider graph itself is bounded
// far below this.
const maxSourceSummaries = 4096

// SourceSummary describes one enrolled source without its material: the kind,
// the class of place it reads, the environment variable NAME an environment
// source reads, and the file path a sign-in-file source reads. None of these
// is a credential. ExpectedVendorAccount reports only whether a vendor account
// expectation is recorded, never its value.
type SourceSummary struct {
	SourceID              string
	AccountID             string
	Kind                  string
	Class                 string
	EnvName               string
	Path                  string
	ExpectedVendorAccount bool
	Revision              int64
	Enabled               bool
}

// SourceClassForLocator maps a locator kind onto its source class.
func SourceClassForLocator(kind string) string {
	switch kind {
	case "environment":
		return SourceClassEnvironment
	case "protected_material":
		return SourceClassPastedKey
	case "file":
		return SourceClassSignInFile
	case "endpoint":
		return SourceClassLocalEndpoint
	default:
		return SourceClassUnknown
	}
}

// ReadSourceSummaries lists every enrolled source's non-secret summary. It is a
// durable ledger read: it observes no source, reads no file or variable, and
// performs no provider work. A row whose locator cannot be decoded is still
// listed, with class unknown, so a bad row is visible rather than hidden.
func (a *Authority) ReadSourceSummaries(ctx context.Context) ([]SourceSummary, error) {
	if a == nil {
		return nil, validationFailure("authority_missing")
	}
	read, err := a.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer read.Close()
	rows, err := read.Query(ctx, `SELECT source_id,account_id,kind,locator_json,revision,enabled FROM credential_sources ORDER BY source_id LIMIT ?`, maxSourceSummaries)
	if err != nil {
		return nil, storageFailure("source_summary_read_failed")
	}
	defer rows.Close()
	out := []SourceSummary{}
	for rows.Next() {
		var row SourceSummary
		var locatorJSON string
		var enabled int
		if err := rows.Scan(&row.SourceID, &row.AccountID, &row.Kind, &locatorJSON, &row.Revision, &enabled); err != nil {
			return nil, storageFailure("source_summary_row_failed")
		}
		row.Enabled = enabled != 0
		row.Class = SourceClassUnknown
		var locator Locator
		if len(locatorJSON) <= MaxLocatorBytes && json.Unmarshal([]byte(locatorJSON), &locator) == nil {
			row.Class = SourceClassForLocator(locator.Kind)
			row.EnvName = locator.EnvName
			if locator.Kind == "file" || locator.Kind == "endpoint" {
				row.Path = locator.Path
			}
			row.ExpectedVendorAccount = locator.ExpectedChatGPTAccountID != ""
		}
		out = append(out, row)
	}
	if rows.Err() != nil {
		return nil, storageFailure("source_summary_read_failed")
	}
	return out, nil
}
