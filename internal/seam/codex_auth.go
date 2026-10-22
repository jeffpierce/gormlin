package seam

import "context"

// MaxCodexAccessTokenBytes bounds the captured-token handoff at both owners.
const MaxCodexAccessTokenBytes = 128 * 1024

const MaxCodexAccountIDBytes = 256

// CodexAuthTarget is the trusted in-process application port for one native
// process. Implementations must not log or persist its secret-bearing values.
type CodexAuthTarget interface {
	ApplyChatGPTAuth(context.Context, string, string) error
	SetTokenRefresher(func(context.Context, string) (string, string, string, error)) error
}

// CodexAuthLaunchTarget exposes the already selected process executable to a
// same-source managed refresh. It carries no credential or vendor subject.
type CodexAuthLaunchTarget interface {
	CodexExecutable() string
}

// CodexProtocolCredential applies a captured subscription credential through
// protocol authentication, never through Env or an ambient profile fallback.
type CodexProtocolCredential interface {
	ProcessCredentialHandle
	CredentialSource
	ApplyCodexAuth(context.Context, CodexAuthTarget) error
}
