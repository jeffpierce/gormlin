package credentialsource

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// providerHTTPHandle is intentionally source-local. The authority wraps it
// with the committed reference and generation before it reaches a provider.
type providerHTTPHandle struct {
	provider  providerKind
	authClass seam.AuthClass
	token     string
	envName   string
	endpoint  string
}

func (h *providerHTTPHandle) ReferenceID() seam.CredentialReferenceID { return "" }
func (h *providerHTTPHandle) Generation() int64                       { return 0 }
func (h *providerHTTPHandle) AuthClass() seam.AuthClass {
	if h == nil {
		return ""
	}
	return h.authClass
}
func (*providerHTTPHandle) String() string   { return "[redacted provider credential source handle]" }
func (*providerHTTPHandle) GoString() string { return "[redacted provider credential source handle]" }
func (*providerHTTPHandle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("credential handles cannot be serialized")
}

func (h *providerHTTPHandle) Apply(request *http.Request) error {
	if h != nil && h.envName != "" {
		if request != nil && request.Context().Err() != nil {
			return request.Context().Err()
		}
		key, present := os.LookupEnv(h.envName)
		if !present || !validProviderSecret(key) {
			message := "The configured environment variable is not set to a usable credential in this app's environment."
			if len(h.envName) <= 96 {
				message = "The environment variable " + h.envName + " is not set to a usable credential in this app's environment."
			}
			return seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
				Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
				Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
				Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "credentialsource.environment", Type: credentialauthority.CauseCredentialAbsent}}
		}
		current := *h
		current.envName, current.token = "", key
		return current.Apply(request)
	}
	if h == nil || request == nil || request.URL == nil || h.authClass == "" {
		return providerHTTPFailure("credential_handle_unavailable")
	}
	switch h.provider {
	case providerGemini:
		if h.authClass != seam.AuthClassAPIKey || !validGeminiRequest(request) || h.token == "" {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		request.Header.Del("Authorization")
		request.Header.Set("x-goog-api-key", h.token)
		return nil
	case providerOllamaCloud:
		if h.authClass != seam.AuthClassAPIKey || !validOllamaCloudRequest(request) || h.token == "" {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		request.Header.Del("x-goog-api-key")
		request.Header.Del("X-Api-Key")
		request.Header.Set("Authorization", "Bearer "+h.token)
		return nil
	case providerOllamaLocal:
		if h.authClass != seam.AuthClassLocalPolicy || !validOllamaLocalRequest(request, h.endpoint) {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "X-Goog-Api-Key", "X-Ollama-Api-Key"} {
			request.Header.Del(name)
		}
		return nil
	case providerOpenAIAPI:
		if h.authClass != seam.AuthClassAPIKey || !validOpenAIRequest(request) || h.token == "" {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		request.Header.Del("x-api-key")
		request.Header.Set("Authorization", "Bearer "+h.token)
		return nil
	case providerOpenAICompat:
		if h.authClass != seam.AuthClassAPIKey || !validCompatRequest(request) || h.token == "" {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		request.Header.Del("x-api-key")
		request.Header.Set("Authorization", "Bearer "+h.token)
		return nil
	case providerAnthropicAPI:
		if h.authClass != seam.AuthClassAPIKey || !validAnthropicAPIRequest(request) || h.token == "" {
			return providerHTTPFailure("credential_target_not_qualified")
		}
		ensureHeader(request)
		request.Header.Del("Authorization")
		request.Header.Set("x-api-key", h.token)
		request.Header.Set("anthropic-version", "2023-06-01")
		return nil
	default:
		return providerHTTPFailure("credential_handle_unavailable")
	}
}

func ensureHeader(request *http.Request) {
	if request.Header == nil {
		request.Header = make(http.Header)
	}
}

func validGeminiRequest(request *http.Request) bool {
	u := request.URL
	if !exactHTTPSOrigin(u, "generativelanguage.googleapis.com") || u.User != nil || u.Opaque != "" ||
		request.Method != http.MethodGet && request.Method != http.MethodPost {
		return false
	}
	if request.Method == http.MethodGet {
		return u.Path == "/v1beta/models" && queryOnly(u, "pageSize", "pageToken")
	}
	path := u.Path
	if !strings.HasPrefix(path, "/v1beta/models/") {
		return false
	}
	suffix := ""
	for _, candidate := range []string{"generateContent", "streamGenerateContent"} {
		marker := ":" + candidate
		if strings.HasSuffix(path, marker) {
			suffix = candidate
			break
		}
	}
	if suffix == "" {
		return false
	}
	model := strings.TrimSuffix(strings.TrimPrefix(path, "/v1beta/models/"), ":"+suffix)
	return validModelID(model) && (suffix == "generateContent" && u.RawQuery == "" ||
		suffix == "streamGenerateContent" && exactQuery(u, "alt", "sse"))
}

func validOllamaCloudRequest(request *http.Request) bool {
	u := request.URL
	return exactHTTPSOrigin(u, "ollama.com") && u.User == nil && u.Opaque == "" && u.RawQuery == "" &&
		((request.Method == http.MethodGet && u.Path == "/api/tags") ||
			(request.Method == http.MethodPost && u.Path == "/api/chat"))
}

func validOpenAIRequest(request *http.Request) bool {
	u := request.URL
	// The OpenAI adapter owns its endpoint selection. Duplicating that path
	// list here blocked /v1/responses before the provider saw a request.
	return exactHTTPSOrigin(u, "api.openai.com") && u.User == nil && u.Opaque == ""
}

// validCompatRequest admits any https host the operator registered, or a
// loopback http host. The account's base URL, not this check, names the host;
// per-key host pinning is a later hardening item.
func validCompatRequest(request *http.Request) bool {
	u := request.URL
	if u == nil || u.User != nil || u.Opaque != "" || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && isLoopbackHost(u.Hostname()))
}

func validAnthropicAPIRequest(request *http.Request) bool {
	u := request.URL
	if !exactHTTPSOrigin(u, "api.anthropic.com") || u.User != nil || u.Opaque != "" || u.RawQuery != "" {
		return false
	}
	return (request.Method == http.MethodGet && u.Path == "/v1/models") || (request.Method == http.MethodPost && u.Path == "/v1/messages")
}

func validOllamaLocalRequest(request *http.Request, endpoint string) bool {
	u := request.URL
	if endpoint == "" || u == nil || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" ||
		!sameOrigin(u, endpoint) {
		return false
	}
	// /api/ps reports the context each loaded runner was launched with; the
	// local adapter budgets and classifies overflow against it.
	return (request.Method == http.MethodGet && (u.Path == "/api/tags" || u.Path == "/api/status" || u.Path == "/api/version" ||
		u.Path == "/api/ps")) ||
		(request.Method == http.MethodPost && (u.Path == "/api/show" || u.Path == "/api/chat"))
}

func exactHTTPSOrigin(u *url.URL, host string) bool {
	return u != nil && u.Scheme == "https" && strings.EqualFold(u.Host, host) && u.Fragment == "" &&
		!u.ForceQuery
}

func sameOrigin(u *url.URL, endpoint string) bool {
	base, err := url.Parse(endpoint)
	return err == nil && u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host)
}

func queryOnly(u *url.URL, allowed ...string) bool {
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key, entries := range values {
		if !containsString(allowed, key) || len(entries) != 1 || strings.IndexFunc(entries[0], unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func exactQuery(u *url.URL, key, value string) bool {
	values, err := url.ParseQuery(u.RawQuery)
	return err == nil && len(values) == 1 && len(values[key]) == 1 && values[key][0] == value
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func validModelID(value string) bool {
	if value == "" || len(value) > 256 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

var _ seam.HTTPCredentialHandle = (*providerHTTPHandle)(nil)
