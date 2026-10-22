package credentialsource

import (
	"bytes"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func signInSource() credentialauthority.SourceRecord {
	return credentialauthority.SourceRecord{
		SourceID: "src-1", AccountID: "acct-1", Kind: AnthropicVendorObserver,
		Ownership: credentialauthority.OwnershipVendorObserver, Revision: 3, Enabled: true,
		Locator: credentialauthority.Locator{Kind: "file", Path: `C:\Users\x\.claude\.credentials.json`},
	}
}

// Ruling B: rotation is invisible. The identity handed to the authority is the
// enrolled source, so it cannot vary with the file's contents at all - which is
// what turned a routine token refresh into HOLD-CREDENTIAL-HISTORICAL-GENERATION-001.
func TestSignInIdentityIsIndependentOfFileContents(t *testing.T) {
	source := signInSource()
	first := anthropicSourceIdentityInput(source)
	second := anthropicSourceIdentityInput(source)
	if len(first) == 0 || !bytes.Equal(first, second) {
		t.Fatal("the enrolled sign-in source did not produce one stable identity")
	}
	if bytes.Contains(first, []byte("sk-")) {
		t.Fatal("token material reached the credential identity input")
	}
}

// Two accounts must not collapse onto one generation
// (provider-credential-reference-ownership.v1.md).
func TestSignInIdentitySeparatesAccountsAndSources(t *testing.T) {
	base := anthropicSourceIdentityInput(signInSource())
	otherAccount := signInSource()
	otherAccount.AccountID = "acct-2"
	otherSource := signInSource()
	otherSource.SourceID = "src-2"
	otherPath := signInSource()
	otherPath.Locator.Path = `C:\Users\y\.claude\.credentials.json`
	for name, variant := range map[string]credentialauthority.SourceRecord{
		"account": otherAccount, "source": otherSource, "path": otherPath,
	} {
		if bytes.Equal(base, anthropicSourceIdentityInput(variant)) {
			t.Fatalf("a different %s produced the same credential identity", name)
		}
	}
}

// The source revision is fenced separately by the authority; including it here
// would turn an unrelated source-row bump into a generation bump.
func TestSignInIdentityIgnoresSourceRevision(t *testing.T) {
	base := signInSource()
	bumped := signInSource()
	bumped.Revision = base.Revision + 1
	if !bytes.Equal(anthropicSourceIdentityInput(base), anthropicSourceIdentityInput(bumped)) {
		t.Fatal("a source revision bump changed the credential identity")
	}
}

// Ruling B: the two bounded at-use causes cross the handle seam so that exactly
// this provider's routes report them.
func TestSignInUseFailureCauses(t *testing.T) {
	cases := map[AnthropicSignInCause]string{
		AnthropicSignInUnavailable: credentialauthority.CauseCredentialAbsent,
		AnthropicSignInNoRecord:    credentialauthority.CauseCredentialAbsent,
		AnthropicSignInPathUnfit:   credentialauthority.CauseCredentialAbsent,
		AnthropicSignInExpired:     credentialauthority.CauseCredentialRejected,
	}
	for cause, want := range cases {
		var typed seam.TypedError
		if !errors.As(anthropicUseFailure(cause), &typed) {
			t.Fatalf("%s produced no typed error", cause)
		}
		if typed.UnderlyingCause.Type != want {
			t.Fatalf("%s reported %q, want %q", cause, typed.UnderlyingCause.Type, want)
		}
		if typed.Code != seam.CodeCredentialUnavailable && typed.Code != seam.CodeAuthRejected {
			t.Fatalf("%s reported an unexpected code %q", cause, typed.Code)
		}
	}
	var cancelled seam.TypedError
	if !errors.As(anthropicUseFailure(AnthropicSignInCancelled), &cancelled) ||
		cancelled.Code != seam.CodeCancelled {
		t.Fatal("cancellation borrowed a credential cause instead of reporting cancellation")
	}
}
