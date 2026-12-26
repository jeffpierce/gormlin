package credentialsource

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ollamaRelayCredentialHandle is a captured, secretless capability. Applying
// it proves that the daemon still reports the same account before the caller
// can send its request. The account check uses this handle's private metadata
// client directly, so it cannot recurse through Apply.
type ollamaRelayCredentialHandle struct {
	endpoint string
	subject  credentialauthority.ObservedSubject
	client   *http.Client
}

func (h *ollamaRelayCredentialHandle) ReferenceID() seam.CredentialReferenceID { return "" }
func (h *ollamaRelayCredentialHandle) Generation() int64                       { return 0 }
func (h *ollamaRelayCredentialHandle) AuthClass() seam.AuthClass {
	if h == nil {
		return ""
	}
	return seam.AuthClassDelegatedAccount
}
func (*ollamaRelayCredentialHandle) String() string {
	return "[redacted Ollama delegated-account handle]"
}
func (*ollamaRelayCredentialHandle) GoString() string {
	return "[redacted Ollama delegated-account handle]"
}
func (*ollamaRelayCredentialHandle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("credential handles cannot be serialized")
}

func (h *ollamaRelayCredentialHandle) Apply(request *http.Request) error {
	if h == nil || request == nil || request.URL == nil || h.endpoint == "" || h.client == nil || h.AuthClass() != seam.AuthClassDelegatedAccount {
		return providerHTTPFailure("credential_handle_unavailable")
	}
	if !validOllamaRelayRequest(request, h.endpoint) {
		return providerHTTPFailure("credential_target_not_qualified")
	}
	id, err := observeRelayAccount(request.Context(), h.client, h.endpoint)
	if ollamalocal.Is(err) {
		return providerHTTPFailure(ollamalocal.Cause)
	}
	if err != nil {
		return providerHTTPFailure("account_reobservation_unavailable")
	}
	current, err := credentialauthority.NewObservedSubject(credentialauthority.NamespaceOllamaAccount, id)
	if err != nil || !current.Equal(h.subject) {
		return providerHTTPFailure("account_subject_mismatch")
	}
	clearCredentialHeaders(request)
	return nil
}

func validOllamaRelayRequest(request *http.Request, endpoint string) bool {
	u := request.URL
	if u == nil || endpoint == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !sameOrigin(u, endpoint) {
		return false
	}
	if request.Method == http.MethodGet {
		return u.Path == "/api/tags" || u.Path == "/api/status"
	}
	return request.Method == http.MethodPost && (u.Path == "/api/show" || u.Path == "/api/chat")
}

func clearCredentialHeaders(request *http.Request) {
	for _, name := range []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie",
		"X-Api-Key", "X-API-Key", "Api-Key", "X-Goog-Api-Key",
		"X-Ollama-Api-Key", "X-Auth-Token", "WWW-Authenticate",
	} {
		request.Header.Del(name)
	}
	// Header keys are case-insensitive in net/http, but remove malformed or
	// vendor-specific credential spellings without touching ordinary metadata.
	for name := range request.Header {
		lower := strings.ToLower(name)
		if strings.Contains(lower, "authorization") || strings.Contains(lower, "api-key") || strings.Contains(lower, "apikey") || strings.Contains(lower, "cookie") {
			delete(request.Header, name)
		}
	}
}

var _ seam.HTTPCredentialHandle = (*ollamaRelayCredentialHandle)(nil)
