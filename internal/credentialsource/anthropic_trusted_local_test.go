package credentialsource

import (
	"bytes"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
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
