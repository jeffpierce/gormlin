package credentialauthority

import (
	"context"
)

// Source classes: the non-secret answer to "where does this account's
// credential come from?". They are derived from the locator kind only.
const (
	SourceClassEnvironment   = "environment"
	SourceClassPastedKey     = "pasted_key"
	SourceClassSignInFile    = "sign_in_file"
	SourceClassLocalEndpoint = "local_endpoint"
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
func SourceClassForLocator(kind string) (string, error) {
	switch kind {
	case "environment":
		return SourceClassEnvironment, nil
	case "protected_material":
		return SourceClassPastedKey, nil
	case "file":
		return SourceClassSignInFile, nil
	case "endpoint":
		return SourceClassLocalEndpoint, nil
	default:
		return "", validationFailure("source_locator_kind")
	}
}

// ReadSourceSummaries lists every enrolled source's non-secret summary. It is a
// settings read: it observes no source, reads no file or variable, and
// performs no provider work. A source whose locator kind is not one of the four
// enrollable kinds fails the listing with that cause.
func (a *Authority) ReadSourceSummaries(_ context.Context) ([]SourceSummary, error) {
	if a == nil {
		return nil, validationFailure("authority_missing")
	}
	if err := a.open(); err != nil {
		return nil, err
	}
	out := []SourceSummary{}
	for _, src := range a.state.sources() {
		if len(out) >= maxSourceSummaries {
			break
		}
		row := SourceSummary{SourceID: src.SourceID, AccountID: src.AccountID, Kind: src.Kind, Revision: src.Revision, Enabled: src.Enabled}
		class, err := SourceClassForLocator(src.Locator.Kind)
		if err != nil {
			return nil, err
		}
		row.Class = class
		row.EnvName = src.Locator.EnvName
		if src.Locator.Kind == "file" || src.Locator.Kind == "endpoint" {
			row.Path = src.Locator.Path
		}
		row.ExpectedVendorAccount = src.Locator.ExpectedChatGPTAccountID != ""
		out = append(out, row)
	}
	return out, nil
}
