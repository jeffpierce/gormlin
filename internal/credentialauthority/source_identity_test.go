package credentialauthority

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type sourceTestProcessCredential struct {
	source string
	env    []string
}

func (c *sourceTestProcessCredential) ReferenceID() seam.CredentialReferenceID {
	return "observed-reference"
}
func (c *sourceTestProcessCredential) Generation() int64 { return 23 }
func (c *sourceTestProcessCredential) AuthClass() seam.AuthClass {
	return seam.AuthClassSubscriptionOAuth
}
func (c *sourceTestProcessCredential) Env() []string { return c.env }

type sourceTestSourcedProcessCredential struct {
	sourceTestProcessCredential
	identityCalls int
}

func (c *sourceTestSourcedProcessCredential) SourceIdentity() string {
	c.identityCalls++
	return c.source
}

func processQualification() CredentialQualification {
	return CredentialQualification{ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: HandleProcess}
}

func TestWrapProcessHandleCapturesOptionalSourceAndCopiesMetadata(t *testing.T) {
	observed := &sourceTestSourcedProcessCredential{sourceTestProcessCredential: sourceTestProcessCredential{
		source: "profile-before",
		env:    []string{"CODEX_HOME=C:/profile-before"},
	}}
	wrapper, _, process, err := wrapHandle(observed, "authority-reference", 41, processQualification())
	if err != nil {
		t.Fatal(err)
	}
	if wrapper.ReferenceID() != "authority-reference" || process.ReferenceID() != "authority-reference" || wrapper.Generation() != 41 || process.Generation() != 41 || wrapper.AuthClass() != seam.AuthClassSubscriptionOAuth || process.AuthClass() != seam.AuthClassSubscriptionOAuth {
		t.Fatalf("wrapped metadata was not preserved: wrapper=%+v process=%+v", wrapper, process)
	}
	source, ok := wrapper.(seam.CredentialSource)
	if !ok {
		t.Fatal("wrapped CredentialHandle lost observed CredentialSource capability")
	}
	processSource, ok := process.(seam.CredentialSource)
	if !ok {
		t.Fatal("wrapped ProcessCredentialHandle lost observed CredentialSource capability")
	}
	if source.SourceIdentity() != "profile-before" || processSource.SourceIdentity() != "profile-before" {
		t.Fatal("wrapped source identity did not preserve the exact captured value")
	}
	if observed.identityCalls != 1 {
		t.Fatalf("SourceIdentity was reread while wrapping: calls=%d", observed.identityCalls)
	}
	observed.source = "profile-after"
	if source.SourceIdentity() != "profile-before" || processSource.SourceIdentity() != "profile-before" {
		t.Fatal("wrapped source identity changed after the observed credential mutated")
	}
	env := process.Env()
	env[0] = "CODEX_HOME=mutated"
	if got := process.Env(); len(got) != 1 || got[0] != "CODEX_HOME=C:/profile-before" {
		t.Fatalf("wrapped Env was not independently copied: %v", got)
	}
}

func TestWrapProcessHandleLeavesUnsourcedCapabilityAbsent(t *testing.T) {
	observed := &sourceTestProcessCredential{source: "unsourced-value", env: []string{"CODEX_HOME=C:/unsourced"}}
	wrapper, _, process, err := wrapHandle(observed, "authority-reference", 41, processQualification())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := wrapper.(seam.CredentialSource); ok {
		t.Fatal("unsourced wrapped CredentialHandle unexpectedly acquired CredentialSource")
	}
	if _, ok := process.(seam.CredentialSource); ok {
		t.Fatal("unsourced wrapped ProcessCredentialHandle unexpectedly acquired CredentialSource")
	}
}
