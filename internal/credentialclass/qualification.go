// Package credentialclass owns the static qualification of descriptor credential
// classes. It has no registration or credential/source side effects.
package credentialclass

import "github.com/jeffpierce/gormlin/internal/seam"

type Qualification struct {
	ExpectedAuthClass        seam.AuthClass
	HandleKind               string
	RequiredSubjectNamespace string
}

var classes = map[string]Qualification{
	"anthropic-subscription-oauth-oat-ort": {ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: "http"},
	"anthropic-api-key-ant":                {ExpectedAuthClass: seam.AuthClassAPIKey, HandleKind: "http"},
	"claude-code-profile":                  {ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: "process"},
	"openai-api-key":                       {ExpectedAuthClass: seam.AuthClassAPIKey, HandleKind: "http"},
	"openai-siwc-subscription-session":     {ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: "http"},
	"codex-chatgpt-subscription-profile":   {ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: "process"},
	"local-endpoint-policy":                {ExpectedAuthClass: seam.AuthClassLocalPolicy, HandleKind: "http"},
	"openai-compat-api-key":                {ExpectedAuthClass: seam.AuthClassAPIKey, HandleKind: "http"},
	"gemini-api-key":                       {ExpectedAuthClass: seam.AuthClassAPIKey, HandleKind: "http"},
	"ollama-account-auth":                  {ExpectedAuthClass: seam.AuthClassAPIKey, HandleKind: "http"},
	"ollama-local-account-auth":            {ExpectedAuthClass: seam.AuthClassDelegatedAccount, HandleKind: "http"},
}

// Lookup returns a value copy. Unknown classes remain unqualified.
func Lookup(class string) (Qualification, bool) { q, ok := classes[class]; return q, ok }

// All returns an independent map for an authority's explicit override policy.
func All() map[string]Qualification {
	out := make(map[string]Qualification, len(classes))
	for k, v := range classes {
		out[k] = v
	}
	return out
}
