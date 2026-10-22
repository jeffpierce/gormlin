package appserver

import "encoding/json"

// Ported from gormlin-app/internal/provider/codex/appserver/params.go:15-353.
// Optional protocol fields remain pointers with omitempty so an absent value
// selects the server default instead of sending an empty override.

type ClientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type Capabilities struct {
	ExperimentalAPI          bool     `json:"experimentalApi,omitempty"`
	OptOutNotificationMethod []string `json:"optOutNotificationMethods,omitempty"`
	// This field is intentionally not omitempty: false explicitly declines
	// first-party attestation when the default capability block is sent.
	RequestAttestation bool `json:"requestAttestation"`
}

type InitializeParams struct {
	ClientInfo   ClientInfo    `json:"clientInfo"`
	Capabilities *Capabilities `json:"capabilities,omitempty"`
}

type InitializeResult struct {
	UserAgent      string `json:"userAgent"`
	CodexHome      string `json:"codexHome"`
	PlatformFamily string `json:"platformFamily"`
	PlatformOS     string `json:"platformOs"`
}

// AskForApproval values accepted by thread/start.
const (
	ApprovalUntrusted = "untrusted"
	ApprovalOnRequest = "on-request"
	ApprovalNever     = "never"
)

// SandboxMode values accepted by thread/start. turn/start's sandboxPolicy is
// a different object union and is intentionally not represented here.
const (
	SandboxReadOnly       = "read-only"
	SandboxWorkspaceWrite = "workspace-write"
	SandboxDangerFull     = "danger-full-access"
)

type ThreadStartParams struct {
	Model                 *string        `json:"model,omitempty"`
	Cwd                   *string        `json:"cwd,omitempty"`
	ApprovalPolicy        *string        `json:"approvalPolicy,omitempty"`
	Sandbox               *string        `json:"sandbox,omitempty"`
	BaseInstructions      *string        `json:"baseInstructions,omitempty"`
	DeveloperInstructions *string        `json:"developerInstructions,omitempty"`
	ServiceName           *string        `json:"serviceName,omitempty"`
	Config                map[string]any `json:"config,omitempty"`
}

type ThreadResumeParams struct {
	ThreadID              string         `json:"threadId"`
	Model                 *string        `json:"model,omitempty"`
	Cwd                   *string        `json:"cwd,omitempty"`
	ApprovalPolicy        *string        `json:"approvalPolicy,omitempty"`
	Sandbox               *string        `json:"sandbox,omitempty"`
	BaseInstructions      *string        `json:"baseInstructions,omitempty"`
	DeveloperInstructions *string        `json:"developerInstructions,omitempty"`
	Config                map[string]any `json:"config,omitempty"`
}

// Thread is the subset needed by the provider. Status is raw because the
// vendor's status union has grown independently of this transport.
type Thread struct {
	ID                   string          `json:"id"`
	SessionID            string          `json:"sessionId"`
	Cwd                  string          `json:"cwd"`
	CliVersion           string          `json:"cliVersion"`
	Ephemeral            bool            `json:"ephemeral"`
	ForkedFromID         *string         `json:"forkedFromId"`
	Path                 string          `json:"path"`
	Status               json.RawMessage `json:"status"`
	CanAcceptDirectInput bool            `json:"canAcceptDirectInput"`
}

type ThreadResult struct {
	Thread             Thread   `json:"thread"`
	Model              string   `json:"model"`
	ModelProvider      string   `json:"modelProvider"`
	ReasoningEffort    string   `json:"reasoningEffort"`
	Cwd                string   `json:"cwd"`
	InstructionSources []string `json:"instructionSources"`
}

type UserInput struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
}

func TextInput(s string) []UserInput { return []UserInput{{Type: "text", Text: s}} }

func LocalImageInput(path string) UserInput {
	return UserInput{Type: "localImage", Path: path}
}

// ImageInputURL carries provider-prepared image data. The host adapter uses a
// verified object-store data URL; it never supplies a filesystem or remote URL.
func ImageInputURL(url string) UserInput { return UserInput{Type: "image", URL: url} }

type TurnStartParams struct {
	ThreadID string      `json:"threadId"`
	Input    []UserInput `json:"input"`
	Model    *string     `json:"model,omitempty"`
	Effort   *string     `json:"effort,omitempty"`
	Cwd      *string     `json:"cwd,omitempty"`
}

type Turn struct {
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Error  json.RawMessage `json:"error"`
}

type TurnResult struct {
	Turn Turn `json:"turn"`
}

type TurnSteerParams struct {
	ThreadID       string      `json:"threadId"`
	ExpectedTurnID string      `json:"expectedTurnId"`
	Input          []UserInput `json:"input"`
}

type TurnSteerResult struct {
	TurnID string `json:"turnId"`
}

type TurnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// ThreadIDParams is shared by thread/read, thread/compact/start, and
// thread/unsubscribe.
type ThreadIDParams struct {
	ThreadID string `json:"threadId"`
}

type ThreadStartedParams struct {
	Thread Thread `json:"thread"`
}

type TurnStartedParams struct {
	ThreadID string `json:"threadId"`
	Turn     Turn   `json:"turn"`
}

type TurnCompletedParams struct {
	ThreadID string `json:"threadId"`
	Turn     Turn   `json:"turn"`
}

type ContextCompactedParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

type ThreadClosedParams struct {
	ThreadID string `json:"threadId"`
}
