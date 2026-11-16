package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func rangeFields(rng seam.MCPTextRange, pages int) []any {
	return []any{"total_bytes", rng.TotalBytes, "offset_bytes", rng.OffsetBytes, "returned_bytes", rng.ReturnedBytes,
		"complete", rng.Complete, "pages_served", pages}
}

// Instructions serves one page of the instructions the server gave when this
// session connected.
func (m *Manager) Instructions(ctx context.Context, server string, offset, max int) (seam.MCPInstructionsPage, error) {
	rc := newContentReceipt(ctx, m, server, "read_instructions")
	withTools := seam.MCPToolListRead(ctx)
	if withTools {
		rc.action = "instructions_with_tool_list"
	}
	s, err := m.acquireContent(rc, server)
	if err != nil {
		return seam.MCPInstructionsPage{}, err
	}
	defer s.release()
	o := s.offers
	if o.instructions == "" {
		if withTools {
			// Every tool list of a server without instructions asks; that is
			// not a refusal worth an INFO line.
			rc.log = m.log.Debug
		}
		return seam.MCPInstructionsPage{}, rc.refuse("not_offered", seam.MCPNotOfferedError{Server: server, What: "instructions"})
	}
	text, rng, err := pageText(o.instructions, o.instructionsSum, offset, max)
	if err != nil {
		return seam.MCPInstructionsPage{}, rc.refuse("bad_range", err)
	}
	rc.finish("served", "", rangeFields(rng, o.countInstructionPage())...)
	return seam.MCPInstructionsPage{Server: server, Generation: s.generation, Text: text, MCPTextRange: rng}, nil
}

// GetPrompt serves one page of a prompt's messages. The first page asks the
// server; a later page is cut from the text the first page came from while it
// is kept (offers.go), and asks again otherwise.
func (m *Manager) GetPrompt(ctx context.Context, server, name string, arguments map[string]string, offset, max int) (seam.MCPContentPage, error) {
	names := make([]string, 0, len(arguments))
	for key := range arguments {
		names = append(names, key)
	}
	sort.Strings(names)
	rc := newContentReceipt(ctx, m, server, "get_prompt", "prompt", name, "argument_names", names)
	s, err := m.acquireContent(rc, server)
	if err != nil {
		return seam.MCPContentPage{}, err
	}
	defer s.release()
	if s.offers.prompts == nil {
		return seam.MCPContentPage{}, rc.refuse("not_offered", seam.MCPNotOfferedError{Server: server, What: "prompts"})
	}
	if missing := s.offers.missingArgument(name, arguments); missing != "" {
		return seam.MCPContentPage{}, rc.refuse("missing_argument", fmt.Errorf("the prompt %q of the MCP server %q needs the argument %q", name, server, missing))
	}
	var key strings.Builder
	key.WriteString("prompt\x00" + name)
	for _, argument := range names {
		key.WriteString("\x00" + argument + "\x00" + arguments[argument])
	}
	item, fetched, err := m.served(ctx, s, server, key.String(), offset, func(ask context.Context) (servedText, error) {
		result, err := s.client.GetPrompt(ask, &mcp.GetPromptParams{Name: name, Arguments: arguments})
		if err != nil {
			return servedText{}, err
		}
		if result.NeedsInput() {
			return servedText{}, errNeedsInput
		}
		text, parts := renderPrompt(result)
		return servedText{text: text, parts: parts}, nil
	})
	if err != nil {
		rc.finish("failed", requestCause(err))
		return seam.MCPContentPage{}, plainRequestError(server, err)
	}
	page, rng, err := pageText(item.text, item.sum, offset, max)
	if err != nil {
		return seam.MCPContentPage{}, rc.refuse("bad_range", err)
	}
	rc.finish("served", "", append(rangeFields(rng, s.offers.countPage(key.String())), "fetched", fetched, "parts", len(item.parts))...)
	return seam.MCPContentPage{Server: server, Generation: s.generation, Prompt: name, Text: page, MCPTextRange: rng, Parts: item.parts}, nil
}

// ReadResource serves one page of a resource's contents, read the same way.
func (m *Manager) ReadResource(ctx context.Context, server, uri string, offset, max int) (seam.MCPContentPage, error) {
	rc := newContentReceipt(ctx, m, server, "read_resource", uriFields(uri)...)
	s, err := m.acquireContent(rc, server)
	if err != nil {
		return seam.MCPContentPage{}, err
	}
	defer s.release()
	if s.offers.resources == nil {
		return seam.MCPContentPage{}, rc.refuse("not_offered", seam.MCPNotOfferedError{Server: server, What: "resources"})
	}
	key := "resource\x00" + uri
	item, fetched, err := m.served(ctx, s, server, key, offset, func(ask context.Context) (servedText, error) {
		result, err := s.client.ReadResource(ask, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			return servedText{}, err
		}
		if result.NeedsInput() {
			return servedText{}, errNeedsInput
		}
		text, mime, parts := renderResource(result)
		return servedText{text: text, mime: mime, parts: parts}, nil
	})
	if err != nil {
		rc.finish("failed", requestCause(err))
		return seam.MCPContentPage{}, plainRequestError(server, err)
	}
	page, rng, err := pageText(item.text, item.sum, offset, max)
	if err != nil {
		return seam.MCPContentPage{}, rc.refuse("bad_range", err)
	}
	rc.finish("served", "", append(rangeFields(rng, s.offers.countPage(key)), "fetched", fetched, "parts", len(item.parts))...)
	return seam.MCPContentPage{Server: server, Generation: s.generation, URI: uri, MIMEType: item.mime, Text: page, MCPTextRange: rng, Parts: item.parts}, nil
}

var errNeedsInput = errors.New("needs_input")

// served returns the item's text: asked of the server for a first page or when
// it is not kept, else the kept text. Parts carry their bytes only when the
// item was just asked for and the page is its first.
func (m *Manager) served(ctx context.Context, s *runtimeSession, server, key string, offset int, ask func(context.Context) (servedText, error)) (servedText, bool, error) {
	if offset > 0 {
		if item, ok := s.offers.servedText(key); ok {
			return item, false, nil
		}
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	requestCtx, auth := observeAuthentication(callCtx)
	item, err := ask(requestCtx)
	if err = authenticationError(requestCtx, auth, err); err != nil {
		if isAuthenticationError(err) {
			m.markAuthenticationRequired(server, s)
		}
		return servedText{}, true, err
	}
	item.sum = textSum(item.text)
	s.offers.keep(key, item)
	if offset > 0 {
		item.parts = withoutData(item.parts)
	}
	return item, true, nil
}

func requestCause(err error) string {
	var wire *jsonrpc.Error
	switch {
	case errors.Is(err, errNeedsInput):
		return "needs_input"
	case isAuthenticationError(err):
		return "auth_required"
	case errors.As(err, &wire):
		return fmt.Sprintf("server_error_%d", wire.Code)
	}
	return safeCause(err)
}

// plainRequestError is what the agent is told: the server's own error
// message (untrusted, with smuggling characters removed) or the cause.
func plainRequestError(server string, err error) error {
	var wire *jsonrpc.Error
	switch {
	case errors.Is(err, errNeedsInput):
		return fmt.Errorf("the MCP server %q asked for answers before giving this; Gormlin answers a server's questions only during a tool call", server)
	case isAuthenticationError(err):
		return errors.New(authRequiredMessage)
	case errors.As(err, &wire):
		message, _ := untrustedcontent.Sanitize(wire.Message)
		return fmt.Errorf("the MCP server %q refused (error %d): %s", server, wire.Code, message)
	}
	return fmt.Errorf("MCP request failed: %s", safeCause(err))
}

// missingArgument names a required argument of a listed prompt that the call
// leaves out; a prompt the list does not hold is left to the server.
func (o *serverOffers) missingArgument(name string, arguments map[string]string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, prompt := range o.promptList {
		if prompt.Name != name {
			continue
		}
		for _, argument := range prompt.Arguments {
			if _, ok := arguments[argument.Name]; argument.Required && !ok {
				return argument.Name
			}
		}
	}
	return ""
}
