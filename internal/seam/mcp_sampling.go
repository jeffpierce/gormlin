package seam

// PurposeContextCompaction marks the host's own context-summary request.
const PurposeContextCompaction = "context_compaction"

// PurposeMCPSampling marks a one-off model request an MCP server asked the
// agent's own route to run during one of the agent's tool calls (sampling).
// It is billed, admitted and capped like the agent's own requests, carries no
// conversation, agent prompt or host tools, and its reply goes to the server
// only.
const PurposeMCPSampling = "mcp_sampling"

// MeasuresConversationContext reports whether a request of this purpose
// measures the conversation's context window. Only the agent's own turn does.
func MeasuresConversationContext(purpose string) bool { return purpose == "" }

// MCPSamplingMessage is one message of a server's sampling request: role
// "user" or "assistant", text only.
type MCPSamplingMessage struct {
	Role string
	Text string
}

// MCPSamplingRequest is what the server asked the agent's model to run.
// Everything in it is the server's untrusted content.
type MCPSamplingRequest struct {
	Server       string
	SystemPrompt string
	Messages     []MCPSamplingMessage
	// MaxTokens is the server's cap; the route's own cap applies when lower.
	MaxTokens int64
}

// MCPSamplingReply is the model's reply, for the server only.
type MCPSamplingReply struct {
	Text       string
	Model      string
	StopReason StopReason
	// UsageAttemptID is the usage row this request was recorded under.
	UsageAttemptID OpaqueID
	BillingLaneID  string
	// MaxTokens is the cap the request was sent with.
	MaxTokens int64
	// Estimated token counts, labelled as the host's estimate; the usage row
	// carries the provider's own counts.
	InputTokensEstimate, OutputTokensEstimate int64
}
