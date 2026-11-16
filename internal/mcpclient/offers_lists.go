package mcpclient

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// walkPages follows a list's protocol cursor to its end with the tool
// catalog's bounds: at most maxCatalogPages pages and maxCatalogBytes kept,
// and a repeated cursor ends the walk as a fault.
func walkPages(fetch func(cursor string) (next string, bytes int, err error)) error {
	cursor, seen, total := "", map[string]bool{}, 0
	for page := 0; page < maxCatalogPages; page++ {
		next, bytes, err := fetch(cursor)
		if err != nil {
			return err
		}
		if total += bytes; total > maxCatalogBytes {
			return errors.New("list exceeds its retention bound")
		}
		if next == "" {
			return nil
		}
		if seen[next] || next == cursor {
			return errors.New("list repeated a cursor")
		}
		seen[next], cursor = true, next
	}
	return errors.New("list exceeds its page bound")
}

func entryBytes(entry any) int {
	encoded, _ := json.Marshal(entry)
	return len(encoded)
}

// refreshPrompts reads the whole prompt list again. The list it replaces stays
// until a read succeeds; a failure is kept as the list's stale cause.
func (s *runtimeSession) refreshPrompts(ctx context.Context) error {
	o := s.offers
	if o.prompts == nil {
		return nil
	}
	o.mu.Lock()
	o.promptAttempt = o.promptEpoch
	o.mu.Unlock()
	var next []seam.MCPPrompt
	err := walkPages(func(cursor string) (string, int, error) {
		result, err := s.client.ListPrompts(ctx, &mcp.ListPromptsParams{Cursor: cursor})
		if err != nil {
			return "", 0, err
		}
		bytes := 0
		for _, prompt := range result.Prompts {
			if prompt != nil {
				entry := promptEntry(prompt)
				next, bytes = append(next, entry), bytes+entryBytes(entry)
			}
		}
		return result.NextCursor, bytes, nil
	})
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil {
		o.promptCause = safeCause(err)
		return err
	}
	o.promptList, o.promptCause = next, ""
	return nil
}

// refreshResources reads the resource list and the resource template list
// again. A server that does not answer templates/list has no templates.
func (s *runtimeSession) refreshResources(ctx context.Context) error {
	o := s.offers
	if o.resources == nil {
		return nil
	}
	o.mu.Lock()
	o.resourceAttempt = o.resourceEpoch
	o.mu.Unlock()
	var resources []seam.MCPResource
	var templates []seam.MCPResourceTemplate
	err := walkPages(func(cursor string) (string, int, error) {
		result, err := s.client.ListResources(ctx, &mcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return "", 0, err
		}
		bytes := 0
		for _, resource := range result.Resources {
			if resource != nil {
				entry := seam.MCPResource{URI: resource.URI, Name: resource.Name, Title: resource.Title, Description: resource.Description,
					MIMEType: resource.MIMEType, SizeBytes: resource.Size}
				resources, bytes = append(resources, entry), bytes+entryBytes(entry)
			}
		}
		return result.NextCursor, bytes, nil
	})
	if err == nil {
		err = walkPages(func(cursor string) (string, int, error) {
			result, err := s.client.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{Cursor: cursor})
			if err != nil {
				return "", 0, err
			}
			bytes := 0
			for _, template := range result.ResourceTemplates {
				if template != nil {
					entry := seam.MCPResourceTemplate{URITemplate: template.URITemplate, Name: template.Name, Title: template.Title,
						Description: template.Description, MIMEType: template.MIMEType}
					templates, bytes = append(templates, entry), bytes+entryBytes(entry)
				}
			}
			return result.NextCursor, bytes, nil
		})
		var wire *jsonrpc.Error
		if errors.As(err, &wire) && wire.Code == jsonrpc.CodeMethodNotFound {
			templates, err = nil, nil
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil {
		o.resourceCause = safeCause(err)
		return err
	}
	o.resourceList, o.templateList, o.resourceCause = resources, templates, ""
	return nil
}

func promptEntry(prompt *mcp.Prompt) seam.MCPPrompt {
	entry := seam.MCPPrompt{Name: prompt.Name, Title: prompt.Title, Description: prompt.Description}
	for _, argument := range prompt.Arguments {
		if argument != nil {
			entry.Arguments = append(entry.Arguments, seam.MCPPromptArgument{Name: argument.Name, Title: argument.Title,
				Description: argument.Description, Required: argument.Required})
		}
	}
	return entry
}

// refreshOffersIfChanged refreshes each list a change notice has moved since
// its last refresh began, and logs what it then holds.
func (s *runtimeSession) refreshOffersIfChanged(ctx context.Context) {
	o := s.offers
	o.mu.Lock()
	prompts, resources := o.promptEpoch != o.promptAttempt, o.resourceEpoch != o.resourceAttempt
	o.mu.Unlock()
	if prompts {
		err := s.refreshPrompts(ctx)
		o.mu.Lock()
		count, stale := len(o.promptList), o.promptCause != "" || o.promptEpoch != o.promptAttempt
		o.mu.Unlock()
		s.logListRefresh("prompts", count, stale, err)
	}
	if resources {
		err := s.refreshResources(ctx)
		o.mu.Lock()
		count, stale := len(o.resourceList)+len(o.templateList), o.resourceCause != "" || o.resourceEpoch != o.resourceAttempt
		o.mu.Unlock()
		s.logListRefresh("resources", count, stale, err)
	}
}

func (s *runtimeSession) logListRefresh(list string, count int, stale bool, err error) {
	s.requests.log.Info("mcp client server list refresh observed", "module", "mcp.client", "server", s.serverName,
		"generation", s.generation, "config_revision", s.configRevision, "list", list, "reason", "remote_list_changed",
		"count", count, "stale", stale, "cause", safeCause(err))
}
