package seam

import (
	"context"
	"fmt"
)

type mcpToolListKey struct{}

// WithMCPToolList marks a read of a server's instructions made for the first
// page of its tool list, so the read's receipt names it as such.
func WithMCPToolList(ctx context.Context) context.Context {
	return context.WithValue(ctx, mcpToolListKey{}, true)
}

// MCPToolListRead reports a read marked by WithMCPToolList.
func MCPToolListRead(ctx context.Context) bool {
	marked, _ := ctx.Value(mcpToolListKey{}).(bool)
	return marked
}

// MCPNotOfferedError refuses a read of something a server does not offer:
// "instructions", "prompts" or "resources".
type MCPNotOfferedError struct{ Server, What string }

func (e MCPNotOfferedError) Error() string {
	return fmt.Sprintf("The MCP server %q does not offer %s.", e.Server, e.What)
}

// MCPServerContent is what a connected external MCP server offers besides its
// tools: its own instructions, its prompts and its resources. All of it is the
// server's own untrusted text. Long text is never cut: it is read a page at a
// time from offset_bytes, and a page that is not the last says next_offset.
type MCPServerContent interface {
	Instructions(ctx context.Context, server string, offsetBytes, maxBytes int) (MCPInstructionsPage, error)
	Prompts(ctx context.Context, server string, offset int, refresh bool) (MCPPromptPage, error)
	GetPrompt(ctx context.Context, server, name string, arguments map[string]string, offsetBytes, maxBytes int) (MCPContentPage, error)
	Resources(ctx context.Context, server string, offset int, refresh bool) (MCPResourcePage, error)
	ResourceTemplates(ctx context.Context, server string, offset int, refresh bool) (MCPResourceTemplatePage, error)
	ReadResource(ctx context.Context, server, uri string, offsetBytes, maxBytes int) (MCPContentPage, error)
}

// MCPTextRange places one page in a server's whole text, in the Palace get's
// vocabulary. NextOffset is absent on the last page; SHA256 is of the whole
// text, so a reader can tell the text changed between pages.
type MCPTextRange struct {
	OffsetBytes   int    `json:"offset_bytes"`
	ReturnedBytes int    `json:"returned_bytes"`
	TotalBytes    int    `json:"total_bytes"`
	NextOffset    *int   `json:"next_offset,omitempty"`
	Complete      bool   `json:"complete"`
	SHA256        string `json:"sha256"`
	// RemovedCharacters counts invisible characters with a known smuggling use
	// taken out of this page (the same set every untrusted result drops).
	RemovedCharacters int `json:"removed_characters,omitempty"`
}

// MCPInstructionsPage is one page of the instructions a server gave about
// itself when it connected. About and ReadMore are host sentences the
// model-facing tool fills in.
type MCPInstructionsPage struct {
	Server     string `json:"server"`
	Generation uint64 `json:"generation"`
	About      string `json:"about"`
	Text       string `json:"text"`
	MCPTextRange
	ReadMore string `json:"read_more,omitempty"`
}

// MCPListPage places one page of a server's list. NextOffset is absent on the
// last page.
type MCPListPage struct {
	Server        string `json:"server"`
	Generation    uint64 `json:"generation"`
	Count         int    `json:"count"`
	Offset        int    `json:"offset"`
	ReturnedCount int    `json:"returned_count"`
	NextOffset    *int   `json:"next_offset,omitempty"`
	// Stale says the last refresh of this list failed and it may be out of date.
	Stale bool `json:"stale,omitempty"`
}

type MCPPromptArgument struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type MCPPrompt struct {
	Name        string              `json:"name"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Arguments   []MCPPromptArgument `json:"arguments,omitempty"`
}

type MCPPromptPage struct {
	MCPListPage
	Prompts []MCPPrompt `json:"prompts"`
}

type MCPResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mime_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
}

type MCPResourcePage struct {
	MCPListPage
	Resources []MCPResource `json:"resources"`
}

type MCPResourceTemplate struct {
	URITemplate string `json:"uri_template"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mime_type,omitempty"`
}

type MCPResourceTemplatePage struct {
	MCPListPage
	Templates []MCPResourceTemplate `json:"resource_templates"`
}

// MCPContentPart is one part of a prompt or resource that is not plain text:
// an image, audio, binary contents or a link. It is named in the text where it
// stands; Data is carried to the model-facing tool, which attaches it the way
// a tool result's media is attached, and is never written as JSON.
type MCPContentPart struct {
	// Index is the message number of a prompt, or the contents number of a
	// resource, counted from 1.
	Index     int    `json:"index"`
	Kind      string `json:"kind"`
	MIMEType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
	URI       string `json:"uri,omitempty"`
	// Shown says how the part reaches the agent.
	Shown string `json:"shown"`
	Data  []byte `json:"-"`
}

// MCPContentPage is one page of a prompt's messages or a resource's contents,
// rendered as text. Parts carries their non-text parts on the first page.
type MCPContentPage struct {
	Server     string `json:"server"`
	Generation uint64 `json:"generation"`
	Prompt     string `json:"prompt,omitempty"`
	URI        string `json:"uri,omitempty"`
	// MIMEType is a resource's type when it has one contents.
	MIMEType string `json:"mime_type,omitempty"`
	About    string `json:"about"`
	Text     string `json:"text"`
	MCPTextRange
	Parts    []MCPContentPart `json:"parts,omitempty"`
	ReadMore string           `json:"read_more,omitempty"`
}
