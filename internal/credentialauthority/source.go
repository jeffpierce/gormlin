package credentialauthority

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/credentialclass"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type HandleKind string

const (
	HandleHTTP    HandleKind = "http"
	HandleProcess HandleKind = "process"
)

type CredentialQualification struct {
	ExpectedAuthClass        seam.AuthClass
	HandleKind               HandleKind
	RequiredSubjectNamespace SubjectNamespace
}

func validQualification(q CredentialQualification) bool {
	if q.RequiredSubjectNamespace != "" && !q.RequiredSubjectNamespace.valid() {
		return false
	}
	if q.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth && q.ExpectedAuthClass != seam.AuthClassAPIKey && q.ExpectedAuthClass != seam.AuthClassLocalPolicy && q.ExpectedAuthClass != seam.AuthClassDelegatedAccount {
		return false
	}
	return q.HandleKind == HandleHTTP || q.HandleKind == HandleProcess
}

// defaultCredentialClassQualification is keyed by descriptor class, never by
// source name. API-key auth evidence never establishes the intended billing lane
// or proves a vendor charge; Ollama cloud keeps its separate subscription lane.
var defaultCredentialClassQualification = defaultQualifications()

func defaultQualifications() map[string]CredentialQualification {
	out := map[string]CredentialQualification{}
	for class, q := range credentialclass.All() {
		out[class] = CredentialQualification{ExpectedAuthClass: q.ExpectedAuthClass, HandleKind: HandleKind(q.HandleKind), RequiredSubjectNamespace: SubjectNamespace(q.RequiredSubjectNamespace)}
	}
	return out
}

type FingerprintKey struct {
	ID     string
	Secret []byte
}

func (FingerprintKey) String() string   { return "credentialauthority.FingerprintKey{redacted}" }
func (FingerprintKey) GoString() string { return "credentialauthority.FingerprintKey{redacted}" }
func (k FingerprintKey) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ID            string `json:"id"`
		SecretPresent bool   `json:"secret_present"`
	}{k.ID, len(k.Secret) != 0})
}

type FingerprintKeyProvider interface {
	// Current and Previous return key values whose Secret slices are independent
	// caller-owned copies. The authority wipes those copies after HMAC use; a
	// provider must not return a slice it intends to retain or reuse.
	Current(context.Context) (FingerprintKey, error)
	Previous(context.Context, string) (FingerprintKey, bool, error)
}

type httpHandle struct {
	underlying seam.HTTPCredentialHandle
	reference  seam.CredentialReferenceID
	generation int64
	authClass  seam.AuthClass
}

func (h *httpHandle) ReferenceID() seam.CredentialReferenceID { return h.reference }
func (h *httpHandle) Generation() int64                       { return h.generation }
func (h *httpHandle) AuthClass() seam.AuthClass               { return h.authClass }

func (h *httpHandle) Apply(req *http.Request) error {
	if h == nil || h.underlying == nil {
		return handleFailure("http_apply_unavailable")
	}
	if err := h.underlying.Apply(req); err != nil {
		return handleApplyFailure(err)
	}
	return nil
}

type processHandle struct {
	underlying seam.ProcessCredentialHandle
	reference  seam.CredentialReferenceID
	generation int64
	authClass  seam.AuthClass
}

// sourcedProcessHandle preserves the optional source capability without
// changing the interface surface of process credentials that did not provide
// one. The identity is captured while the authority wraps the observed
// credential so later provider/profile mutations cannot change continuation
// affinity for this handle.
type sourcedProcessHandle struct {
	*processHandle
	sourceIdentity string
}

func (h *sourcedProcessHandle) SourceIdentity() string {
	if h == nil {
		return ""
	}
	return h.sourceIdentity
}

func (h *processHandle) ReferenceID() seam.CredentialReferenceID { return h.reference }
func (h *processHandle) Generation() int64                       { return h.generation }
func (h *processHandle) AuthClass() seam.AuthClass               { return h.authClass }

func (h *processHandle) Env() []string {
	if h == nil || h.underlying == nil {
		return nil
	}
	return append([]string(nil), h.underlying.Env()...)
}

func wrapHandle(observed seam.CredentialHandle, reference string, generation int64, qualification CredentialQualification) (seam.CredentialHandle, seam.HTTPCredentialHandle, seam.ProcessCredentialHandle, error) {
	if observed == nil || observed.AuthClass() != qualification.ExpectedAuthClass {
		return nil, nil, nil, laneFailure()
	}
	ref := seam.CredentialReferenceID(reference)
	switch qualification.HandleKind {
	case HandleHTTP:
		httpCredential, ok := observed.(seam.HTTPCredentialHandle)
		if !ok {
			return nil, nil, nil, laneFailure()
		}
		wrapped := &httpHandle{underlying: httpCredential, reference: ref, generation: generation, authClass: qualification.ExpectedAuthClass}
		return wrapped, wrapped, nil, nil
	case HandleProcess:
		processCredential, ok := observed.(seam.ProcessCredentialHandle)
		if !ok {
			return nil, nil, nil, laneFailure()
		}
		wrapped := &processHandle{underlying: processCredential, reference: ref, generation: generation, authClass: qualification.ExpectedAuthClass}
		if source, ok := observed.(seam.CredentialSource); ok {
			withSource := &sourcedProcessHandle{processHandle: wrapped, sourceIdentity: source.SourceIdentity()}
			if protocol, ok := observed.(seam.CodexProtocolCredential); ok {
				withCodex := &codexProcessHandle{sourcedProcessHandle: withSource, protocol: protocol}
				return withCodex, nil, withCodex, nil
			}
			return withSource, nil, withSource, nil
		}
		return wrapped, nil, wrapped, nil
	default:
		return nil, nil, nil, laneFailure()
	}
}
